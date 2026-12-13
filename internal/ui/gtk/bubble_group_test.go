package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// TestBreakSystemGroupsLast: the bubble before a system row (pin notice)
// ends its run (gets the last-in-group corner) and the notice itself is
// first and last; a day separator ends runs on its own, so a notice right
// after midnight leaves the previous day's last bubble as it was.
func TestBreakSystemGroupsLast(t *testing.T) {
	isolateExtensions(t)
	registerSystemRow(model.KindPinNotice, noSystem)
	day2 := chatT0.Add(24 * time.Hour)
	msgs := []model.Message{
		{ID: "1", SenderID: "a", At: chatT0},
		{ID: "2", SenderID: "a", At: chatT0.Add(time.Second)},
		{ID: "p1", SenderID: "a", At: chatT0.Add(2 * time.Second), Kind: model.KindPinNotice},
		{ID: "3", SenderID: "a", At: chatT0.Add(3 * time.Second)},
		{ID: "4", SenderID: "a", At: chatT0.Add(4 * time.Second)}, // last before midnight
		{ID: "p2", SenderID: "a", At: day2, Kind: model.KindPinNotice},
		{ID: "5", SenderID: "a", At: day2.Add(time.Second)},
		{ID: "6", SenderID: "a", At: day2.Add(2 * time.Second)},
		{ID: "p3", SenderID: "b", At: day2.Add(3 * time.Second), Kind: model.KindPinNotice}, // newest row
	}
	got := map[string]view.Row{}
	for _, r := range breakSystemGroups(view.BuildRows(msgs, day2), extensions) {
		if r.Msg != nil {
			got[r.Msg.ID] = r
		}
	}
	want := map[string][2]bool{ // first, last
		"1": {true, false}, "2": {false, true}, "p1": {true, true},
		"3": {true, false}, "4": {false, true}, "p2": {true, true},
		"5": {true, false}, "6": {false, true}, "p3": {true, true},
	}
	for id, w := range want {
		if r := got[id]; r.FirstInGroup != w[0] || r.LastInGroup != w[1] {
			t.Errorf("%s: first=%v last=%v, want %v", id, r.FirstInGroup, r.LastInGroup, w)
		}
	}
}
