package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallSecond(t *testing.T) {
	s := &model.SecondCall{ID: "b", PeerJID: "p", ChatJID: "c", Name: "Bo", Video: true}
	c, ok := callSecond(model.Call{ID: "a", State: model.CallStateActive, Second: s})
	if !ok || c.ID != "b" || c.PeerJID != "p" || c.ChatJID != "c" || c.Name != "Bo" || !c.Video || !callRinging(c) {
		t.Errorf("%+v %v", c, ok)
	}
	for _, c := range []model.Call{
		{ID: "a", State: model.CallStateActive},
		{ID: "a", State: model.CallStateEnded, Second: s},
		{State: model.CallStateIdle, Second: s},
	} {
		if got, ok := callSecond(c); ok {
			t.Errorf("%+v: %+v", c, got)
		}
	}
}

func TestCallTakesOver(t *testing.T) {
	ringing := model.Call{ID: "a", Direction: model.CallIncoming, State: model.CallStateRinging}
	for want, c := range map[string]model.Call{
		"Answer":            ringing,
		"End call & answer": {ID: "a", State: model.CallStateActive},
		"Leave & answer":    {ID: "a", State: model.CallStateActive, Group: &model.CallGroup{}},
	} {
		if got := callTakesOver(c); got != want {
			t.Errorf("%q, want %q", got, want)
		}
		if n := (callNotice{Ends: want}); n.answer() != want {
			t.Errorf("notification: %q", n.answer())
		}
	}
}
