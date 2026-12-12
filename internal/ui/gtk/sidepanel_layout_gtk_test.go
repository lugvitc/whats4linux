// GTK display tests of the side panel layout (see sidebar_gtk_test.go for
// why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// hMin is w's minimum width.
func hMin(w gtk.Widgetter) int {
	m, _, _, _ := gtk.BaseWidget(w).Measure(gtk.OrientationHorizontal, -1)
	return m
}

// boundsIn is w's x and width in target's coordinates.
func boundsIn(w, target gtk.Widgetter) (x, width int, ok bool) {
	b, ok := gtk.BaseWidget(w).ComputeBounds(target)
	if !ok {
		return 0, 0, false
	}
	return int(b.X()), int(b.Width()), true
}

// TestSidePanelFitsNarrowWindows: the group info panel never makes the
// content area wider than the window gives it (real account: a ~975 px
// window clipped the panel off the right edge). The area is allocated at
// several widths directly, so the test does not depend on the window size
// the tiling WM grants.
func TestSidePanelFitsNarrowWindows(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{Width: 975, Height: 700}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"panel laid out", func(u *ui) bool { return u.panel.root.Mapped() && u.panel.root.Width() > 0 }},
		uiStep{"never needs both widths", func(u *ui) bool {
			area := u.panel.area
			cmin, pmin := hMin(u.content), hMin(u.panel.root)
			if pmin != sidePanelWidth {
				failf("panel minimum %d", pmin)
			}
			if got := hMin(area); got != max(cmin, pmin) {
				failf("area minimum %d, want max(%d, %d)", got, cmin, pmin)
			}
			// The window's own allocation: the panel ends inside it.
			if x, w, ok := boundsIn(u.panel.root, u.window); !ok || x+w > u.window.Width() || w != sidePanelWidth {
				failf("panel at %d+%d in a %d px window", x, w, u.window.Width())
			}
			return true
		}},
		uiStep{"widths", func(u *ui) bool {
			area := u.panel.area
			cmin, pmin := hMin(u.content), hMin(u.panel.root)
			for _, width := range []int{cmin, 595, cmin + pmin - 1, cmin + pmin, 1000, 1400} {
				area.Allocate(width, 600, -1, nil)
				want := sidePanelSplit(width, cmin, pmin, true)
				px, pw, ok1 := boundsIn(u.panel.root, area)
				cx, cw, ok2 := boundsIn(u.content, area)
				if !ok1 || !ok2 || px != want.PanelX || pw != want.PanelW || cx != 0 || cw != want.ContentW {
					failf("width %d: panel %d+%d content %d+%d, want %+v", width, px, pw, cx, cw, want)
				}
				if px+pw > width || cw > width {
					failf("width %d clipped", width)
				}
				if u.panel.overlaid() != want.Overlay || want.Overlay != (width < cmin+pmin) {
					failf("width %d: overlaid %v", width, u.panel.overlaid())
				}
			}
			// "Go to message" keeps a panel beside the chat and closes one
			// over it.
			h := u.c.Host()
			area.Allocate(cmin+pmin+200, 600, -1, nil)
			jumpToMediaMessage(h, fake.M5GroupID, "m5-media-03")
			if h.SidePanelID() != chatInfoPanelID {
				failf("panel beside the chat closed")
			}
			area.Allocate(595, 600, -1, nil)
			jumpToMediaMessage(h, fake.M5GroupID, "m5-media-03")
			if h.SidePanelID() != "" {
				failf("panel over the chat stayed open")
			}
			// Closed: the chat takes the whole area.
			u.c.Host().CloseSidePanel("")
			area.Allocate(700, 600, -1, nil)
			if _, cw, _ := boundsIn(u.content, area); cw != 700 || u.panel.overlaid() {
				failf("closed panel: content %d", cw)
			}
			area.QueueResize()
			return true
		}},
	)...)
}
