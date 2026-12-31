// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func TestGiveWay(t *testing.T) {
	testUI(t)
	child := gtk.NewBox(gtk.OrientationVertical, 0)
	child.SetSizeRequest(40, 90)
	b := newGiveWay(child)
	size := func(o gtk.Orientation, forSize int) [2]int {
		min, nat, _, _ := b.Measure(o, forSize)
		return [2]int{min, nat}
	}
	for _, on := range []bool{false, true, true, false} {
		setGivesWay(b, on)
		want := [2]int{90, 90}
		if on {
			want[0] = 0
		}
		if got := size(gtk.OrientationVertical, -1); got != want {
			t.Errorf("gives way %v: height %v, want %v", on, got, want)
		}
		if got := size(gtk.OrientationHorizontal, 10); got != [2]int{40, 40} {
			t.Errorf("gives way %v: width %v", on, got)
		}
	}
	setGivesWay(b, true)
	b.Allocate(40, 30, -1, nil)
	if child.Height() != 90 || b.Height() != 30 {
		t.Errorf("the child is %d high in %d", child.Height(), b.Height())
	}
	child.SetVisible(false)
	if got := size(gtk.OrientationVertical, -1); got != [2]int{} {
		t.Errorf("nothing to show, but %v high", got)
	}
	b.Allocate(40, 30, -1, nil)
	b.Remove(child)
	if got := size(gtk.OrientationVertical, -1); got != [2]int{} {
		t.Errorf("empty, but %v high", got)
	}
	b.Allocate(40, 30, -1, nil)
}

func TestWholeOrNothing(t *testing.T) {
	testUI(t)
	child := gtk.NewBox(gtk.OrientationVertical, 0)
	child.SetSizeRequest(40, 30)
	b := newWholeOrNothing(child)
	if min, nat, _, _ := b.Measure(gtk.OrientationVertical, -1); min != 0 || nat != 30 {
		t.Errorf("height %d, %d", min, nat)
	}
	for _, c := range []struct {
		height int
		shown  bool
	}{{30, true}, {29, false}, {0, false}, {31, true}} {
		b.Allocate(40, c.height, -1, nil)
		if child.ChildVisible() != c.shown {
			t.Errorf("in %d px: shown %v", c.height, !c.shown)
		}
	}
}
