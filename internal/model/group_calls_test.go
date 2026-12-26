package model

import "testing"

func TestCallGroupJoined(t *testing.T) {
	var none *CallGroup
	if none.Joined() != 0 {
		t.Fatal("somebody in no call")
	}
	g := &CallGroup{People: []CallPerson{{State: CallPersonJoined}, {State: CallPersonRinging}, {State: CallPersonJoined}, {State: CallPersonLeft}}}
	if g.Joined() != 2 {
		t.Fatal(g.Joined())
	}
}
