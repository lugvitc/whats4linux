package gtkui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The grid has as many columns as make the pictures largest.
func TestCallGridColumns(t *testing.T) {
	if callGridMax != model.MaxCallPictures {
		t.Fatalf("room for %d pictures, the backend makes %d", callGridMax, model.MaxCallPictures)
	}
	all := func(n, w, h int) [][2]int { return slices.Repeat([][2]int{{w, h}}, n) }
	for _, tc := range []struct {
		name  string
		sizes [][2]int
		w, h  int
		want  int
	}{
		{"nobody", nil, 960, 500, 1},
		{"one", all(1, 640, 480), 960, 500, 1},
		{"two side by side", all(2, 640, 480), 960, 500, 2},
		{"two in a tall window", all(2, 640, 480), 420, 700, 1},
		{"two phones in a tall window", all(2, 360, 640), 420, 700, 2},
		{"two shared screens", all(2, 1920, 1080), 960, 900, 1},
		{"four", all(4, 640, 480), 960, 500, 2},
		{"four in a strip", all(4, 640, 480), 1600, 260, 4},
		{"four in a column", all(4, 640, 480), 260, 1400, 1},
		{"five", all(5, 640, 480), 960, 500, 3},
		{"nine", all(9, 640, 480), 960, 640, 3},
		{"more than there is room for", all(30, 640, 480), 960, 640, 3},
		{"no room", all(4, 640, 480), 10, 10, 1},
		{"nor any window", all(4, 640, 480), 0, 0, 1},
		{"tiny pictures", all(2, 1, 1), 960, 500, 2},
		{"very wide", all(3, 16000, 1), 960, 500, 1},
	} {
		if got := callGridColumns(tc.sizes, tc.w, tc.h, 20); got != tc.want {
			t.Errorf("%s: %d columns, want %d", tc.name, got, tc.want)
		}
	}
}

func TestCallWindowPeople(t *testing.T) {
	// "a" has a picture, "a-" no camera, "a!" one that breaks, "a~" waits, "a?" rings, "a/" left.
	group := func(people ...string) model.Call {
		g := &model.CallGroup{}
		for _, s := range people {
			p := model.CallPerson{ID: s[:1], Name: s[:1], State: model.CallPersonJoined, Video: true}
			switch s[1:] {
			case "-":
				p.Video = false
			case "!":
				p.VideoError = true
			case "~":
				p.VideoWaits = true
			case "?":
				p.State = model.CallPersonRinging
			case "/":
				p.State = model.CallPersonLeft
			}
			g.People = append(g.People, p)
		}
		return model.Call{Group: g}
	}
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(s, "")
	}
	for _, tc := range []struct {
		name, prev string
		call       model.Call
		want       string // IDs, then how many more
	}{
		{"nobody yet", "", group("a?", "b/"), " 0"},
		{"pictures first", "", group("a-", "b", "c!", "d~", "e"), "beacd 0"},
		{"nobody moves", "cab", group("a-", "b", "c", "d"), "cabd 0"},
		{"one left", "cab", group("b", "c"), "cb 0"},
		{"nine at most", "", group("a", "b", "c", "d", "e", "f", "g", "h", "i", "j~", "k~", "l-"), "abcdefghi 2"},
		{"the first nine stay", "lkjihgfed", group("a~", "b~", "c~", "d", "e", "f", "g", "h", "i", "j", "k", "l"), "lkjihgfed 3"},
		{"a camera goes before none", "abcdefghi", group("a-", "b-", "c-", "d", "e", "f", "g", "h", "i", "j"), "abdefghij 0"},
	} {
		people, more := callWindowPeople(split(tc.prev), tc.call, "Group")
		ids := ""
		for _, p := range people {
			ids += p.ID
		}
		if got := fmt.Sprint(ids, " ", more); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	// We always have a place while our camera is on, at the end when we are new.
	for _, tc := range []struct {
		name string
		prev []string
		call model.Call
		want string
	}{
		{"only us", nil, group("a?"), "* 0"},
		{"all new", nil, group("a-", "b"), "ba* 0"},
		{"the others were there", []string{"b", "a"}, group("a-", "b"), "ba* 0"},
		{"we were there", []string{"b", callSelfID}, group("a", "b", "c"), "b*ac 0"},
		{"nine with us", nil, group("a", "b", "c", "d", "e", "f", "g", "h", "i", "j-"), "abcdefgh* 1"},
		{"the ninth gives way", strings.Split("abcdefghi", ""), group("a", "b", "c", "d", "e", "f", "g", "h", "i"), "abcdefgh* 1"},
	} {
		people, more := callWindowPeople(tc.prev, tc.call, "Group", model.CallPerson{ID: callSelfID, State: model.CallPersonJoined, Video: true})
		ids := ""
		for _, p := range people {
			ids += strings.Replace(p.ID, callSelfID, "*", 1)
		}
		if got := fmt.Sprint(ids, " ", more); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	two := func(c model.Call) model.CallPerson {
		people, more := callWindowPeople([]string{"x"}, c, "Ana")
		if len(people) != 1 || more != 0 {
			t.Fatalf("%+v, %d", people, more)
		}
		return people[0]
	}
	if p := two(model.Call{PeerJID: "p", ChatJID: "c", VideoActive: true}); p.ID != "p" || p.JID != "p" || p.Name != "Ana" || !callPersonLive(p) {
		t.Errorf("%+v", p)
	}
	if p := two(model.Call{ChatJID: "c", VideoActive: true, VideoError: true}); p.ID != "c" || callPersonLive(p) {
		t.Errorf("%+v", p)
	}
}
