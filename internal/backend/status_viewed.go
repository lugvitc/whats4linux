package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// Status "seen" receipts (WhatsApp): a status update shown in the story
// viewer gets one receipt per session. Its type follows the app's LOCAL
// read-receipt setting, fails closed ("read" only when app_settings.json
// holds true: readReceiptType) and is always passed explicitly: whatsmeow's
// own downgrade (MarkRead consults GetPrivacySettings, which yields a zero
// value when the fetch fails) would send a real "read" receipt with read
// receipts off. MarkRead of the Backend is not used: it clears unread
// counts and publishes chat updates, which status@broadcast has none of.
//
// The receipt answers in the addressing the status arrived in: the raw
// sender JID (LID or phone number) of a status received live this session
// is kept (statusAddr); stored senders are canonicalised to the phone
// number, so a status known only from the store is answered with that.

// statusAddr remembers the raw (non-AD) sender of the statuses received
// live this session, by status ID; the oldest are forgotten beyond
// statusSeenCap.
type statusAddr struct {
	mu    sync.Mutex
	raw   map[string]types.JID
	order []string
}

type statusAddrKey struct{}

func newStatusAddr() *statusAddr { return &statusAddr{raw: map[string]types.JID{}} }

func (a *statusAddr) put(id string, j types.JID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.raw[id]; !ok {
		a.order = append(a.order, id)
		if len(a.order) > statusSeenCap {
			delete(a.raw, a.order[0])
			a.order = a.order[1:]
		}
	}
	a.raw[id] = j
}

func (a *statusAddr) get(id string) (types.JID, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	j, ok := a.raw[id]
	return j, ok
}

// statusViewed is the per-session record of the viewed status updates and
// of the receipts sent (or in flight). The oldest IDs are forgotten beyond
// statusSeenCap.
type statusViewed struct {
	mu     sync.Mutex
	viewed map[string]bool
	sent   map[string]bool
	order  []string
}

type statusViewedKey struct{}

func newStatusViewed() *statusViewed {
	return &statusViewed{viewed: map[string]bool{}, sent: map[string]bool{}}
}

// view records id as viewed and claims its receipt: false when a receipt
// was already sent or is in flight.
func (v *statusViewed) view(id string) (claimed bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.viewed[id] {
		v.viewed[id] = true
		v.order = append(v.order, id)
		if len(v.order) > statusSeenCap {
			old := v.order[0]
			v.order = v.order[1:]
			delete(v.viewed, old)
			delete(v.sent, old)
		}
	}
	if v.sent[id] {
		return false
	}
	v.sent[id] = true
	return true
}

// release gives a failed receipt back (a later view tries again).
func (v *statusViewed) release(id string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.sent, id)
}

// viewedOf returns the viewed IDs among ups (in their order).
func (v *statusViewed) viewedOf(ups []model.Message) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []string
	for _, m := range ups {
		if v.viewed[m.ID] {
			out = append(out, m.ID)
		}
	}
	return out
}

// MarkStatusViewed implements model.StatusService: see there. The poster
// is the stored sender of the update (posterJID, when given, must be the
// same account: compared canonically, so a list loaded before a LID→PN
// merge still matches; otherwise model.ErrInvalid). Errors: ErrClosed, ErrNotReady (logged out or
// offline: nothing sent, a later call retries), model.ErrNotFound for an
// unknown update, store and send errors.
func (b *Backend) MarkStatusViewed(ctx context.Context, posterJID, statusID string) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	if statusID == "" {
		return fmt.Errorf("backend: status viewed: empty id: %w", model.ErrInvalid)
	}
	m, err := b.st().Message(model.StatusBroadcastJID, statusID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("backend: status %s: %w", statusID, model.ErrNotFound)
	}
	if err != nil {
		return err
	}
	if posterJID != "" && !b.sameAccount(posterJID, m.SenderID) {
		return fmt.Errorf("backend: status %s is not from %s: %w", statusID, posterJID, model.ErrInvalid)
	}
	views := sessionValue(b.cur(), statusViewedKey{}, newStatusViewed)
	own := m.FromMe || b.ownJIDs()[m.SenderID] || b.selfJIDs()[m.SenderID]
	if !views.view(statusID) || own {
		return nil // already sent, or ours: never a receipt
	}
	if err := b.sendStatusReceipt(ctx, m); err != nil {
		views.release(statusID)
		return err
	}
	return nil
}

// sameAccount reports whether JIDs a and b canonicalise to the same
// account (unparsable: only when equal).
func (b *Backend) sameAccount(a, c string) bool {
	if a == c {
		return true
	}
	ja, err1 := parseJID(a)
	jc, err2 := parseJID(c)
	if err1 != nil || err2 != nil {
		return false
	}
	return b.canon(ja.ToNonAD()) == b.canon(jc.ToNonAD())
}

// statusParticipant is the receipt's participant: the raw sender the
// status arrived with this session (when it is still the same account),
// else the stored sender.
func (b *Backend) statusParticipant(m model.Message) (types.JID, error) {
	stored, err := parseJID(m.SenderID)
	if err != nil {
		return types.JID{}, err
	}
	if raw, ok := sessionValue(b.cur(), statusAddrKey{}, newStatusAddr).get(m.ID); ok && b.canon(raw) == b.canon(stored.ToNonAD()) {
		return raw, nil
	}
	return stored, nil
}

// sendStatusReceipt sends the receipt of status m with the explicit type
// of the local setting, holding settingsSvcMu from reading the type to the
// end of the send (SaveSettings holds it across its privacy round trip and
// file write, so a concurrent "receipts off" cannot let a "read" through).
func (b *Backend) sendStatusReceipt(ctx context.Context, m model.Message) error {
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	if !connected(client) {
		return fmt.Errorf("%w: status receipt needs a connection", ErrNotReady)
	}
	sender, err := b.statusParticipant(m)
	if err != nil {
		return err
	}
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, receiptSendTimeout)
	defer cancel()
	rt := readReceiptType()
	if err := client.MarkRead(ctx, []types.MessageID{m.ID}, b.now(), types.StatusBroadcastJID, sender, rt); err != nil {
		return fmt.Errorf("backend: status receipt: %w", err)
	}
	return nil
}

// statusViewedOf fills each group's Viewed from the session's record.
func (b *Backend) statusViewedOf(gs []model.StatusGroup) {
	views := sessionValue(b.cur(), statusViewedKey{}, newStatusViewed)
	for i := range gs {
		gs[i].Viewed = views.viewedOf(gs[i].Updates)
	}
}
