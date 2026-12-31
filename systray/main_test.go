package main

import (
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/shared/socket"
)

func drain(ch chan bool) []bool {
	var got []bool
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
	}{
		{socket.WindowStateMessage(true), true, []bool{true}, nil},
		{socket.WindowStateMessage(false), true, []bool{false}, nil},
		{"notifications_state:on", true, nil, []bool{true}},
		{"notifications_state:off", true, nil, []bool{false}},
		{"", false, nil, nil},
		{"window_state:", false, nil, nil},
		{"bogus", false, nil, nil},
	} {
		if got := handleState(c.msg); got != c.known {
			t.Errorf("handleState(%q) = %v", c.msg, got)
		}
		if w, n := drain(windowVisibleCh), drain(notifStateCh); !slices.Equal(w, c.window) || !slices.Equal(n, c.notifs) {
			t.Errorf("%q: window %v, notifications %v", c.msg, w, n)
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
