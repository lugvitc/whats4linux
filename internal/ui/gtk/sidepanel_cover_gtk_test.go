// GTK display tests of the side panel while it covers the chat (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// linesBetween counts the pixels strictly inside the n pixels of img from
// (x, y) to the right whose colour is neither the first nor the last
// pixel's (each channel within 2): the lines drawn between two surfaces.
func linesBetween(img image.Image, x, y, n int) int {
	rgb := func(i int) [3]int {
		r, g, b, _ := img.At(x+i, y).RGBA()
		return [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
	}
	near := func(a, b [3]int) bool {
		for c := range a {
			if d := a[c] - b[c]; d < -2 || d > 2 {
				return false
			}
		}
		return true
	}
	first, last := rgb(0), rgb(n-1)
	count := 0
	for i := 1; i < n-1; i++ {
		if p := rgb(i); !near(p, first) && !near(p, last) {
			count++
		}
	}
	return count
}

// covered reports whether the split pane is marked as covered by the side
// panel.
func covered(u *ui) bool {
	return gtk.BaseWidget(gtk.BaseWidget(u.panel.area).Parent()).HasCSSClass(panedCoveredClass)
}

// TestSidePanelCoverKeepsOneDivider: a side panel that covers the chat
// starts at the split pane's 1 px divider; its own 1 px border beside it
// made a 2 px line (at 150% UI scale in a 1280 px window, and at any scale
// in a window too narrow for chat and panel). One line is left between the
// sidebar and the panel, the mark follows the layout both ways, and the
// panel's minimum width (which decides whether it covers) does not change
// with it.
func TestSidePanelCoverKeepsOneDivider(t *testing.T) {
	dir := shotsDirOrTemp(t)
	for _, sc := range []chatScene{
		{"m5", fake.M5GroupID, 900, 700, 100, true},
		{"m5", fake.M5GroupID, 900, 700, 100, false},
		{"m5", fake.M5GroupID, 1280, 800, 150, true},
		{"m5", fake.M5GroupID, 800, 700, 80, false},
	} {
		t.Run(sc.String(), func(t *testing.T) {
			name := "cover-" + sc.String()
			var px, py int // a point on the panel's left edge, below its header
			// What the mark gets wrong: reported after the run, so that the
			// painted line is checked whether or not the mark is right.
			var marks []string
			wrong := func(format string, args ...any) { marks = append(marks, fmt.Sprintf(format, args...)) }
			runChatScene(t, sc, steps(
				stepOpenInfo,
				patient(stepInfoLoaded, 3),
				uiStep{"panel covers the chat", func(u *ui) bool {
					return u.panel.revealer.ChildRevealed() && u.panel.overlaid() && !u.content.Mapped()
				}},
				stepSettled(10),
				uiStep{"marked", func(u *ui) bool {
					if !covered(u) {
						wrong("covered pane not marked")
					}
					header := gtk.BaseWidget(u.panel.root.FirstChild())
					hb, ok1 := header.ComputeBounds(u.surface)
					pb, ok2 := u.panel.root.ComputeBounds(u.surface)
					if !ok1 || !ok2 {
						failf("no panel bounds")
						return true
					}
					px, py = int(pb.X()), int(hb.Y()+hb.Height())+40
					return true
				}},
				stepShot(dir, name),
				uiStep{"mark follows the layout", func(u *ui) bool {
					area := u.panel.area
					cmin, pmin := hMin(u.content), hMin(u.panel.root)
					for _, tc := range []struct {
						width int
						cover bool
					}{{cmin + pmin + 100, false}, {cmin + pmin - 1, true}, {cmin + pmin, false}, {cmin, true}} {
						area.Allocate(tc.width, 600, -1, nil)
						if got := covered(u); got != tc.cover || u.panel.overlaid() != tc.cover {
							wrong("area %d px wide: marked %v, covering %v, want %v", tc.width, got, u.panel.overlaid(), tc.cover)
						}
						if got := hMin(u.panel.root); got != pmin {
							wrong("area %d px wide: panel minimum %d, was %d", tc.width, got, pmin)
						}
					}
					// Closed while covering: the chat shows again, unmarked.
					u.panel.closeNow()
					area.Allocate(cmin, 600, -1, nil)
					if covered(u) || !u.content.Mapped() {
						wrong("closed panel still marked (chat mapped %v)", u.content.Mapped())
					}
					area.QueueResize()
					return true
				}},
			)...)
			for _, m := range marks {
				t.Error(m)
			}
			img, err := readPNG(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			// Across the pane divider: the sidebar, one line, the panel.
			if n := linesBetween(img, px-6, py, 12); n != 1 {
				t.Errorf("%d px of lines between the sidebar and the covering panel, want 1", n)
			}
		})
	}
}
