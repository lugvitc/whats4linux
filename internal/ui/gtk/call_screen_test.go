package gtkui

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallTheirScreens(t *testing.T) {
	share := func(names ...string) *model.CallGroup {
		g := &model.CallGroup{People: []model.CallPerson{{ID: "0", Name: "Silent"}}}
		for _, n := range names {
			g.People = append(g.People, model.CallPerson{ID: n, Name: n, Sharing: true})
		}
		return g
	}
	for _, c := range []struct {
		call model.Call
		want string
	}{
		{model.Call{}, ""},
		{model.Call{Sharing: true}, ""},
		{model.Call{PeerSharing: true}, "Alice shares their screen"},
		{model.Call{Group: share()}, ""},
		{model.Call{PeerSharing: true, Group: share()}, ""}, // a group says who it is
		{model.Call{Group: share("Bob")}, "Bob shares their screen"},
		{model.Call{Group: share("Bob", "Carol")}, "Bob and 1 other share their screens"},
		{model.Call{Group: share(strings.Split(strings.Repeat("x,", 30)+"x", ",")...)}, "x and 30 others share their screens"},
	} {
		if got := callTheirScreens(c.call, "Alice"); got != c.want {
			t.Errorf("%+v: %q, want %q", c.call, got, c.want)
		}
	}
}
