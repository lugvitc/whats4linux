package backend

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waE2E"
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
// bootstrap/recent/full; on demand: older pages of one chat). An existing row can be
// upgraded when its original calendar payload is available. Progress is published as
// EventHistorySync; a stored batch ends with EventChatListRefresh.
func (b *Backend) handleHistorySync(v *events.HistorySync) {
	data := v.Data
	b.importStickers(data)
	if p := data.GetProgress(); p > 0 {
		b.publish(model.Event{Type: model.EventHistorySync, Progress: int(min(p, 100))})
	}
	syncType := data.GetSyncType()
	onDemand := syncType == waHistorySync.HistorySync_ON_DEMAND
	// Only the pairing snapshot carries the phone's unread counts; later
	// chunks (FULL, PUSH_NAME …) would overwrite counts changed since.
	seed := syncType == waHistorySync.HistorySync_INITIAL_BOOTSTRAP || syncType == waHistorySync.HistorySync_RECENT
	if data.GetGlobalSettings().GetAutoUnarchiveChats() {
		// The phone does not say since when; app state does if the setting
		// was ever changed.
		if err := b.st().SeedAutoUnarchive(b.serverNow()); err != nil {
			b.log.Warnf("seed auto-unarchive: %v", err)
		}
	}
	stored := 0
	var previews previewStats
	for _, conv := range data.GetConversations() {
		chatJID, err := types.ParseJID(conv.GetID())
		if err != nil || chatJID.IsEmpty() {
			continue
		}
		previews = previews.add(historyPreviews(conv))
		stored += b.storeConversation(chatJID, conv)
		b.runHistoryHooks(conv)
		if onDemand {
			b.signalHistorySync(b.canon(chatJID).String())
		} else if seed && b.seedUnread(b.canon(chatJID).String(), conv) {
			stored++
		}
	}
	if previews.media > 0 {
		b.log.Infof("history sync %s: %d photos/videos, %d with an embedded preview, %d with only a server thumbnail",
			syncType, previews.media, previews.inline, previews.serverOnly)
	}
	// The contacts' current status updates travel apart from the
	// conversations.
	stored += b.importStatusV3(data.GetStatusV3Messages())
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
	var covers []eventCover
	var changes []*events.Message
	stored := 0
	for _, hm := range conv.GetMessages() {
		web := hm.GetMessage()
		if web == nil {
			continue
		}
		if m, ok := b.historyNotice(chatJID, web); ok {
			b.prepareChat(m.ChatID)
			if seq, inserted, err := b.st().SaveMessageIfAbsent(m); err == nil && inserted {
				m.Seq = seq
				b.warnIf(b.touchChat(m, false), "touch history notice", m)
				stored++
			} else if err != nil {
				b.log.Warnf("history notice %s/%s: %v", m.ChatID, m.ID, err)
			}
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
		c.raw = evt
		switch c.op {
		case opSave:
			c.msg.Status = statusFromWeb(web.GetStatus())
			if !c.msg.FromMe {
				// Received messages have no send state; an unset proto
				// status reads as ERROR and must not mark them failed.
				c.msg.Status = model.StatusSent
			}
			if b.saveNew(c, false) {
				stored++
			}
			if c.event != nil && !c.event.Invite {
				b.importEventResponses(c.event, web.GetEventResponses())
			}
		case opPollVote:
			// Votes in history arrive encrypted without the live context;
			// the phone re-sends current tallies live.
		case opSkip:
			if evt.Message.GetSecretEncryptedMessage().GetSecretEncType() == waE2E.SecretEncryptedMessage_EVENT_EDIT || evt.Message.GetEncEventResponseMessage() != nil {
				changes = append(changes, evt)
			} else if cover, ok := b.eventCoverFor(evt); ok {
				covers = append(covers, cover)
			}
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
	// Side messages can precede their event in a history batch. Apply them
	// after creation, in time order, with the same checks as live delivery.
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].Info.Timestamp.Before(changes[j].Info.Timestamp) })
	for _, update := range changes {
		if r := update.Message.GetEncEventResponseMessage(); r != nil {
			b.applyEventResponse(update, r)
		} else {
			b.applyEventEdit(update, update.Message.GetSecretEncryptedMessage())
		}
	}
	for _, cover := range covers {
		b.saveEventCover(cover, false)
	}
	return stored
}

// seedUnread copies the phone's unread count and marked-unread flag of a
// conversation (pairing history sync) into the chat row and reports
// whether it changed anything. A conversation the phone marked unread
// keeps its count (often 0) and gets the mark: the chat list shows a dot
// while the count is 0. Archived and muted chats keep their count like on
// the phone (the UI leaves archived chats out of the main list); the open
// chat stays read, and a count of zero without a mark never creates a chat
// row.
//
// The snapshot is older than anything seen live, so it applies at most once
// per chat and session and never undoes local state: a chat read here (or
// on another device) or already seeded is left alone, and a count a live
// message raised is never lowered.
func (b *Backend) seedUnread(chatID string, conv *waHistorySync.Conversation) bool {
	marked := conv.GetMarkedAsUnread()
	if conv.UnreadCount == nil && !marked {
		return false
	}
	n := int(min(conv.GetUnreadCount(), maxSeededUnread))
	b.unreadMu.Lock()
	defer b.unreadMu.Unlock()
	mark := b.unreadMarks[chatID]
	if mark == unreadSettled {
		return false
	}
	if b.isActiveChat(chatID) {
		b.markUnread(chatID, unreadSettled)
		return false
	}
	c, err := b.st().Chat(chatID)
	if err != nil && n == 0 && !marked {
		return false // unknown chat: a zero creates no row
	}
	if n > 0 || marked {
		b.prepareChat(chatID)
	}
	changed := false
	if n != c.Unread && (mark != unreadLive || n > c.Unread) {
		if err := b.st().SetUnread(chatID, n); err != nil {
			b.log.Warnf("history: unread %s: %v", chatID, err)
			return false
		}
		changed = true
	}
	if marked && !c.MarkedUnread {
		if err := b.st().SetMarkedUnread(chatID, true); err != nil {
			b.log.Warnf("history: marked unread %s: %v", chatID, err)
		} else {
			changed = true
		}
	}
	b.markUnread(chatID, unreadSettled)
	return changed
}

// unreadMark records, per chat and session, what last decided its unread
// count, so a late history snapshot cannot undo it.
type unreadMark uint8

const (
	unreadUnset   unreadMark = iota // only the stored count so far
	unreadLive                      // a live message raised it: a seed may raise, never lower
	unreadSettled                   // seeded, or read here or elsewhere: seeds leave it alone
)

// touchChat records a stored message in its chat (TouchChat); a live
// unread one marks the chat's count as live-owned for seedUnread.
func (b *Backend) touchChat(m model.Message, unread bool) error {
	if m.Kind == model.KindGroupNotice {
		return nil
	}
	if !unread {
		return b.st().TouchChat(m.ChatID, m.ID, m.At, false)
	}
	b.unreadMu.Lock()
	defer b.unreadMu.Unlock()
	if err := b.st().TouchChat(m.ChatID, m.ID, m.At, true); err != nil {
		return err
	}
	if b.unreadMarks[m.ChatID] == unreadUnset {
		b.markUnread(m.ChatID, unreadLive)
	}
	return nil
}

// markUnread records chatID's mark. The caller holds unreadMu.
func (b *Backend) markUnread(chatID string, m unreadMark) {
	if b.unreadMarks == nil {
		b.unreadMarks = map[string]unreadMark{}
	}
	b.unreadMarks[chatID] = m
}

// clearUnread resets a chat's unread count (read here or on another of our
// devices); no later history snapshot brings it back.
func (b *Backend) clearUnread(chatID string) error {
	b.unreadMu.Lock()
	defer b.unreadMu.Unlock()
	if err := b.st().ClearUnread(chatID); err != nil {
		return err
	}
	b.markUnread(chatID, unreadSettled)
	return nil
}

// maxSeededUnread bounds an unread count taken from history sync (the UI
// shows "99+" long before).
const maxSeededUnread = 1 << 20

// saveOrphanEdit stores a history edit whose target is not stored (older
// than our history) as the message itself, under the target's ID and marked
// edited — as whatsmeow's ParseWebMessage presents it. It reports whether it
// stored anything; false means the target exists and the edit applies.
//
// The row carries the edit's time, but the message itself is older than the
// chat's stored history, so it never becomes the chat's preview or moves
// the chat up when the chat already has activity; a chat with nothing else
// stored takes it as its preview.
//
// Limitation: "already has activity" is judged when the edit is applied.
// Within one batch the real messages are stored first (the second pass),
// but across batches an orphan edit can arrive in an earlier chunk than the
// chat's real messages: the chat then has nothing yet, so the orphan
// becomes its preview at the edit's time, and a later chunk's real messages
// replace it only if they are at least as new (TouchChat moves forward).
// For the archive (store.UnarchiveOnMessage) the edit's time stands for the
// message's too; the two are at most minutes apart.
func (b *Backend) saveOrphanEdit(c converted) bool {
	exists, err := b.st().HasMessage(c.msg.ChatID, c.target)
	if err != nil || exists {
		return false
	}
	m := c.msg
	m.ID, m.Edited = c.target, true
	return b.saveNew(converted{op: opSave, msg: m, event: m.Event, noBump: true, raw: c.raw, content: c.content}, false)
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
