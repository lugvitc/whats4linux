package backend

import (
	"sort"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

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
