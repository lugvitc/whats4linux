package gtkui

import (
	"errors"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// L7: a logout that wiped the account but needs a restart is not reported
// as a failed logout.
func TestLogoutFailureToast(t *testing.T) {
	if got := logoutFailureToast(fmt.Errorf("reset: %w", errors.Join(model.ErrRestartNeeded, errors.New("disk")))); got != toastRestartNeeded {
		t.Fatalf("restart needed: %q", got)
	}
	if got := logoutFailureToast(errors.New("backend: not ready")); got != toastLogoutFailed {
		t.Fatalf("plain failure: %q", got)
	}
	// A failed server unlink after the local wipe is a specific warning,
	// not the generic "couldn't log out" (issue #148).
	if got := logoutFailureToast(fmt.Errorf("unlink: %w", model.ErrDeviceUnlinkFailed)); got != toastDeviceUnlinkFailed {
		t.Fatalf("unlink warning: %q", got)
	}
	// Restart-needed stays the higher-priority message when both occur.
	both := errors.Join(model.ErrRestartNeeded, model.ErrDeviceUnlinkFailed)
	if got := logoutFailureToast(both); got != toastRestartNeeded {
		t.Fatalf("restart priority: %q", got)
	}
}

// I4: the list counts the open chat's messages only while the window is
// unfocused (one "seen" rule with the backend), and keeps the backend's
// count for it then.
func TestChatListSeenRule(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.selected = "a@s.whatsapp.net"
	msg := func(id string) model.Event {
		return model.Event{Type: model.EventNewMessage, Message: &model.Message{ChatID: "a@s.whatsapp.net", ID: id, At: chatT0}}
	}
	l.apply(msg("1"))
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 0 {
		t.Fatalf("focused+open counted: %d", c.Unread)
	}
	l.unfocused = true
	l.apply(msg("2"))
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 1 {
		t.Fatalf("unfocused+open not counted: %d", c.Unread)
	}
	// A chat update with the backend's count keeps it while unfocused…
	l.apply(model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{ID: "a@s.whatsapp.net", Name: "Alice", LastAt: chatT0, Unread: 1}})
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 1 {
		t.Fatalf("unfocused update zeroed: %d", c.Unread)
	}
	// …and so does a full reload.
	l.set([]model.Chat{{ID: "a@s.whatsapp.net", Unread: 1, LastAt: chatT0}})
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 1 {
		t.Fatalf("unfocused reload zeroed: %d", c.Unread)
	}
	// Focused, the open chat shows no count.
	l.unfocused = false
	l.set([]model.Chat{{ID: "a@s.whatsapp.net", Unread: 1, LastAt: chatT0}})
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 0 {
		t.Fatalf("focused reload kept: %d", c.Unread)
	}
}
