package voip

import (
	"context"
	"log"
	"strings"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	waBinary "go.mau.fi/whatsmeow/binary"
)

// Voice chats. To the server a voice chat is a group call with a mark on its
// offer, but nobody is rung: the members are told of it and join when they
// like.
//
// Others' voice chats arrive as up to two offers with the same call ID. The
// first goes to everybody and only announces the chat: the server refuses whoever
// accepts it, but can be asked to be let in (voice_chat_join.go). The second,
// marked as joinable, comes when somebody in the chat rings us, and can be
// answered like a group call. (The marks are from WhiskeySockets/Baileys#3281; WhatsApp
// documents neither.)

// voiceChatAloneAfter is how long a voice chat waits for others, both for the
// first person in it and the last one: as long as on the phone.
const voiceChatAloneAfter = time.Hour

// Why a call that we placed ended without having begun (Info.EndReason).
const (
	EndRefused       = "refused"         // by WhatsApp
	EndGroupTooLarge = "group_too_large" // no voice chat from a linked device in such a group
	EndNoSpeaker     = "no_speaker"      // no speaker could be opened here
	EndNoReply       = "no_reply"        // WhatsApp said nothing to our voice chat
)

// historyVoiceChat is an optional History extension: the call that CallStarted
// reports next is a voice chat.
type historyVoiceChat interface {
	MarkVoiceChat(id string)
}

// PlaceVoiceChat starts a voice chat in the WhatsApp group. members are all the
// others in it.
func (m *Manager) PlaceVoiceChat(ctx context.Context, group string, members []string) error {
	if len(members) > MaxGroupPeople {
		return m.placeLargeVoiceChat(ctx, group, members)
	}
	return m.placeGroup(ctx, group, members, meowcaller.GroupCallOptions{GroupJID: group, VoiceChat: true})
}

// voiceChatMarks reads the marks of an offer: whether it is about a voice chat,
// and whether it only announces it.
func voiceChatMarks(offer *waBinary.Node) (voiceChat, wave bool) {
	if offer == nil {
		return false, false
	}
	at := offer.AttrGetter()
	voiceChat = at.OptionalString("lightweight") == "1"
	return voiceChat, voiceChat && at.OptionalString("joinable") != "1"
}

// rememberVoiceChat records call as a voice chat of our own before it becomes
// the current call.
func (m *Manager) rememberVoiceChat(call *meowcaller.Call, group string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addHeardLocked(&heardCall{id: call.ID(), group: group, engaged: true, Notice: Notice{CallID: call.ID(), GroupJID: group, VoiceChat: true}})
}

// leftVoiceChatLocked: the current call is over for us. If it is a group's voice
// chat with others in it, it goes on, and the user is told that they can go
// back. The server does not say any more who is in it, and not every time that
// it is over: JoinVoiceChat finds out. With nobody left in it, it is over.
func (m *Manager) leftVoiceChatLocked() {
	g := m.group
	if g == nil || !g.voiceChat || g.jid == "" || m.media != m.call {
		return
	}
	c := m.heardLocked(m.call.ID())
	switch {
	case c == nil || c.ended:
		return
	case g.aloneLocked():
		if len(g.people) > 0 { // else we do not know who is in it
			go m.noteEnd(c.id, c.At)
		}
		return
	}
	c.told = true // noteEnd tells of the end
	n := c.Notice
	n.Left = true
	go func() {
		m.noticeMu.Lock()
		defer m.noticeMu.Unlock()
		m.mu.Lock()
		fn, over := m.onNotice, c.ended
		m.mu.Unlock()
		if fn != nil && !over {
			fn(n)
		}
	}()
}

// noteEndReason keeps why call ended for the user, if there is more to say than
// that it did.
func (m *Manager) noteEndReason(call *meowcaller.Call, reason string) {
	code, refused := strings.CutPrefix(reason, "server:")
	if !refused && reason != joinTimeout {
		return
	}
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	m.endReason = EndRefused
	switch {
	case !refused:
		m.endReason = EndNoReply
	case m.joined == call:
		m.endReason = EndJoinRefused
	case code == "412" && m.group != nil && m.group.voiceChat:
		m.endReason = EndGroupTooLarge
	}
	m.mu.Unlock()
	log.Printf("voip: WhatsApp refused call %s (%s)", call.ID(), code)
	m.notify()
}

// ownEndReason is why we hung up on call by ourselves, "" if we did not: the
// library knows such a call as hung up.
func (m *Manager) ownEndReason(call *meowcaller.Call) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call == call && (m.endReason == EndNoReply || m.endReason == EndNoSpeaker || m.endReason == EndNoConnection) {
		return m.endReason
	}
	return ""
}
