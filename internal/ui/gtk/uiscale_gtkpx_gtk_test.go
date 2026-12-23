// GTK display tests of how GTK's layout rounds a fractional CSS length (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// gtkLayoutPx measures the whole pixels GTK's layout makes of each length
// in values for prop: a widget is styled with the length and what it adds
// to a known size is read back.
func gtkLayoutPx(t *testing.T, prop string, values []float64) []int {
	t.Helper()
	var css strings.Builder
	class := func(i int) string { return fmt.Sprintf("w4l-px-%d", i) }
	for i, v := range values {
		fmt.Fprintf(&css, ".%s { %s: %gpx; }\n", class(i), prop, v)
	}
	provider := gtk.NewCSSProvider()
	if errs, warns := loadCSSChecked(provider, css.String()); len(errs)+len(warns) > 0 {
		t.Fatalf("%s: %v %v", prop, errs, warns)
	}
	const side = 40 // of the fixed child
	fixed := func() *gtk.Box {
		b := gtk.NewBox(gtk.OrientationHorizontal, 0)
		b.SetSizeRequest(side, side)
		return b
	}
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	var probes []func() int
	for i := range values {
		styled := gtk.NewBox(gtk.OrientationHorizontal, 0)
		styled.AddCSSClass(class(i))
		styled.SetHAlign(gtk.AlignStart)
		outer := gtk.NewBox(gtk.OrientationHorizontal, 0) // measures styled with its margin
		outer.SetHAlign(gtk.AlignStart)
		outer.Append(styled)
		col.Append(outer)
		width := func(w gtk.Widgetter) int { return minOf(w, gtk.OrientationHorizontal, -1) }
		switch prop {
		case "min-width":
			probes = append(probes, func() int { return width(styled) })
		case "min-height":
			probes = append(probes, func() int { return minOf(styled, gtk.OrientationVertical, -1) })
		case "padding-left":
			styled.Append(fixed())
			probes = append(probes, func() int { return width(styled) - side })
		case "margin-left":
			styled.Append(fixed())
			probes = append(probes, func() int { return width(outer) - side })
		case "border-spacing":
			styled.Append(fixed())
			styled.Append(fixed())
			probes = append(probes, func() int { return width(styled) - 2*side })
		case "-gtk-icon-size":
			img := gtk.NewImageFromIconName("open-menu-symbolic")
			img.AddCSSClass(class(i))
			outer.Append(img)
			probes = append(probes, func() int { return width(img) })
		default:
			t.Fatalf("no probe for %s", prop)
		}
	}
	display := col.Display()
	gtk.StyleContextAddProviderForDisplay(display, provider, gtk.STYLE_PROVIDER_PRIORITY_USER)
	defer gtk.StyleContextRemoveProviderForDisplay(display, provider)
	win := showInWindow(t, col)
	defer win.Destroy()
	pumpFrames(t, win, 3)
	out := make([]int, len(values))
	for i, p := range probes {
		out[i] = p()
	}
	return out
}

// TestWholePxMatchesGTK: for every kind of box metric the whole pixels the
// layer states for a half-pixel length are the ones GTK's layout makes of
// that length itself: a padding or margin loses its fraction (and is 1 px
// under 1 px), a minimum size is rounded up, a spacing or icon size is cut.
// A layer that rounded a minimum size down made every widget sized by one
// a pixel smaller than under the half-pixel layer (chat rows 39 → 38 px at
// 80%).
func TestWholePxMatchesGTK(t *testing.T) {
	testUI(t)
	var halves, negative []float64
	for k := 1; k <= 81; k++ {
		halves = append(halves, float64(k)/2) // 0.5 … 40.5
		negative = append(negative, -float64(k)/2)
	}
	check := func(prop string, values []float64) {
		t.Helper()
		got := gtkLayoutPx(t, prop, values)
		bad := 0
		for i, v := range values {
			if want := int(wholePx(v, uiScaleRounding(prop))); got[i] != want && bad < 5 {
				t.Errorf("%s: %gpx: GTK lays out %d px, the layer states %d", prop, v, got[i], want)
				bad++
			}
		}
	}
	for _, prop := range []string{"min-width", "min-height", "padding-left", "margin-left", "border-spacing", "-gtk-icon-size"} {
		check(prop, halves)
	}
	check("margin-left", negative)
}
