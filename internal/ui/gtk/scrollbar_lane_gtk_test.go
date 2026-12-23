// GTK display tests of where the scroll bar takes the pointer (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The scroll bar takes the pointer only where the thumb is or travels: on
// the thumb and 3 px around it (to grab it), and in the lane of the
// thumb's own width above and below it (a click there pages, as on any
// scroll bar). Beside that lane a click goes to the content: with no
// trough painted, a list that jumped on a click next to the bar had no
// visible reason to. At rest and within the pointer's reach.
func TestScrollbarTakesOnlyItsLane(t *testing.T) {
	testUI(t)
	s := newBarStage(t, true)
	bar := s.overlayBar()
	slider := s.slider(bar)
	check := func(state string) {
		t.Helper()
		thumb := s.thumbRect(bar, s.win)
		sw, ok := s.sw.ComputeBounds(s.win)
		if !ok {
			t.Fatal("the scrolled window has no bounds")
		}
		right := int(sw.X() + sw.Width())
		on, off := thumb.Min.Y+thumb.Dy()/2, thumb.Max.Y+40 // a row through the thumb, one below it
		if off >= int(sw.Y()+sw.Height()) {
			t.Fatalf("%s: the thumb %v leaves no room below it", state, thumb)
		}
		for x := thumb.Min.X - thumbBorder; x < thumb.Max.X+thumbBorder; x++ {
			if name, _ := pickedAt(s.win, x, on, bar); name != "slider" {
				t.Errorf("%s: at %d,%d (thumb %v) the pointer is on %q, want the slider", state, x, on, thumb, name)
			}
		}
		if name, in := pickedAt(s.win, thumb.Min.X-thumbBorder-1, on, bar); in {
			t.Errorf("%s: %d px beside the thumb the pointer is on the scroll bar's %s", state, thumbBorder+1, name)
		}
		for x := thumb.Min.X - thumbBorder - 2; x < right; x++ {
			name, in := pickedAt(s.win, x, off, bar)
			switch lane := x >= thumb.Min.X && x < thumb.Max.X; {
			case lane && name != "trough":
				t.Errorf("%s: in the thumb's lane, at %d,%d, the pointer is on %q, want the trough", state, x, off, name)
			case !lane && in:
				t.Errorf("%s: beside the thumb's lane (%d..%d), at %d,%d, the pointer is on the scroll bar's %s, want the content", state, thumb.Min.X, thumb.Max.X-1, x, off, name)
			}
		}
	}
	check("rest")
	bar.AddCSSClass("hovering") // as GTK does with the pointer within 5 px
	pumpUntil(t, "wide thumb", func() bool { return slider.Width() == thumbWide })
	pumpFrames(t, s.win, 2)
	check("within reach")
	if w := minOf(bar, gtk.OrientationHorizontal, -1); w != thumbWide+2*thumbBorder {
		t.Errorf("the bar and its distance from the edge take %d px, want %d", w, thumbWide+2*thumbBorder)
	}
}
