package gtkui

import (
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestRaisedHandsComeFirst(t *testing.T) {
	g := &model.CallGroup{People: groupTestPeople()}
	g.People[0].HandRaised = true // zoe, in the call
	g.People[1].HandRaised = true // Ana left with her hand up
	g.People[2].HandRaised = true // Ben is still ringing
	var ids []string
	for _, p := range callPeopleSorted(g) {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, []string{"1", "4", "3", "5", "2"}) {
		t.Errorf("order %v", ids)
	}
	if got, want := callPeopleLine(g), "✋ zoe, Eve · Ringing: Ben, +49301234567"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestCallHandsNews(t *testing.T) {
	call := func(id string, up ...int) model.Call {
		g := &model.CallGroup{People: groupTestPeople()}
		for _, i := range up {
			g.People[i].HandRaised = true
		}
		return model.Call{ID: id, State: model.CallStateActive, Group: g}
	}
	var s callHands
	for _, tc := range []struct {
		name string
		c    model.Call
		want []string
	}{
		{"a call between two", model.Call{ID: "a"}, nil},
		{"nobody", call("a"), nil},
		{"zoe", call("a", 0), []string{"1"}},
		{"still up", call("a", 0), nil},
		{"Eve too", call("a", 0, 3), []string{"4"}},
		{"those not in the call do not count", call("a", 0, 1, 2, 3), nil},
		{"down", call("a"), nil},
		{"both again", call("a", 0, 3), []string{"4", "1"}},
		{"another call", call("b", 0), []string{"1"}},
	} {
		var got []string
		for _, p := range s.news(tc.c) {
			got = append(got, p.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCallNameAndOthers(t *testing.T) {
	for want, names := range map[string][]string{
		"Ana":              {"Ana"},
		"Ana and 1 other":  {"Ana", "Ben"},
		"Ana and 2 others": {"Ana", "Ben", "Eve"},
	} {
		if got := callNameAndOthers(names); got != want {
			t.Errorf("%v: %q, want %q", names, got, want)
		}
	}
}
