package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallMissedTitle(t *testing.T) {
	group := &model.CallGroup{JID: "g@g.us"}
	for _, tc := range []struct {
		c     model.Call
		calls int
		want  string
	}{
		{model.Call{}, 1, "Missed voice call"},
		{model.Call{Video: true}, 1, "Missed video call"},
		{model.Call{Group: group}, 1, "Missed group call"},
		{model.Call{Group: group, Video: true}, 1, "Missed group video call"},
		{model.Call{Group: &model.CallGroup{JID: "g@g.us", VoiceChat: true}}, 1, "Missed voice chat invitation"},
		{model.Call{Video: true}, 2, "2 missed calls"},
	} {
		if got := callMissedTitle(tc.c, tc.calls); got != tc.want {
			t.Errorf("%+v ×%d: %q, want %q", tc.c, tc.calls, got, tc.want)
		}
	}
}

func TestCallChatOf(t *testing.T) {
	if got := callChatOf(model.Call{ChatJID: "c", PeerJID: "p"}); got != "c" {
		t.Error(got)
	}
	if got := callChatOf(model.Call{PeerJID: "p"}); got != "p" {
		t.Error(got)
	}
}

func TestCallBackLabel(t *testing.T) {
	for action, want := range map[string]string{actionCallBack: "Call back", actionCallBackVideo: "Call back with video"} {
		if got := (callNotice{CallBack: action}).callBackLabel(); got != want {
			t.Errorf("%s: %q", action, got)
		}
	}
}
