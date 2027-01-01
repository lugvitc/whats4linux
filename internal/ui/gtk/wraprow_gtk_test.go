// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func TestWrapRow(t *testing.T) {
	testUI(t)
	row := newWrapRow(6)
	size := func(o gtk.Orientation, forSize int) [2]int {
		min, nat, _, _ := row.Measure(o, forSize)
		return [2]int{min, nat}
	}
	if w, h := size(gtk.OrientationHorizontal, -1), size(gtk.OrientationVertical, 100); w != [2]int{} || h != [2]int{} {
		t.Errorf("empty: %v wide, %v high", w, h)
	}
	row.Allocate(100, 10, -1, nil)
	var cells []*gtk.Box
	for i := range 6 {
		c := gtk.NewBox(gtk.OrientationHorizontal, 0)
		c.SetSizeRequest(20-i, 30) // each gets the size of the largest
		c.SetVisible(i != 1)
		row.Append(c)
		cells = append(cells, c)
	}
	if got := size(gtk.OrientationHorizontal, -1); got != [2]int{20, 5*20 + 4*6} {
		t.Errorf("width %v", got)
	}
	for _, tc := range []struct {
		width, height int
		rtl           bool
		at            [][2]int // of the five that are shown
	}{
		{width: -1, height: 30},
		{width: 124, height: 30, at: [][2]int{{0, 0}, {26, 0}, {52, 0}, {78, 0}, {104, 0}}},
		{width: 134, height: 30, at: [][2]int{{5, 0}, {31, 0}, {57, 0}, {83, 0}, {109, 0}}},
		{width: 123, height: 66, at: [][2]int{{25, 0}, {51, 0}, {77, 0}, {38, 36}, {64, 36}}}, // four would fit: evenly
		{width: 72, height: 66, at: [][2]int{{0, 0}, {26, 0}, {52, 0}, {13, 36}, {39, 36}}},
		{width: 72, height: 66, rtl: true, at: [][2]int{{52, 0}, {26, 0}, {0, 0}, {39, 36}, {13, 36}}},
		{width: 46, height: 102, at: [][2]int{{0, 0}, {26, 0}, {0, 36}, {26, 36}, {13, 72}}},
		{width: 20, height: 174, at: [][2]int{{0, 0}, {0, 36}, {0, 72}, {0, 108}, {0, 144}}},
		{width: 1, height: 174},
	} {
		if got := size(gtk.OrientationVertical, tc.width); got != [2]int{tc.height, tc.height} {
			t.Errorf("height for %d: %v, want %d", tc.width, got, tc.height)
		}
		if tc.at == nil {
			continue
		}
		row.SetDirection(gtk.TextDirLTR)
		if tc.rtl {
			row.SetDirection(gtk.TextDirRTL)
		}
		row.Allocate(tc.width, tc.height, -1, nil)
		var at [][2]int
		for i, c := range cells {
			if i == 1 {
				continue
			}
			b, ok := c.ComputeBounds(row)
			if !ok || b.Width() != 20 || b.Height() != 30 {
				t.Fatalf("in %d px: cell %d is %v x %v", tc.width, i, b.Width(), b.Height())
			}
			at = append(at, [2]int{int(b.X()), int(b.Y())})
		}
		if !slices.Equal(at, tc.at) {
			t.Errorf("in %d px (rtl %v): %v, want %v", tc.width, tc.rtl, at, tc.at)
		}
	}
}
