package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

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
// sender JID (LID or phone number) of every status received live or from
// history is persisted (store status_senders, schema v5), because stored
// senders are canonicalised to the phone number. A status with no record
// (stored before v5) is answered with the stored sender.
//
// Viewed updates are persisted too (store status_views) once their receipt
// went out (ours: at once), so the rings stay grey across restarts and a
// persisted update never gets a second receipt; a failed receipt is not
// persisted, so a later display (also after a restart) retries it. Both
// tables are pruned with the 24-hour window.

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
	if own {
		views.view(statusID)
		b.persistStatusView(statusID) // ours: viewed, never a receipt
		return nil
	}
	// A persisted view means its receipt went out (in an earlier run):
	// never again.
	if done, err := b.st().StatusViewed([]string{statusID}); err == nil && done[statusID] {
		views.view(statusID)
		return nil
	}
	if !views.view(statusID) {
		return nil // sent this session, or in flight
	}
	if err := b.sendStatusReceipt(ctx, m); err != nil {
		views.release(statusID) // a later display retries; not persisted
		return err
	}
	b.persistStatusView(statusID)
	return nil
}

// persistStatusView stores that statusID was viewed (and, unless ours,
// its receipt sent): only then does the view survive a restart, so a
// failed receipt is retried by a later display. Local I/O.
func (b *Backend) persistStatusView(statusID string) {
	if err := b.st().MarkStatusViewed(statusID, b.now()); err != nil {
		b.log.Warnf("status %s: record the view: %v", statusID, err)
	}
}

// statusReadElsewhere records status views reported by another linked device.
// Receipts can arrive before the corresponding status history, so the IDs
// are stored independently of the messages and picked up by StatusUpdates.
func (b *Backend) statusReadElsewhere(ids []string) {
	var changed []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if err := b.st().MarkStatusViewed(id, b.now()); err != nil {
			b.log.Warnf("status %s: record linked-device view: %v", id, err)
			continue
		}
		changed = append(changed, id)
	}
	if len(changed) > 0 {
		b.publish(model.Event{Type: model.EventStatusViewed, ChatID: model.StatusBroadcastJID, MessageIDs: changed})
	}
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
// status arrived with (store status_senders), when it is still the same
// account, else the stored sender.
func (b *Backend) statusParticipant(m model.Message) (types.JID, error) {
	stored, err := parseJID(m.SenderID)
	if err != nil {
		return types.JID{}, err
	}
	raw, err := b.st().StatusSender(m.ID)
	if err != nil {
		b.log.Warnf("status %s: read its addressing: %v", m.ID, err)
		return stored, nil
	}
	if r, err := parseJID(raw); raw != "" && err == nil && b.canon(r.ToNonAD()) == b.canon(stored.ToNonAD()) {
		return r.ToNonAD(), nil
	}
	return stored, nil
}

// recordStatusSender persists the raw (non-AD) sender j of status id,
// received at the local time now. Local I/O.
func (b *Backend) recordStatusSender(st *store.Store, id string, j types.JID, now time.Time) {
	if st == nil || id == "" || j.IsEmpty() || j.User == "" {
		return
	}
	if err := st.SetStatusSender(id, j.ToNonAD().String(), now); err != nil {
		b.log.Warnf("status %s: record its addressing: %v", id, err)
	}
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
		return fmt.Errorf("backend: status receipt: %w", markOffline(err))
	}
	return nil
}

// statusViewedOf fills each group's Viewed (in update order) from the
// session's record and the persisted views.
func (b *Backend) statusViewedOf(gs []model.StatusGroup) {
	views := sessionValue(b.cur(), statusViewedKey{}, newStatusViewed)
	var ids []string
	for _, g := range gs {
		for _, m := range g.Updates {
			ids = append(ids, m.ID)
		}
	}
	stored, err := b.st().StatusViewed(ids)
	if err != nil {
		b.log.Warnf("status: read the viewed updates: %v", err)
	}
	for i := range gs {
		session := views.viewedOf(gs[i].Updates)
		var out []string
		for _, m := range gs[i].Updates {
			if stored[m.ID] || slices.Contains(session, m.ID) {
				out = append(out, m.ID)
			}
		}
		gs[i].Viewed = out
	}
}

// statusPruneEvery bounds how often StatusUpdates prunes the persisted
// status views and senders.
const statusPruneEvery = 10 * time.Minute

// statusPrune remembers the session's last prune.
type statusPrune struct {
	mu   sync.Mutex
	last time.Time
}

type statusPruneKey struct{}

// pruneStatusMeta drops session s's persisted views and senders older
// than the status window before now, at most once per statusPruneEvery
// and session. It runs from StatusUpdates and from the status hooks (live
// and history), so the tables stay bounded even when the Status tab is
// never opened. Local I/O.
func (b *Backend) pruneStatusMeta(s *session, now time.Time) {
	if s == nil || s.store == nil {
		return
	}
	cutoff := now.Add(-statusWindow)
	p := sessionValue(s, statusPruneKey{}, func() *statusPrune { return &statusPrune{} })
	p.mu.Lock()
	due := p.last.IsZero() || now.Sub(p.last) >= statusPruneEvery || now.Before(p.last)
	if due {
		p.last = now
	}
	p.mu.Unlock()
	if !due {
		return
	}
	if _, err := s.store.PruneStatusMeta(cutoff); err != nil {
		b.log.Warnf("status: prune views and senders: %v", err)
	}
}
