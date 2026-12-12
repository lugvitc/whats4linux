package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// Status "seen" receipts (WhatsApp): a status update shown in the story
// viewer gets one receipt per session. Its type follows the app's LOCAL
// read-receipt setting and is always passed explicitly: whatsmeow's own
// downgrade (MarkRead consults GetPrivacySettings, which yields a zero
// value when the fetch fails) would send a real "read" receipt with read
// receipts off. MarkRead of the Backend is not used: it clears unread
// counts and publishes chat updates, which status@broadcast has none of.

// statusReadReceiptsOn reports the local read-receipt setting
// (model.Settings.ReadReceipts in app_settings.json; LoadSettings keeps it
// in step with the server). Tests replace it.
var statusReadReceiptsOn = func() bool { return settingsFromMap(settings.Snapshot()).ReadReceipts }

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
// is the stored sender of the update (posterJID, when given, must match
// it: model.ErrInvalid). Errors: ErrClosed, ErrNotReady (logged out or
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
	if posterJID != "" && posterJID != m.SenderID {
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

// sendStatusReceipt sends the receipt of status m with the explicit type
// of the local setting.
func (b *Backend) sendStatusReceipt(ctx context.Context, m model.Message) error {
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	if !connected(client) {
		return fmt.Errorf("%w: status receipt needs a connection", ErrNotReady)
	}
	sender, err := parseJID(m.SenderID)
	if err != nil {
		return err
	}
	rt := types.ReceiptTypeReadSelf
	if statusReadReceiptsOn() {
		rt = types.ReceiptTypeRead
	}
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
