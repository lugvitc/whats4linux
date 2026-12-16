//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestIncomingTyping(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	const group = "grp@g.us"
	const alice = "alice@s.whatsapp.net"
	const bob = "bob@s.whatsapp.net"
	const unknown = "789@lid"
	b.chats[2].LastMessage = "previous"
	preview := func(u *ui, id string) string {
		for _, row := range u.sidebar.rows {
			if row.id == id {
				return row.preview.Text()
			}
		}
		return ""
	}
	typing := func(u *ui, chat, sender string, active, voice bool) {
		u.handle(model.Event{Type: model.EventTyping, ChatID: chat, SenderID: sender, Typing: active, Recording: voice})
	}
	runUISteps(t, b, Options{}, steps(stepLoaded,
		uiStep{"activity before opening", func(u *ui) bool {
			if u.sidebar.selfJID == "" || preview(u, alice) != "hi" {
				return false
			}
			typing(u, group, "me:2@s.whatsapp.net", true, false)
			typing(u, group, alice, true, false)
			typing(u, alice, alice, true, false)
			if preview(u, group) != "Alice is typing…" || preview(u, alice) != "typing…" || preview(u, bob) != "yo" {
				failf("previews %q %q %q", preview(u, group), preview(u, alice), preview(u, bob))
			}
			return true
		}}, stepOpen(group),
		uiStep{"header and sidebar agree", func(u *ui) bool {
			check := func(want string) {
				if u.chatView.Subtitle() != want || preview(u, group) != want {
					failf("header %q preview %q want %q", u.chatView.Subtitle(), preview(u, group), want)
				}
			}
			check("Alice is typing…")
			v := u.chatView
			if !v.typingBubble.RevealChild() || v.typingAvatars[0].id != alice {
				failf("expected Alice's typing bubble")
			}
			v.setDetached(true)
			if v.typingBubble.RevealChild() {
				failf("typing shown in detached history")
			}
			v.setDetached(false)
			typing(u, group, bob, true, false)
			check("Alice and Bob are typing…")
			if !v.typingStack.Visible() || v.typingAvatars[0].id != alice || v.typingAvatars[1].id != bob ||
				!v.typingAvatars[1].box.Visible() || v.typingAvatars[2].box.Visible() || v.typingMore.Visible() {
				failf("expected Alice and Bob together")
			}
			typing(u, group, unknown, true, false)
			typing(u, group, "fourth@lid", true, false)
			if v.typingAvatars[2].id != unknown || !v.typingMore.Visible() || v.typingMore.Text() != "+1" {
				failf("expected three avatars and an overflow count")
			}
			typing(u, group, "fourth@lid", false, false)
			typing(u, group, unknown, false, false)
			typing(u, group, alice, false, false)
			if !v.typingBubble.RevealChild() || v.typingAvatars[0].id != bob ||
				v.typingAvatars[1].box.Visible() || v.typingAvatars[1].id != "" || v.typingMore.Visible() {
				failf("expected Bob after Alice stopped")
			}
			typing(u, group, bob, true, true)
			if v.typingBubble.RevealChild() {
				failf("recording showed typing dots")
			}
			check("Bob is recording audio…")
			typing(u, group, bob, false, false)
			typing(u, alice, alice, false, false)
			if preview(u, group) != "previous" || u.chatView.Subtitle() != "" || preview(u, alice) != "hi" {
				failf("old previews not restored %q %q", preview(u, group), preview(u, alice))
			}
			typing(u, group, unknown, true, false)
			u.chatView.input.members.show(u.chatView.input, []view.Member{{JID: unknown, Name: "Morgan"}})
			check("Morgan is typing…")
			u.handle(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "reply", ChatID: group, Kind: model.KindText, Text: "new", SenderID: unknown, SenderName: "Morgan", At: time.Now()}})
			if v.typingBubble.RevealChild() || u.chatView.Subtitle() != "" || preview(u, group) == "Morgan is typing…" || len(u.sidebar.typing) != 0 || u.sidebar.typingTimer != 0 {
				failf("message did not clear typing")
			}
			return true
		}}, stepOpen(alice),
		uiStep{"direct chat has dots only", func(u *ui) bool {
			typing(u, alice, alice, true, false)
			if !u.chatView.typingBubble.RevealChild() || u.chatView.typingStack.Visible() {
				failf("expected typing dots without group avatars")
			}
			return true
		}})...)
}

func TestSidebarTypingTimeout(t *testing.T) {
	testUI(t)
	s, _ := newTestSidebar(t, nil)
	const id = "a@s.whatsapp.net"
	s.SetChats([]model.Chat{{ID: id, Name: "A", LastMessage: "original"}})
	ev := model.Event{Type: model.EventTyping, ChatID: id, SenderID: id, Typing: true}
	s.Apply(ev)
	s.refreshTyping(id, chatT0.Add(view.TypingTimeout))
	if len(s.typing) != 0 {
		t.Fatal("stale presence")
	}
	s.Apply(ev)
	s.Reset()
	if s.typing != nil || s.typingTimer != 0 {
		t.Fatal("typing survived reset")
	}
}
