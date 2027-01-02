package backend

import (
	"errors"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// handleEvent handles one whatsmeow event for the current session (tests
// call it directly; the registered handler is handleSessionEvent).
func (b *Backend) handleEvent(evt any) { b.handleSessionEvent(nil, evt) }

// handleSessionEvent is the event handler registered for sess. It runs on
// whatsmeow's goroutine: everything here is local I/O; network work is
// backgrounded. Events of a session that ended or was replaced are dropped
// (checked under eventMu, which Logout drains after ending the session),
// so a late Connected from the old client cannot restart its supervisor
// and nothing it reports reaches the next account. sess nil = current.
func (b *Backend) handleSessionEvent(sess *session, evt any) {
	b.eventMu.RLock()
	defer b.eventMu.RUnlock()
	if b.isClosing() {
		return
	}
	if sess == nil {
		sess = b.cur()
	}
	if sess.isClosed() || b.cur() != sess {
		return
	}
	b.handleBuiltin(evt)
	b.runEventHooks(sess, evt)
}

// handleBuiltin is the built-in handling of one event (see
// handleSessionEvent); registered event hooks run after it.
func (b *Backend) handleBuiltin(evt any) {
	switch v := evt.(type) {
	case *events.Message:
		b.handleMessage(v)
	case *events.Receipt:
		b.handleReceipt(v)
	case *events.HistorySync:
		b.handleHistorySync(v)
	case *events.AppState:
		b.stickerAction(v)
		b.folderAction(v)
		b.callLogNotice(v)
	case *events.LabelEdit, *events.LabelAssociationChat, *events.AppStateSyncComplete:
		b.folderEvent(v)
	case *events.Presence:
		b.handlePresence(v)
	case *events.ChatPresence:
		if v.IsFromMe {
			return // composing on another linked device
		}
		b.publish(model.Event{Type: model.EventTyping, ChatID: b.canon(v.Chat).String(),
			SenderID: b.canon(v.Sender).String(), Typing: v.State == types.ChatPresenceComposing,
			Recording: v.State == types.ChatPresenceComposing && v.Media == types.ChatPresenceMediaAudio})
	case *events.Picture:
		b.refreshAvatar(b.canon(v.JID).String(), v.Remove)
	case *events.PushNameSetting:
		b.handlePushNameSetting()
	case *events.Mute:
		// Mutes set on other devices, including during app-state full sync.
		_ = b.applyMute(b.canon(v.JID).String(), v.Action.GetMuted(), v.Action.GetMuteEndTimestamp())
	case *events.UnarchiveChatsSetting:
		if v.Action != nil && v.Action.UnarchiveChats != nil {
			b.applyAutoUnarchive(v.Action.GetUnarchiveChats(), v.Timestamp)
		}
	case *events.Archive:
		// A device with a slow clock still says which messages it saw.
		at := time.Unix(max(v.Timestamp.Unix(), v.Action.GetMessageRange().GetLastMessageTimestamp()), 0)
		_ = b.applyArchive(b.canon(v.JID).String(), v.Action.GetArchived(), at)
	case *events.Pin:
		_ = b.applyChatPin(b.canon(v.JID).String(), v.Action.GetPinned(), v.Timestamp)
	case *events.MarkChatAsRead:
		b.applyMarkChatAsRead(v)
	case *events.OfflineSyncPreview:
		// Messages missed while offline follow: one summary per chat
		// instead of a notification each.
		b.beginOfflineSync()
	case *events.OfflineSyncCompleted:
		b.endOfflineSync()
	case *events.LoggedOut:
		// Unlinked from the phone or by WhatsApp: wipe and show a fresh QR.
		// The reset waits for this handler to return, so it runs apart.
		b.log.Infof("logged out remotely: %v", v.Reason)
		b.remoteLogout(b.sess.Load())
	default:
		b.handleConnEvent(evt)
	}
}

// handleMessage stores a live message (or applies the operation it carries)
// and publishes the matching event.
func (b *Backend) handleMessage(v *events.Message) {
	if v != nil && v.SourceWebMsg != nil {
		if m, ok := b.historyNotice(v.Info.Chat, v.SourceWebMsg); ok {
			b.prepareChat(m.ChatID)
			seq, inserted, err := b.st().SaveMessageIfAbsent(m)
			if err != nil {
				b.log.Warnf("save live notice %s/%s: %v", m.ChatID, m.ID, err)
			} else if inserted {
				m.Seq = seq
				b.warnIf(b.touchChat(m, false), "touch live notice", m)
				b.publish(model.Event{Type: model.EventNewMessage, ChatID: m.ChatID, Message: &m})
				b.publishChatUpdate(m.ChatID)
			}
			return
		}
	}
	if enc := v.Message.GetSecretEncryptedMessage(); enc != nil {
		switch enc.GetSecretEncType() {
		case waE2E.SecretEncryptedMessage_MESSAGE_EDIT:
			wc := b.client()
			if wc == nil || enc.GetTargetMessageKey().GetID() == "" {
				return
			}
			content, err := wc.DecryptSecretEncryptedMessage(b.ctx, v)
			if err != nil {
				b.log.Warnf("decrypt message edit %s: %v", v.Info.ID, err)
				return
			}
			info := v.Info
			info.ID = enc.GetTargetMessageKey().GetID()
			c := asEdit(convert(info, content, b.canon))
			c.raw = v
			b.apply(c, true)
			return
		case waE2E.SecretEncryptedMessage_EVENT_EDIT:
			b.applyEventEdit(v, enc)
			return
		}
	}
	if resp := v.Message.GetEncEventResponseMessage(); resp != nil {
		b.applyEventResponse(v, resp)
		return
	}
	c := convert(v.Info, v.Message, b.canon)
	c.raw = v
	if c.op == opSkip {
		if cover, ok := b.eventCoverFor(v); ok {
			b.saveEventCover(cover, true)
		}
		return
	}
	if c.op == opPollVote {
		b.handlePollVote(v, c)
		return
	}
	if c.op == opSave && v.Info.IsGroup && !c.msg.FromMe {
		// A live message carries the sender's profile name. Prefer the
		// saved contact immediately, before the first bubble is drawn.
		_, info := b.contactRecord(v.Info.Sender)
		if !blankName(c.msg.SenderName) {
			info.PushName = c.msg.SenderName
		}
		c.msg.SenderName = contactName(info)
	}
	b.apply(c, true)
}

// apply performs one converted operation on the store. live selects
// publishing events (and notifications) — history sync applies quietly.
// It reports whether anything was stored.
func (b *Backend) apply(c converted, live bool) bool {
	m := c.msg
	var err error
	var ev model.Event
	if c.op == opEdit || c.op == opRevoke {
		orig, gerr := b.st().Message(m.ChatID, c.target)
		if gerr == nil && !sameAuthor(orig, m, b.canon) &&
			(c.op != opRevoke || !b.revokeAllowed(m.ChatID, orig.SenderID, m.SenderID)) {
			// Only a message's own sender may edit it; deleting for everyone
			// by someone else (a group admin) needs a revoke authorizer.
			b.log.Warnf("op %d on %s/%s by %s ignored: not the sender", c.op, m.ChatID, c.target, m.SenderID)
			return false
		}
		if gerr == nil && c.op == opEdit && (orig.Kind == model.KindEvent || m.Event != nil) {
			return !orig.Deleted && b.applyCalendarEdit(c)
		}
		err = gerr
	}
	switch {
	case err != nil:
	case c.op == opSave:
		return b.saveNew(c, live)
	case c.op == opEdit:
		err = b.st().EditMessage(m.ChatID, c.target, m.Text, m.Entities)
		ev = model.Event{Type: model.EventMessageUpdate, ChatID: m.ChatID, MessageIDs: []string{c.target}}
		if err == nil {
			if stored, gerr := b.st().Message(m.ChatID, c.target); gerr == nil {
				ev.Message = &stored
			}
		}
	case c.op == opRevoke:
		err = b.st().MarkDeleted(m.ChatID, c.target)
		ev = model.Event{Type: model.EventMessageDeleted, ChatID: m.ChatID, MessageIDs: []string{c.target}}
	case c.op == opReaction:
		// Our own reactions are keyed by our canonical JID whatever form
		// the echo carries; an older reaction than the one recorded for
		// the sender is dropped (actions_reacttimes.go).
		if own := b.ownJID(); m.FromMe && own != "" {
			m.SenderID, c.msg.SenderID = own, own
		}
		at := reactionTime(c.content, m.At)
		key := reactionTimeKey(m.ChatID, c.target, m.SenderID)
		if b.reactTimes().newer(key, unixMS(at)) || b.historyReactTimes().newer(key, unixMS(at)) {
			b.log.Debugf("older reaction of %s on %s/%s ignored", m.SenderID, m.ChatID, c.target)
			return false
		}
		// Recorded only once stored: a reaction to a message we do not
		// have yet must not hide the copy a later history sync brings.
		if err = b.st().AddReaction(m.ChatID, c.target, m.SenderID, c.emoji); err == nil {
			b.reactTimes().record(key, unixMS(at))
		}
		ev = model.Event{Type: model.EventReaction, ChatID: m.ChatID, MessageIDs: []string{c.target},
			SenderID: m.SenderID, Emoji: c.emoji, At: at}
	case c.op == opPin:
		err = b.st().ApplyMessagePin(m.ChatID, c.target, m.SenderID, c.pin, m.At, c.expiry)
		ev = model.Event{Type: model.EventPinsChanged, ChatID: m.ChatID}
	default:
		return false
	}
	if errors.Is(err, store.ErrNotFound) {
		// The target was never stored (older than our history): nothing to show.
		b.log.Debugf("op %d on unstored message %s/%s skipped", c.op, m.ChatID, c.target)
		return false
	}
	if err != nil {
		b.log.Warnf("op %d on %s/%s: %v", c.op, m.ChatID, c.target, err)
		return false
	}
	b.runOpHooks(c, live)
	if live {
		b.publish(ev)
		if c.op == opEdit || c.op == opRevoke {
			// The chat list preview shows the last message: refresh it.
			b.publishChatUpdate(m.ChatID)
		}
	}
	return true
}

// saveNew inserts a new message with its aux rows and bumps its chat. A
// message that is already stored is left alone: re-saving would undo edits
// and deletions applied since (store.SaveMessage overwrites text).
func (b *Backend) saveNew(c converted, live bool) bool {
	_, ok := b.saveNewMsg(c, live)
	return ok
}

// saveNewMsg is saveNew returning the message as stored: after the save
// hooks ran and with its arrival sequence.
func (b *Backend) saveNewMsg(c converted, live bool) (model.Message, bool) {
	m := c.msg
	if c.event != nil && c.event.Invite {
		c.event.HostName = m.SenderName
		if c.raw != nil {
			applyInviteMetadata(c.event, c.raw.SourceWebMsg.GetEventInviteAdditionalMetadata())
		}
	}
	exists, err := b.st().HasMessage(m.ChatID, m.ID)
	if err != nil {
		b.log.Warnf("check message %s/%s: %v", m.ChatID, m.ID, err)
		return m, false
	}
	if exists {
		if c.event != nil {
			b.restoreCalendar(c)
		}
		// Linked-device echoes and history can settle an interrupted send.
		if m.FromMe && m.Status >= model.StatusSent && m.Status <= model.StatusPlayed {
			b.advanceStatus(m.ChatID, []string{m.ID}, m.Status)
		}
		if c.media != nil {
			if _, err := b.st().Media(m.ChatID, m.ID); errors.Is(err, store.ErrNotFound) {
				b.warnIf(b.st().SaveMedia(m.ChatID, m.ID, *c.media), "restore media", m)
			}
		}
		return m, false
	}
	b.runSaveHooks(&m, c.content, c.raw, live || c.sent)
	b.prepareChat(m.ChatID)
	var seq int64
	if c.media != nil {
		seq, err = b.st().SaveMessageSeqWithMedia(m, *c.media)
	} else {
		seq, err = b.st().SaveMessageSeq(m)
	}
	if err != nil {
		b.log.Warnf("save message %s/%s: %v", m.ChatID, m.ID, err)
		return m, false
	}
	m.Seq = seq // published copies carry the arrival order
	if m.Event != nil && m.Event.Invite {
		b.cacheInviteCover(c, m.Event)
	}
	if m.Kind == model.KindUnsupported {
		// Field names only (never content): identifies the type to support.
		b.log.Infof("unsupported message %s in %s: %v", m.ID, m.ChatID, contentFields(c.content))
	}
	if c.preview != nil {
		b.warnIf(b.st().SaveLinkPreview(m.ChatID, m.ID, *c.preview), "save link preview", m)
	}
	if c.poll != nil {
		b.warnIf(b.st().SavePoll(m.ChatID, m.ID, *c.poll), "save poll", m)
	}
	if c.card != nil {
		b.warnIf(b.st().SaveBusinessCard(m.ChatID, m.ID, *c.card), "save business card", m)
	}
	b.runStoredHooks(m, live || c.sent)
	// Unsupported payloads are kept but hidden (store.Hidden: reads skip
	// them, the chat previews its newest visible message); they never count
	// as unread, notify or reach the UI live. A message counts as unread
	// unless it is seen (window focused with its chat open), the same
	// predicate that suppresses its notification.
	hidden := store.Hidden(m)
	unread := live && !m.FromMe && !m.Kind.IsNotice() && !hidden && !b.seen(m.ChatID)
	if !c.noBump || !b.chatHasActivity(m.ChatID) {
		b.warnIf(b.touchChat(m, unread), "touch chat", m)
	}
	if live && !hidden {
		pub := []model.Message{m} // enriched copy; m stays as stored
		b.enrich(m.ChatID, pub)
		b.publish(model.Event{Type: model.EventNewMessage, ChatID: m.ChatID, Message: &pub[0]})
	}
	if !m.FromMe {
		moved, err := b.st().UnarchiveOnMessage(m.ChatID)
		b.warnIf(err, "auto-unarchive", m)
		if moved && live {
			b.publishChatUpdate(m.ChatID) // after the message: the row already counts it
		}
	}
	b.maybeNotify(m, live)
	return m, true
}

// chatHasActivity reports whether a chat already shows a last message
// (unknown chats and read errors count as none).
func (b *Backend) chatHasActivity(chatID string) bool {
	c, err := b.st().Chat(chatID)
	return err == nil && !c.LastAt.IsZero()
}

func (b *Backend) warnIf(err error, what string, m model.Message) {
	if err != nil {
		b.log.Warnf("%s %s/%s: %v", what, m.ChatID, m.ID, err)
	}
}

// maybeNotify publishes EventNotify for a saved message that passes
// notifyRule: live (history sync never notifies), honouring window focus,
// the open chat and per-chat mute and archive state (including state
// synced from the phone). The global switch is not checked: the UI shows
// the banner only while it is on and plays the incoming sound per
// Settings.IncomingSounds either way. The rule is first checked
// without the stored chat (no database read for history, own or on-screen
// messages); the stored chat can only add reasons not to notify.
func (b *Backend) maybeNotify(m model.Message, live bool) {
	j, err := types.ParseJID(m.ChatID)
	if err != nil {
		return
	}
	b.activeMu.RLock()
	active := b.activeChat
	b.activeMu.RUnlock()
	st := notifyState{
		Live:    live,
		Focused: b.windowFocused.Load(), ActiveChat: active, Now: b.now(),
	}
	chat := model.Chat{ID: m.ChatID, Kind: chatKindFor(j)}
	if !notifyRule(m, chat, st) {
		return
	}
	if stored, err := b.st().Chat(m.ChatID); err == nil {
		chat = stored
		chat.Kind = chatKindFor(j)
	}
	if !notifyRule(m, chat, st) {
		return
	}
	chat = b.resolveChat(chat, map[string]string{})
	b.deliverNotification(notificationFor(m, chat))
}

// handleReceipt persists delivery/read receipts for our messages and
// read-on-another-device for incoming ones.
//
// Receipt hooks (registerReceiptHook) are consulted first; when one
// reports the receipt handled, the built-in message-status advance below
// is skipped. The read-elsewhere unread handling always runs.
func (b *Backend) handleReceipt(v *events.Receipt) {
	handled := b.runReceiptHooks(v)
	chat := b.canon(v.Chat).String()
	if readElsewhere(v) {
		if chat == model.StatusBroadcastJID {
			b.statusReadElsewhere(v.MessageIDs)
			return
		}
		// Read on another of our devices: the chat is no longer unread here
		// (nor marked unread; that device syncs the mark itself).
		if err := b.clearUnread(chat); err != nil {
			b.log.Warnf("clear unread %s: %v", chat, err)
			return
		}
		b.setMarked(chat, false)
		b.publishChatUpdate(chat)
		return
	}
	st, ok := receiptStatus(v.Type)
	if handled || !ok || v.IsFromMe || len(v.MessageIDs) == 0 {
		return
	}
	// Fallback only: the M3 receipts hook (actions_receipts.go) handles
	// delivered/read/played receipts of direct chats and groups; what
	// reaches here (server errors, broadcast lists, group receipts without
	// a sender) is capped as receiptStatusIn documents.
	st = receiptStatusIn(chatKindFor(b.canon(v.Chat)), st)
	b.advanceStatus(chat, v.MessageIDs, st)
}

// readElsewhere reports whether a receipt says one of our other devices
// (the phone) read the chat: "read-self" when read receipts are off,
// "read" sent by ourselves when they are on.
func readElsewhere(v *events.Receipt) bool {
	return v.Type == types.ReceiptTypeReadSelf || (v.Type == types.ReceiptTypeRead && v.IsFromMe)
}

// advanceStatus stores a delivery status and publishes EventMessageStatus
// for the messages whose status actually advanced.
func (b *Backend) advanceStatus(chatID string, ids []string, st model.MessageStatus) {
	changed, err := b.st().AdvanceStatus(chatID, ids, st)
	if err != nil {
		b.log.Warnf("set status %s: %v", chatID, err)
		return
	}
	if len(changed) > 0 {
		b.publish(model.Event{Type: model.EventMessageStatus, ChatID: chatID, MessageIDs: changed, NewStatus: st})
	}
}

// publishChatUpdate re-reads one chat and publishes it as EventChatUpdate.
func (b *Backend) publishChatUpdate(chatID string) {
	c, err := b.st().Chat(chatID)
	if err != nil {
		b.log.Debugf("chat update %s: %v", chatID, err)
		return
	}
	c = b.resolveChat(c, map[string]string{})
	b.publish(model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &c})
}

// applyMute persists a mute change: muteEnd is whatsmeow's mute end
// (unix ms, or <= 0 for forever).
func (b *Backend) applyMute(chatID string, muted bool, muteEnd int64) error {
	until := mutedUntil(muted, muteEnd)
	if err := b.st().UpsertChat(store.ChatPatch{JID: chatID, MutedUntil: &until}); err != nil {
		b.log.Warnf("persist mute %s: %v", chatID, err)
		return err
	}
	ev := model.Event{Type: model.EventChatMuted, ChatID: chatID,
		Muted: until.Equal(store.MuteForever) || until.After(time.Now())}
	// Chat carries the stored row, so a timed mute shows its end.
	if c, err := b.st().Chat(chatID); err == nil {
		c = b.resolveChat(c, map[string]string{})
		ev.Chat = &c
	}
	b.publish(ev)
	return nil
}

// mutedUntil converts a whatsmeow mute end timestamp into the stored mute:
// zero = not muted, store.MuteForever, or the end time. App-state mute ends
// are unix milliseconds; second-based values are accepted too.
func mutedUntil(muted bool, end int64) time.Time {
	switch {
	case !muted:
		return time.Time{}
	case end <= 0:
		return store.MuteForever
	case end > 1e11:
		return time.UnixMilli(end)
	default:
		return time.Unix(end, 0)
	}
}

// applyAutoUnarchive persists whether new messages unarchive chats, set at
// at, and refreshes the chat list when chats moved.
func (b *Backend) applyAutoUnarchive(on bool, at time.Time) {
	moved, err := b.st().SetAutoUnarchive(on, at)
	if err != nil {
		b.log.Warnf("persist auto-unarchive: %v", err)
	}
	if moved {
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}

// applyArchive persists that the user archived a chat, which covers its
// messages up to at, or unarchived it.
func (b *Backend) applyArchive(chatID string, archived bool, at time.Time) error {
	if err := b.st().SetArchive(chatID, archived, at); err != nil {
		b.log.Warnf("persist archive %s: %v", chatID, err)
		return err
	}
	b.publishChatUpdate(chatID)
	return nil
}

func (b *Backend) applyChatPin(chatID string, pinned bool, at time.Time) error {
	var pinnedAt time.Time
	if pinned {
		pinnedAt = at
		if pinnedAt.IsZero() {
			pinnedAt = time.Now()
		}
	}
	if err := b.st().UpsertChat(store.ChatPatch{JID: chatID, PinnedAt: &pinnedAt}); err != nil {
		b.log.Warnf("persist pin %s: %v", chatID, err)
		return err
	}
	b.publishChatUpdate(chatID)
	return nil
}
