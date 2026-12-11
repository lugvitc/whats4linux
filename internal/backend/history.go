package backend

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// maxHistoryBatch is whatsmeow's recommended on-demand request size.
const maxHistoryBatch = 50

// historyTimeout bounds the wait for an on-demand history response (a
// variable so tests can shorten it).
var historyTimeout = 15 * time.Second

// handleHistorySync stores the messages of a history sync batch (pairing:
// bootstrap/recent/full; on demand: older pages of one chat). Messages that
// are already stored are not touched. Progress is published as
// EventHistorySync; a stored batch ends with EventChatListRefresh.
func (b *Backend) handleHistorySync(v *events.HistorySync) {
	data := v.Data
	if p := data.GetProgress(); p > 0 {
		b.publish(model.Event{Type: model.EventHistorySync, Progress: int(min(p, 100))})
	}
	onDemand := data.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND
	stored := 0
	for _, conv := range data.GetConversations() {
		chatJID, err := types.ParseJID(conv.GetID())
		if err != nil || chatJID.IsEmpty() {
			continue
		}
		stored += b.storeConversation(chatJID, conv)
		if onDemand {
			b.signalHistorySync(b.canon(chatJID).String())
		}
	}
	if stored > 0 {
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}

// storeConversation stores one history conversation and returns how many
// new messages it added.
func (b *Backend) storeConversation(chatJID types.JID, conv *waHistorySync.Conversation) int {
	if name := validUTF8(conv.GetName()); name != "" && chatJID.Server == types.GroupServer {
		kind := model.ChatGroup
		if err := b.st().UpsertChat(store.ChatPatch{JID: chatJID.String(), Name: &name, Kind: &kind}); err != nil {
			b.log.Warnf("history: chat name %s: %v", chatJID, err)
		}
	}
	wc := b.client()
	if wc == nil {
		return 0
	}
	// Two passes: a batch is not ordered, and an edit, revoke, reaction or
	// pin listed before its target would otherwise find nothing to change.
	// The second pass runs in message-time order.
	var ops []converted
	stored := 0
	for _, hm := range conv.GetMessages() {
		web := hm.GetMessage()
		if web == nil {
			continue
		}
		evt, err := wc.ParseWebMessage(chatJID, web)
		if err != nil || evt.Message == nil {
			continue
		}
		c := convert(evt.Info, evt.Message, b.canon)
		if isEditMessage(web.GetMessage()) {
			c = asEdit(c)
		}
		switch c.op {
		case opSave:
			c.msg.Status = statusFromWeb(web.GetStatus())
			if b.saveNew(c, false) {
				stored++
			}
		case opPollVote:
			// Votes in history arrive encrypted without the live context;
			// the phone re-sends current tallies live.
		case opSkip:
		default:
			ops = append(ops, c)
		}
	}
	// Oldest first, so with two edits of one message the newest text wins.
	sort.SliceStable(ops, func(i, j int) bool { return ops[i].msg.At.Before(ops[j].msg.At) })
	for _, c := range ops {
		if c.op == opEdit && b.saveOrphanEdit(c) {
			stored++
			continue
		}
		b.apply(c, false)
	}
	return stored
}

// saveOrphanEdit stores a history edit whose target is not stored (older
// than our history) as the message itself, under the target's ID and marked
// edited — as whatsmeow's ParseWebMessage presents it. It reports whether it
// stored anything; false means the target exists and the edit applies.
func (b *Backend) saveOrphanEdit(c converted) bool {
	exists, err := b.st().HasMessage(c.msg.ChatID, c.target)
	if err != nil || exists {
		return false
	}
	m := c.msg
	m.ID, m.Edited = c.target, true
	return b.saveNew(converted{op: opSave, msg: m}, false)
}

func (b *Backend) signalHistorySync(chatJID string) {
	b.historyMu.Lock()
	defer b.historyMu.Unlock()
	if waiter := b.historyRequests[chatJID]; waiter != nil {
		delete(b.historyRequests, chatJID)
		close(waiter)
	}
}

// requestHistory asks the primary device for up to count messages before
// anchorID and waits (bounded) for the resulting on-demand history sync.
// A timeout is not an error: the phone may be offline or have no more.
func (b *Backend) requestHistory(ctx context.Context, chatJID, anchorID string, count int) error {
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	anchor, err := b.st().Message(chatJID, anchorID)
	if err != nil {
		return fmt.Errorf("history anchor: %w", err)
	}
	chat, err := types.ParseJID(anchor.ChatID)
	if err != nil {
		return fmt.Errorf("history anchor chat: %w", err)
	}
	sender, _ := types.ParseJID(anchor.SenderID)
	info := &types.MessageInfo{
		MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: anchor.FromMe,
			IsGroup: chat.Server == types.GroupServer},
		ID: anchor.ID, Timestamp: anchor.At,
	}
	key := anchor.ChatID
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()

	b.historyMu.Lock()
	waiter := b.historyRequests[key]
	send := waiter == nil
	if send {
		waiter = make(chan struct{})
		b.historyRequests[key] = waiter
	}
	b.historyMu.Unlock()

	// Only one request per chat is in flight: the response names the
	// conversation, not the requested cursor.
	if send {
		defer func() {
			b.historyMu.Lock()
			defer b.historyMu.Unlock()
			if b.historyRequests[key] == waiter {
				delete(b.historyRequests, key)
				close(waiter)
			}
		}()
		req := client.BuildHistorySyncRequest(info, min(max(count, 1), maxHistoryBatch))
		if _, err := client.SendPeerMessage(ctx, req); err != nil && ctx.Err() == nil {
			return fmt.Errorf("history request: %w", err)
		}
	}
	select {
	case <-waiter:
		return nil
	case <-b.ctx.Done():
		return ErrClosed
	case <-ctx.Done():
		if b.ctx.Err() != nil {
			return ErrClosed
		}
		return parent.Err() // nil on our own timeout
	}
}
