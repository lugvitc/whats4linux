// GTK display tests of the UI-scale layer's pixel grid (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// offGrid lists the mapped widgets under root whose box (what their
// background and border paint) does not lie on whole pixels of root, as
// "name x,y w×h" with a count per kind of widget.
func offGrid(root gtk.Widgetter) []string {
	whole := func(f float32) bool { return math.Abs(float64(f)-math.Round(float64(f))) < 0.01 }
	found := map[string]int{}
	first := map[string]string{}
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Mapped() {
			return
		}
		if b, ok := w.ComputeBounds(root); ok && !(whole(b.X()) && whole(b.Y()) && whole(b.Width()) && whole(b.Height())) {
			name := widgetName(w)
			if found[name] == 0 {
				first[name] = fmt.Sprintf("%g,%g %g×%g", b.X(), b.Y(), b.Width(), b.Height())
			}
			found[name]++
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(root))
	var out []string
	for name, n := range found {
		out = append(out, fmt.Sprintf("%s %s (%d)", name, first[name], n))
	}
	sort.Strings(out)
	return out
}

// TestUIScaleBoxesOnWholePixels: at every font size of the setting each
// widget's box lies on whole pixels, in an open chat, with the info panel
// beside it and on the settings page. The layer used to scale paddings to
// half pixels (12 px → 9.5 px at 80%): GTK lays a widget out with the whole
// pixels but paints its background and border with the fraction, so the
// 1 px divider under the side panel's header came out as two half-strength
// rows.
func TestUIScaleBoxesOnWholePixels(t *testing.T) {
	for _, percent := range model.FontScales {
		sc := chatScene{"m5", fake.M5GroupID, 1800, 900, percent, true}
		t.Run(sc.String(), func(t *testing.T) {
			var problems []string
			check := func(state string) uiStep {
				return uiStep{"on the grid: " + state, func(u *ui) bool {
					for _, p := range offGrid(u.window) {
						problems = append(problems, state+": "+p)
					}
					return true
				}}
			}
			runChatScene(t, sc, steps(
				// The compositor's pointer may rest on a bubble: its menu
				// arrow then slides in over 120 ms and is between pixels
				// meanwhile. Take the hover off and let the slide end.
				sbStepNoPointer,
				stepSettled(15),
				check("chat"),
				stepOpenInfo,
				patient(stepInfoLoaded, 3),
				uiStep{"panel open", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }},
				stepSettled(5),
				check("chat + info panel"),
				uiStep{"open settings", func(u *ui) bool { openSettings(u.c.host()); return true }},
				stepSettled(20),
				check("settings"),
			)...)
			if len(problems) > 0 {
				slices.Sort(problems)
				t.Errorf("%d kinds of widget off the pixel grid at %d%%:\n  %s", len(problems), percent,
					strings.Join(problems, "\n  "))
			}
		})
	}
}

// linesOf counts the pixels of colour want (8-bit RGB, each channel within
// 2) among the n pixels of img from (x, y) on, stepping by (dx, dy).
func linesOf(img image.Image, x, y, dx, dy, n int, want [3]uint8) int {
	count := 0
	for i := 0; i < n; i++ {
		r, g, b, _ := img.At(x+i*dx, y+i*dy).RGBA()
		got := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
		near := true
		for c := range got {
			if d := int(got[c]) - int(want[c]); d < -2 || d > 2 {
				near = false
			}
		}
		if near {
			count++
		}
	}
	return count
}

// TestUIScaleHairlinesStayCrisp: at every font size the side panel's 1 px
// left border and the 1 px divider under its header are painted as one
// full-strength row of the divider colour. With half-pixel paddings in the
// layer the divider was two rows of half its strength at 80% (no row of the
// colour at all) and the border two columns wide at other sizes.
func TestUIScaleHairlinesStayCrisp(t *testing.T) {
	divider := [3]uint8{0x33, 0x35, 0x35} // @divider_dark
	dir := shotsDirOrTemp(t)
	for _, percent := range model.FontScales {
		sc := chatScene{"m5", fake.M5GroupID, 1800, 700, percent, true}
		t.Run(sc.String(), func(t *testing.T) {
			name := "hairlines-" + sc.String()
			var hx, hy, hw, hh int // the panel header in the window
			runChatScene(t, sc, steps(
				stepOpenInfo,
				patient(stepInfoLoaded, 3),
				uiStep{"panel open", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }},
				stepSettled(10),
				uiStep{"header", func(u *ui) bool {
					header := gtk.BaseWidget(u.panel.root.FirstChild())
					b, ok := header.ComputeBounds(u.surface)
					if !ok || !header.HasCSSClass("side-panel-header") {
						failf("no side panel header")
						return true
					}
					for _, f := range []float32{b.X(), b.Y(), b.Width(), b.Height()} {
						if float64(f) != math.Round(float64(f)) {
							failf("panel header at %g,%g %g×%g", b.X(), b.Y(), b.Width(), b.Height())
						}
					}
					hx, hy, hw, hh = int(b.X()), int(b.Y()), int(b.Width()), int(b.Height())
					return true
				}},
				stepShot(dir, name),
			)...)
			img, err := readPNG(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			// Down through the header's bottom edge, in its right half
			// (clear of the close button and the title).
			if n := linesOf(img, hx+hw*3/4, hy+hh-4, 0, 1, 8, divider); n != 1 {
				t.Errorf("%d rows of the divider colour under the panel header, want 1", n)
			}
			// Across the panel's left edge, below the header and at the
			// header's middle (the border is the panel's, left of the header).
			for _, y := range []int{hy + hh/2, hy + hh + 40} {
				if n := linesOf(img, hx-5, y, 1, 0, 8, divider); n != 1 {
					t.Errorf("%d columns of the divider colour at the panel's left edge (y=%d), want 1", n, y)
				}
			}
		})
	}
}
