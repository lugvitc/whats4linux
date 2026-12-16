package backend

import (
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Disappearing messages on the send path (M3 ↔ M5 B1b): an outgoing
// content message to a chat with a disappearing timer carries the timer in
// ContextInfo.Expiration, so the recipients' devices delete it on time
// (and show it as a disappearing message).

func init() { registerSendMutator(expirationMutator) }

// expirationMutator sets ContextInfo.Expiration of an outgoing content
// message to chatID's timer (chatExpiration: local data only) when the
// timer is on and the message does not carry an expiration already. A
// plain-text Conversation becomes the equivalent ExtendedTextMessage (only
// that one carries a ContextInfo). Reactions, pins, revokes, poll votes and
// other non-content messages are left alone.
func expirationMutator(b *Backend, chatID string, msg *waE2E.Message) {
	if msg == nil {
		return
	}
	secs := b.chatExpiration(chatID)
	if secs == 0 {
		return
	}
	ci := ensureContextInfo(msg)
	if ci == nil || ci.GetExpiration() != 0 {
		return
	}
	ci.Expiration = proto.Uint32(secs)
}

// ensureContextInfo returns the ContextInfo of a content message, creating
// it when missing (a Conversation turns into an ExtendedTextMessage); nil
// for messages that carry none.
func ensureContextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	if msg.Conversation != nil && msg.ExtendedTextMessage == nil {
		msg.ExtendedTextMessage = &waE2E.ExtendedTextMessage{Text: msg.Conversation}
		msg.Conversation = nil
	}
	type carrier interface{ GetContextInfo() *waE2E.ContextInfo }
	var set func(*waE2E.ContextInfo)
	var c carrier
	switch {
	case msg.ExtendedTextMessage != nil:
		c, set = msg.ExtendedTextMessage, func(ci *waE2E.ContextInfo) { msg.ExtendedTextMessage.ContextInfo = ci }
	case msg.ImageMessage != nil:
		c, set = msg.ImageMessage, func(ci *waE2E.ContextInfo) { msg.ImageMessage.ContextInfo = ci }
	case msg.VideoMessage != nil:
		c, set = msg.VideoMessage, func(ci *waE2E.ContextInfo) { msg.VideoMessage.ContextInfo = ci }
	case msg.AudioMessage != nil:
		c, set = msg.AudioMessage, func(ci *waE2E.ContextInfo) { msg.AudioMessage.ContextInfo = ci }
	case msg.DocumentMessage != nil:
		c, set = msg.DocumentMessage, func(ci *waE2E.ContextInfo) { msg.DocumentMessage.ContextInfo = ci }
	case msg.StickerMessage != nil:
		c, set = msg.StickerMessage, func(ci *waE2E.ContextInfo) { msg.StickerMessage.ContextInfo = ci }
	case msg.ContactMessage != nil:
		c, set = msg.ContactMessage, func(ci *waE2E.ContextInfo) { msg.ContactMessage.ContextInfo = ci }
	case msg.LocationMessage != nil:
		c, set = msg.LocationMessage, func(ci *waE2E.ContextInfo) { msg.LocationMessage.ContextInfo = ci }
	case msg.PollCreationMessage != nil:
		c, set = msg.PollCreationMessage, func(ci *waE2E.ContextInfo) { msg.PollCreationMessage.ContextInfo = ci }
	case msg.PollCreationMessageV2 != nil:
		c, set = msg.PollCreationMessageV2, func(ci *waE2E.ContextInfo) { msg.PollCreationMessageV2.ContextInfo = ci }
	case msg.PollCreationMessageV3 != nil:
		c, set = msg.PollCreationMessageV3, func(ci *waE2E.ContextInfo) { msg.PollCreationMessageV3.ContextInfo = ci }
	case msg.PollCreationMessageV6 != nil:
		c, set = msg.PollCreationMessageV6, func(ci *waE2E.ContextInfo) { msg.PollCreationMessageV6.ContextInfo = ci }
	default:
		return nil
	}
	ci := c.GetContextInfo()
	if ci == nil {
		ci = &waE2E.ContextInfo{}
		set(ci)
	}
	return ci
}
