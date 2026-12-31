package socket

import "testing"

func TestWindowStateMessages(t *testing.T) {
	for _, visible := range []bool{true, false} {
		got, ok := ParseWindowState(WindowStateMessage(visible))
		if !ok || got != visible {
			t.Errorf("visible %v: round trip = %v, %v", visible, got, ok)
		}
	}
	if WindowStateMessage(true) == WindowStateMessage(false) {
		t.Fatal("shown and hidden read the same")
	}
	for _, msg := range []string{"", "show", "hide", "shutdown", CmdGetWindowState, "window_state:", "window_state:shown ", "WINDOW_STATE:SHOWN", "notifications_state:on"} {
		if _, ok := ParseWindowState(msg); ok {
			t.Errorf("%q read as a window state", msg)
		}
	}
}
