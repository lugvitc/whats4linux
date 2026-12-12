package fake

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// An incoming message is seen (no unread, no notification) only when the
// window is focused and its chat is open, like view.SeenChat.
func TestIncomingSeenRule(t *testing.T) {
	cases := []struct {
		name    string
		focused bool
		active  bool
		seen    bool
	}{
		{"focused+open", true, true, true},
		{"unfocused+open", false, true, false},
		{"focused+other", true, false, false},
		{"unfocused+other", false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newTB(t, Options{Scenario: "default"})
			b.mu.Lock()
			b.order = []string{AliceChatID} // incoming always picks Alice
			b.chats[AliceChatID].Unread = 0
			b.mu.Unlock()
			b.SetWindowFocused(c.focused)
			if c.active {
				b.SetActiveChat(AliceChatID)
			} else {
				b.SetActiveChat(GroupChatID)
			}
			b.incoming()
			if ev := waitEvent(t, b, time.Second); ev.Type != model.EventNewMessage {
				t.Fatalf("event %+v", ev)
			}
			var notified bool
			select {
			case ev := <-b.Events():
				notified = ev.Type == model.EventNotify
			default:
			}
			chats, _ := b.ListChats(bg)
			unread := chatByID(t, chats, AliceChatID).Unread
			if c.seen != (unread == 0) || c.seen == notified {
				t.Fatalf("unread=%d notified=%v, seen=%v", unread, notified, c.seen)
			}
		})
	}
}
