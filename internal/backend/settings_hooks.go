package backend

// The event-hook side of the notification settings (M6 T8, G3): security
// code changes (Settings.SecurityNotifications) and reactions to our
// messages (ShowReactionNotifications) and statuses (StatusReactions).
// The phone's privacy changes are not handled here: privacyEventHook
// (privacy_sync.go) stores them (ReadReceiptsChanged/MessagesChanged,
// privacyMerge semantics, under settingsSvcMu).
//
// Both kinds of notification go through deliverNotification like message
// notifications: held and summarised during an offline sync, and shown
// as a banner only while the global switch is on (the UI decides that
// from Settings.MessageNotifications; see notifyRule).

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
)

func init() { registerEventHook(settingsEventHook) }

// reactionEmojiMax bounds a reaction's text: the longest real emoji (ZWJ
// families with skin tones) is well below it.
const reactionEmojiMax = 48

// settingsEventHook handles the events behind the notification settings
// above. It runs on whatsmeow's event goroutine after the built-in
// handling (the reaction is stored by then) and reads local data only.
func settingsEventHook(b *Backend, _ *session, evt any) {
	switch v := evt.(type) {
	case *events.IdentityChange:
		b.identityChanged(v)
	case *events.Message:
		b.reactionReceived(v)
	}
}

// settingsNow is the stored settings without network or autostart I/O
// (the in-memory app_settings.json copy).
func settingsNow() model.Settings { return settingsFromMap(settings.Snapshot()) }

// identityChanged announces an explicit security code change of a
// contact while SecurityNotifications is on. Implicit changes (a first
// session with a new device of someone we never talked to) are not shown,
// as on the phone.
func (b *Backend) identityChanged(v *events.IdentityChange) {
	if v.Implicit || v.JID.IsEmpty() || !settingsNow().SecurityNotifications {
		return
	}
	jid := b.canon(v.JID.ToNonAD()).String()
	b.deliverNotification(identityNotification(jid, b.displayName(jid, nil)))
}

// identityNotification is the notification of a security code change
// with contact chatID called name ("" = the JID's user part). Pure.
func identityNotification(chatID, name string) model.Notification {
	if name == "" {
		name = chatID
		if j, err := types.ParseJID(chatID); err == nil && j.User != "" {
			name = j.User
		}
	}
	return model.Notification{ChatID: chatID, Title: i18n.T("Security code changed"),
		Body: i18n.Tf("Your security code with %s changed.", name)}
}

// reactionReceived announces a reaction someone else put on one of our
// messages (or statuses) when the matching setting is on and the chat
// would notify for a message (notifyRule: not muted, archived or on
// screen). Removals, our own reactions from other devices, reactions to
// messages we do not have and reactions whose text is not an emoji are
// ignored.
func (b *Backend) reactionReceived(v *events.Message) {
	r := unwrapMessage(v.Message).GetReactionMessage()
	if r == nil || v.Info.IsFromMe || !reactionEmojiValid(r.GetText()) || r.GetKey().GetID() == "" {
		return
	}
	chatID := b.canon(v.Info.Chat).String()
	sender := b.canon(v.Info.Sender.ToNonAD()).String()
	status := chatID == model.StatusBroadcastJID || r.GetKey().GetRemoteJID() == model.StatusBroadcastJID
	targetChat, notifyChat := chatID, chatID
	if status {
		// A status has no chat to open: the notification opens the
		// reactor's chat.
		targetChat, notifyChat = model.StatusBroadcastJID, sender
	}
	s := settingsNow()
	if (status && !s.StatusReactions) || (!status && !s.ShowReactionNotifications) {
		return
	}
	target, err := b.st().Message(targetChat, r.GetKey().GetID())
	if err != nil || !target.FromMe {
		return
	}
	chat, ok := b.notifyChat(notifyChat, v.Info.ID)
	if !ok {
		return
	}
	names := map[string]string{}
	chat = b.resolveChat(chat, names)
	name := b.displayName(sender, names)
	n := reactionNotification(chat, name, r.GetText(), previewText(target), status, settings.ShowPreviews())
	n.MessageID = target.ID // withdrawn with the message it reacts to
	b.deliverNotification(n)
}

// notifyChat applies notifyRule to an incoming event (a reaction, id) in
// chatID: the stored chat when known. It reports the chat and whether
// the event may notify.
func (b *Backend) notifyChat(chatID, id string) (model.Chat, bool) {
	j, err := types.ParseJID(chatID)
	if err != nil || j.User == "" {
		return model.Chat{}, false
	}
	b.activeMu.RLock()
	active := b.activeChat
	b.activeMu.RUnlock()
	st := notifyState{Enabled: settings.GetNotificationsEnabled(), Live: true,
		Focused: b.windowFocused.Load(), ActiveChat: active, Now: b.now()}
	chat := model.Chat{ID: chatID}
	if stored, err := b.st().Chat(chatID); err == nil {
		chat = stored
	}
	chat.Kind = chatKindFor(j)
	m := model.Message{ID: id, ChatID: chatID, Kind: model.KindText}
	return chat, notifyRule(m, chat, st)
}

// reactionNotification is the notification of senderName's reaction
// emoji to our message (preview: its summary) or, with status, to our
// status, in chat. With previews off only "New reaction" shows. Pure.
func reactionNotification(chat model.Chat, senderName, emoji, preview string, status, showPreviews bool) model.Notification {
	title := chat.Name
	if title == "" {
		title = senderName
	}
	if title == "" {
		title = i18n.T("New reaction")
	}
	if senderName == "" {
		senderName = i18n.T("Someone")
	}
	if preview == "" {
		preview = i18n.T("Message")
	}
	n := model.Notification{ChatID: chat.ID, Title: title}
	switch {
	case !showPreviews:
		n.Body = i18n.T("New reaction")
	case status:
		n.Body = i18n.Tf("%s reacted %s to your status", senderName, emoji)
	default:
		n.Body = i18n.Tf("%s reacted %s to: %s", senderName, emoji, preview)
	}
	return n
}

// reactionEmojiValid reports whether s can be shown as a reaction: valid
// UTF-8 of at most reactionEmojiMax bytes, no spaces, control or format
// characters other than the emoji joiners and selectors, and no ASCII
// other than the keycap bases (digits, '#', '*'), and at least one
// pictograph or keycap, so a notification daemon never sees markup in it.
// Pure.
func reactionEmojiValid(s string) bool {
	if s == "" || len(s) > reactionEmojiMax || !utf8.ValidString(s) {
		return false
	}
	pictographic := false
	for _, r := range s {
		switch {
		case r == 0x200D, r == 0xFE0E, r == 0xFE0F:
			// Zero-width joiner and the variation selectors.
		case r == 0x20E3: // the keycap combiner
			pictographic = true
		case r < utf8.RuneSelf:
			if !strings.ContainsRune("0123456789#*", r) {
				return false
			}
		case r >= 0xE0020 && r <= 0xE007F:
			// Tag characters (subdivision flag sequences).
		case unicode.IsSpace(r), unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return false
		default:
			pictographic = true
		}
	}
	return pictographic
}
