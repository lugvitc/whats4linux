package backend

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// blocklistLoadTimeout bounds the blocklist load after connecting.
const blocklistLoadTimeout = 15 * time.Second

func init() { registerEventHook(statusConnHook) }

// statusConnHook loads the blocklist once per session after connecting (off
// the event goroutine), so live and imported status updates of blocked
// senders are neither announced nor listed. Remaining window: updates that
// arrive before the load finishes (the first seconds after pairing or
// startup) are announced; StatusUpdates filters them once it is loaded.
//
// It also logs undecryptable messages (chat, sender, why; never content),
// at Info level for status@broadcast, so a status that was never delivered
// can be told apart from one that failed to decrypt.
func statusConnHook(b *Backend, s *session, evt any) {
	switch v := evt.(type) {
	case *events.Connected:
		b.startBackground(func() { b.loadBlocklistOnConnect(s) })
	case *events.UndecryptableMessage:
		logf := b.log.Debugf
		if v.Info.Chat.Server == types.BroadcastServer {
			logf = b.log.Infof
		}
		logf("undecryptable message %s in %s from %s (unavailable=%t type=%q fail=%q)",
			v.Info.ID, v.Info.Chat, v.Info.Sender, v.IsUnavailable, v.UnavailableType, v.DecryptFailMode)
	}
}

// loadBlocklistOnConnect loads session s's blocklist when not loaded yet.
// Background task.
func (b *Backend) loadBlocklistOnConnect(s *session) {
	if b.cur() != s {
		return
	}
	c := blocksOf(s)
	if c.isLoaded() {
		return
	}
	ctx, cancel := context.WithTimeout(b.sessCtx(s), blocklistLoadTimeout)
	defer cancel()
	if err := b.ensureBlocklist(ctx, c, b.client()); err != nil && !errors.Is(err, model.ErrUnsupported) {
		b.log.Warnf("blocklist: %v", err)
	}
}

// importStatusV3 stores the status updates a history sync carries in
// HistorySync.StatusV3Messages (the pairing snapshot of the contacts'
// current statuses; whatsmeow passes them through untouched). They take the
// path of a status@broadcast history conversation: storeConversation
// converts and stores them quietly (no receipts are sent — history import
// never sends any — and nothing notifies), the history hooks record each
// update's raw addressing for its later seen receipt
// (statusHistorySenders) and its reactions. Only updates inside the
// 24-hour window are kept, and those of senders the loaded blocklist cache
// names are skipped (StatusUpdates filters the rest once it is loaded).
// Each newly stored update that is shown is announced with
// EventStatusUpdate, oldest first, like a live one. It returns how many
// messages were stored. Local I/O only.
func (b *Backend) importStatusV3(msgs []*waWeb.WebMessageInfo) int {
	s := b.cur()
	if len(msgs) == 0 || b.client() == nil || s.store == nil {
		return 0
	}
	cutoff := b.now().Add(-statusWindow)
	blocks := blocksOf(s)
	var keep []*waWeb.WebMessageInfo
	for _, web := range msgs {
		k := web.GetKey()
		ts := int64(web.GetMessageTimestamp())
		if k == nil || k.GetID() == "" || ts <= 0 || !time.Unix(ts, 0).After(cutoff) {
			continue
		}
		if !k.GetFromMe() && b.statusSenderBlocked(blocks, b.statusPoster(web)) {
			continue
		}
		keep = append(keep, web)
	}
	if len(keep) == 0 {
		return 0
	}
	sort.SliceStable(keep, func(i, j int) bool { return keep[i].GetMessageTimestamp() < keep[j].GetMessageTimestamp() })
	conv := &waHistorySync.Conversation{ID: proto.String(model.StatusBroadcastJID)}
	var fresh []string // updates of others not stored before, oldest first
	for _, web := range keep {
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: web})
		id := web.GetKey().GetID()
		if has, err := s.store.HasMessage(model.StatusBroadcastJID, id); err == nil && !has && !web.GetKey().GetFromMe() {
			fresh = append(fresh, id)
		}
	}
	stored := b.storeConversation(types.StatusBroadcastJID, conv)
	b.runHistoryHooks(conv)
	for _, id := range fresh {
		b.announceStatus(s, id)
	}
	return stored
}

// statusPoster is the canonical JID of a history status update's poster
// (the participant, else the key's participant; "" when unknown).
func (b *Backend) statusPoster(web *waWeb.WebMessageInfo) string {
	raw := web.GetParticipant()
	if raw == "" {
		raw = web.GetKey().GetParticipant()
	}
	p, err := types.ParseJID(raw)
	if err != nil || p.User == "" {
		return ""
	}
	return b.canon(p.ToNonAD()).String()
}
