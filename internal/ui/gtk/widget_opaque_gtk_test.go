//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// TestWidgetOpaquePercent: the share of opaque pixels a widget paints in
// an area of its own: all of a painted child, none of a clear one, half
// of both, and no answer for a widget that paints nothing or is not on
// screen.
func TestWidgetOpaquePercent(t *testing.T) {
	testUI(t)
	painted, clear := gtk.NewBox(gtk.OrientationVertical, 0), gtk.NewBox(gtk.OrientationVertical, 0)
	painted.AddCSSClass("media-placeholder") // an opaque background in the app stylesheet
	painted.SetSizeRequest(40, 40)
	clear.SetSizeRequest(40, 40)
	both := gtk.NewBox(gtk.OrientationHorizontal, 0)
	both.Append(painted)
	both.Append(clear)
	both.SetHAlign(gtk.AlignStart)
	both.SetVAlign(gtk.AlignStart)
	win := showInWindow(t, both)
	appCSS(t, both)
	pumpFrames(t, win, 6)
	for _, tc := range []struct {
		name        string
		w           gtk.Widgetter
		x, y, w2, h float64
		want        int
	}{
		// (The painted child has rounded corners: the areas stay clear of them.)
		{"the painted half", both, 5, 5, 30, 30, 100},
		{"the clear half", both, 40, 0, 40, 40, 0},
		{"both halves", both, 5, 10, 70, 20, 50},
		{"a quarter over the seam", both, 30, 10, 40, 20, 25},
		{"the painted child itself", painted, 5, 5, 20, 20, 100},
		{"beyond the widget", both, 80, 0, 40, 40, 0},
		{"a child that paints nothing", clear, 0, 0, 40, 40, -1},
		{"an empty area", both, 0, 0, 0, 40, -1},
	} {
		if got := widgetOpaquePercent(tc.w, tc.x, tc.y, tc.w2, tc.h); got != tc.want {
			t.Errorf("%s: %d %%, want %d", tc.name, got, tc.want)
		}
	}
	// Rounded corners take a few pixels away.
	if got := widgetOpaquePercent(both, 0, 0, 40, 40); got < 90 || got > 98 {
		t.Errorf("the painted child with its rounded corners: %d %%, want a little under 100", got)
	}
	hidden := gtk.NewBox(gtk.OrientationVertical, 0)
	hidden.AddCSSClass("media-placeholder")
	if got := widgetOpaquePercent(hidden, 0, 0, 10, 10); got != -1 {
		t.Errorf("a widget that is not on screen: %d %%, want -1", got)
	}
}
