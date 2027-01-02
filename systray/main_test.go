package main

import (
	"bytes"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/packaging"
	"github.com/lugvitc/whats4linux/shared/socket"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

func drain[T any](ch chan T) []T {
	var got []T
	for {
		select {
		case v := <-ch:
			got = append(got, v)
		default:
			return got
		}
	}
}

func TestHandleState(t *testing.T) {
	for _, c := range []struct {
		msg            string
		known          bool
		window, notifs []bool
		icons          []string
	}{
		{socket.WindowStateMessage(true), true, []bool{true}, nil, nil},
		{socket.WindowStateMessage(false), true, []bool{false}, nil, nil},
		{"notifications_state:on", true, nil, []bool{true}, nil},
		{"notifications_state:off", true, nil, []bool{false}, nil},
		{socket.TrayIconMessage("white"), true, nil, nil, []string{"white"}},
		{"", false, nil, nil, nil},
		{"window_state:", false, nil, nil, nil},
		{"bogus", false, nil, nil, nil},
	} {
		if got := handleState(c.msg); got != c.known {
			t.Errorf("handleState(%q) = %v", c.msg, got)
		}
		if w, n, i := drain(windowVisibleCh), drain(notifStateCh), drain(iconCh); !slices.Equal(w, c.window) || !slices.Equal(n, c.notifs) || !slices.Equal(i, c.icons) {
			t.Errorf("%q: window %v, notifications %v, icons %v", c.msg, w, n, i)
		}
	}
}

// States that arrive before the menu exists never block the socket, and the
// latest one is kept.
func TestPushLatestKeepsNewest(t *testing.T) {
	ch := make(chan bool, 2)
	for i := range 101 {
		pushLatest(ch, i%2 == 0)
	}
	got := drain(ch)
	if len(got) != 2 || !got[1] {
		t.Fatalf("kept %v, want the newest (true) last", got)
	}
}

// The app's own icon, unless the app asks for a one-colour one the helper has.
func TestTrayIcon(t *testing.T) {
	for _, style := range []string{trayicon.White, trayicon.Black} {
		if !bytes.Equal(trayIcon(style), trayicon.Image(style)) {
			t.Errorf("%q is not its own picture", style)
		}
	}
	for _, style := range []string{trayicon.Color, "", "later"} {
		if !bytes.Equal(trayIcon(style), packaging.Icon) {
			t.Errorf("%q is not the app's icon", style)
		}
	}
}
