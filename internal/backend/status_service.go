package backend

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var _ model.StatusService = (*Backend)(nil)

const (
	// statusWindow is how long a status update is shown.
	statusWindow = 24 * time.Hour
	// statusPage and statusMaxPages bound the store reads of StatusUpdates.
	statusPage     = 200
	statusMaxPages = 10
	// statusSeenCap bounds the per-session set of announced status IDs.
	statusSeenCap = 1024
)

func init() {
	registerEventHook(statusHook)
	registerHistoryHook(statusHistorySenders)
}

// StatusUpdates groups the status updates of the last 24 hours by sender
// (see groupStatuses), newest group first, with Viewed from this session's
// MarkStatusViewed calls and the aux data of the
// registered enrichers attached (Media once the media enricher is merged).
// It reads status@broadcast newest first, at most statusMaxPages pages of
// statusPage messages. Updates of senders the session's blocklist cache
// says are blocked are left out (no network: with the blocklist not loaded
// yet nothing is filtered). Errors: ErrClosed, ErrNotReady after logout,
// context and store errors. Disk I/O only; never call it on the GTK main
// thread.
func (b *Backend) StatusUpdates(ctx context.Context) ([]model.StatusGroup, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	now := b.now()
	cutoff := now.Add(-statusWindow)
	all, err := b.statusMessages(ctx, cutoff)
	if err != nil {
		return nil, err
	}
	visible := all[:0:0]
	blocks := blocksOf(b.cur())
	for _, m := range all {
		if statusShown(m, cutoff) && !b.statusSenderBlocked(blocks, m.SenderID) {
			visible = append(visible, m)
		}
	}
	b.enrich(model.StatusBroadcastJID, visible)
	names := map[string]string{}
	gs := groupStatuses(visible, now, func(jid string) string { return b.displayName(jid, names) })
	b.statusViewedOf(gs)
	b.pruneStatusMeta(b.cur(), now)
	return gs, nil
}

// statusSenderBlocked reports whether the loaded blocklist cache c says
// sender is blocked. It never fetches the list: before the first load
// nobody counts as blocked. Unparsable senders are not blocked.
func (b *Backend) statusSenderBlocked(c *blockCache, sender string) bool {
	if !c.isLoaded() {
		return false
	}
	j, err := parseJID(sender)
	if err != nil {
		return false
	}
	_, forms := b.blockForms(j)
	_, blocked := c.has(forms)
	return blocked
}

// statusShown reports whether m is a status update to show: someone
// else's, not deleted, of a supported kind and newer than cutoff.
func statusShown(m model.Message, cutoff time.Time) bool {
	switch {
	case m.FromMe, m.Deleted, m.SenderID == "", !m.At.After(cutoff):
		return false
	}
	switch m.Kind {
	case model.KindUnsupported, model.KindDeleted, model.KindPinNotice:
		return false
	}
	return true
}

// groupStatuses groups the status updates of msgs shown at now (see
// statusShown with the 24-hour window: an update exactly 24 hours old is
// gone) by SenderID. Updates are ordered oldest→newest (At, Seq, ID) and
// carry SenderName = the group's Name when they have none; groups are
// ordered newest LastAt first, then by SenderID. name gives a sender's
// display name. msgs is not modified.
func groupStatuses(msgs []model.Message, now time.Time, name func(jid string) string) []model.StatusGroup {
	cutoff := now.Add(-statusWindow)
	idx := map[string]int{}
	var out []model.StatusGroup
	for _, m := range msgs {
		if !statusShown(m, cutoff) {
			continue
		}
		i, ok := idx[m.SenderID]
		if !ok {
			i = len(out)
			idx[m.SenderID] = i
			out = append(out, model.StatusGroup{SenderID: m.SenderID, Name: name(m.SenderID)})
		}
		if m.SenderName == "" {
			m.SenderName = out[i].Name
		}
		out[i].Updates = append(out[i].Updates, m)
	}
	for i := range out {
		u := out[i].Updates
		sort.SliceStable(u, func(a, b int) bool { return model.CursorOf(u[a]).Before(model.CursorOf(u[b])) })
		out[i].LastAt = u[len(u)-1].At
	}
	sort.SliceStable(out, func(a, b int) bool {
		if !out[a].LastAt.Equal(out[b].LastAt) {
			return out[a].LastAt.After(out[b].LastAt)
		}
		return out[a].SenderID < out[b].SenderID
	})
	return out
}

// statusSeen remembers the status updates announced this session, so a
// redelivered message is announced once.
type statusSeen struct {
	mu    sync.Mutex
	ids   map[string]bool
	order []string
}

type statusSeenKey struct{}

// first records id and reports whether it was not announced before. The
// oldest IDs are forgotten beyond statusSeenCap.
func (s *statusSeen) first(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ids[id] {
		return false
	}
	s.ids[id] = true
	s.order = append(s.order, id)
	if len(s.order) > statusSeenCap {
		delete(s.ids, s.order[0])
		s.order = s.order[1:]
	}
	return true
}

// statusHook announces a new status update: for an incoming
// *events.Message in status@broadcast that the built-in handler stored as
// a visible message (not our own, not an operation such as a revoke or
// reaction, not deleted, of a supported kind, not from a sender the
// session's blocklist cache says is blocked) it publishes
// EventStatusUpdate{ChatID: StatusBroadcastJID, Message: the enriched
// stored message}, once per message and session. Runs on whatsmeow's event
// goroutine: local I/O only.
func statusHook(b *Backend, s *session, evt any) {
	v, ok := evt.(*events.Message)
	if !ok || v.Info.IsFromMe || s.store == nil || b.canon(v.Info.Chat).String() != model.StatusBroadcastJID {
		return
	}
	if convert(v.Info, v.Message, b.canon).op != opSave {
		return
	}
	// The addressing it arrived in (LID or phone number) answers its
	// receipt (status_viewed.go), also after a restart.
	b.recordStatusSender(s.store, v.Info.ID, v.Info.Sender, b.now())
	b.pruneStatusMeta(s, b.now())
	b.announceStatus(s, v.Info.ID)
}

// announceStatus publishes EventStatusUpdate for the stored status update
// id of session s (live or imported from history sync) when it is shown
// (statusShown, sender not blocked per the loaded blocklist cache) and was
// not announced this session. Local I/O only.
func (b *Backend) announceStatus(s *session, id string) {
	m, err := s.store.Message(model.StatusBroadcastJID, id)
	if err != nil || !statusShown(m, b.now().Add(-statusWindow)) || b.statusSenderBlocked(blocksOf(s), m.SenderID) {
		return
	}
	seen := sessionValue(s, statusSeenKey{}, func() *statusSeen { return &statusSeen{ids: map[string]bool{}} })
	if !seen.first(m.ID) {
		return
	}
	msgs := []model.Message{m}
	b.fillSenderNames(msgs)
	b.enrich(model.StatusBroadcastJID, msgs)
	b.publish(model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &msgs[0]})
}

// statusHistorySenders records, for the status updates of a status@broadcast
// history conversation still inside the 24-hour window, the raw sender
// each arrived with (the key's participant: LID or phone number), so their
// seen receipts use that addressing. A sender recorded live is kept.
// Local I/O only.
func statusHistorySenders(b *Backend, s *session, conv *waHistorySync.Conversation) {
	if s == nil || s.store == nil || conv == nil {
		return
	}
	j, err := types.ParseJID(conv.GetID())
	if err != nil || b.canon(j.ToNonAD()).String() != model.StatusBroadcastJID {
		return
	}
	now := b.now()
	cutoff := now.Add(-statusWindow)
	var viewed []string
	for _, hm := range conv.GetMessages() {
		web := hm.GetMessage()
		k := web.GetKey()
		ts := int64(web.GetMessageTimestamp())
		if k == nil || k.GetFromMe() || k.GetID() == "" || ts <= 0 || !time.Unix(ts, 0).After(cutoff) {
			continue
		}
		// A linked phone can sync a view long after we have stored the
		// sender. Import it independently of sender deduplication.
		if web.GetStatusAlreadyViewed() {
			viewed = append(viewed, k.GetID())
		}
		raw := k.GetParticipant()
		if raw == "" {
			raw = web.GetParticipant()
		}
		p, err := types.ParseJID(raw)
		if err != nil {
			continue
		}
		if cur, err := s.store.StatusSender(k.GetID()); err != nil || cur != "" {
			continue
		}
		b.recordStatusSender(s.store, k.GetID(), p, now)
	}
	if len(viewed) > 0 && s == b.cur() {
		b.statusReadElsewhere(viewed)
	}
	b.pruneStatusMeta(s, now)
}

func (b *Backend) statusMessages(ctx context.Context, cutoff time.Time) ([]model.Message, error) {
	var all []model.Message
	var before *model.Cursor
	for range statusMaxPages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := b.st().Messages(model.StatusBroadcastJID, statusPage, before)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < statusPage || !page[0].At.After(cutoff) {
			break
		}
		c := model.CursorOf(page[0]) // pages are oldest first
		before = &c
	}
	return all, nil
}
