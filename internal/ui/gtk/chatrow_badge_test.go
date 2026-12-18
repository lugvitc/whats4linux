package gtkui

import "testing"

func TestUnreadPops(t *testing.T) {
	for _, c := range []struct {
		name      string
		old, cur  unreadState
		badge, dt bool
	}{
		{"first bind", unreadState{}, unreadState{"a", 3, false}, false, false},
		{"first bind dot", unreadState{}, unreadState{"a", 0, true}, false, false},
		{"0 to N", unreadState{"a", 0, false}, unreadState{"a", 2, false}, true, false},
		{"N to M", unreadState{"a", 2, false}, unreadState{"a", 5, false}, true, false},
		{"N to fewer", unreadState{"a", 5, false}, unreadState{"a", 1, false}, true, false},
		{"unchanged", unreadState{"a", 2, false}, unreadState{"a", 2, false}, false, false},
		{"read", unreadState{"a", 2, false}, unreadState{"a", 0, false}, false, false},
		{"still read", unreadState{"a", 0, false}, unreadState{"a", 0, false}, false, false},
		{"marked unread", unreadState{"a", 0, false}, unreadState{"a", 0, true}, false, true},
		{"still marked", unreadState{"a", 0, true}, unreadState{"a", 0, true}, false, false},
		{"unmarked", unreadState{"a", 0, true}, unreadState{"a", 0, false}, false, false},
		{"dot to count", unreadState{"a", 0, true}, unreadState{"a", 1, false}, true, false},
		{"count to dot", unreadState{"a", 4, false}, unreadState{"a", 0, true}, false, true},
		{"recycled to unread", unreadState{"a", 0, false}, unreadState{"b", 7, false}, false, false},
		{"recycled same count", unreadState{"a", 7, false}, unreadState{"b", 7, false}, false, false},
		{"recycled to dot", unreadState{"a", 0, false}, unreadState{"b", 0, true}, false, false},
		{"negative count", unreadState{"a", 0, false}, unreadState{"a", -1, false}, false, false},
	} {
		badge, dot := unreadPops(c.old, c.cur)
		if badge != c.badge || dot != c.dt {
			t.Errorf("%s: unreadPops = %v %v, want %v %v", c.name, badge, dot, c.badge, c.dt)
		}
	}
}
