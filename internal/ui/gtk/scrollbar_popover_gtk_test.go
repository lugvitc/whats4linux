// GTK display tests of the scroll bar in popovers (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"image/color"
	"math"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The contact list of the New chat popover has the scroll bar of every
// other list (its thumb was 0 px wide: invisible).
func TestPopoverListScrollbar(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "1000x640")
	testUI(t)
	useScrollProbe(t)
	tmp := t.TempDir()
	var (
		list           *gtk.ScrolledWindow
		drive          *swDrive
		f1, f2         frameWait
		_, rest, _, _  = thumbColors(true)
		thumb, _, _, _ = thumbColors(true)
	)
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded, stepOpen("120363025550050001@g.us"),
		uiStep{"open new chat", func(u *ui) bool {
			u.sidebar.newChat.Popover().SetAutohide(false) // no input serial for a grab
			u.sidebar.newChat.Popup()
			return true
		}},
		uiStep{"contacts listed", func(u *ui) bool {
			list = findScrolled(u.sidebar.newChat.Popover(), func(sw *gtk.ScrolledWindow) bool {
				return sw.VAdjustment().Upper() > sw.VAdjustment().PageSize()
			})
			if list == nil {
				return false
			}
			var err error
			if drive, err = driveScrolled(list); err != nil {
				failf("%v", err)
			}
			return true
		}},
		uiStep{"frames", f1.done},
		uiStep{"scroll", func(u *ui) bool { drive.scroll(0, 1); return true }},
		uiStep{"scroll bar shown", func(u *ui) bool {
			u.window.QueueDraw()
			return list.VScrollbar().(*gtk.Scrollbar).Opacity() > 0.999
		}},
		uiStep{"frames", f2.done},
		uiStep{"the thumb is there", func(u *ui) bool {
			defer u.sidebar.newChat.Popdown()
			bar := list.VScrollbar().(*gtk.Scrollbar)
			slider := sliderOf(bar)
			if slider == nil {
				failf("the popover list's scroll bar has no slider")
				return true
			}
			if bar.HasCSSClass("hovering") {
				failf("the pointer is within reach of the popover list's scroll bar (GTK widens it there): move it off the test window")
				return true
			}
			if w := slider.Width(); w != thumbThin {
				failf("the popover list's thumb is %d px wide, want %d", w, thumbThin)
			}
			// The same bar as the message list's.
			other := u.chatView.scroll.VScrollbar()
			for _, o := range []gtk.Orientation{gtk.OrientationHorizontal, gtk.OrientationVertical} {
				if a, b := minOf(bar, o, -1), minOf(other, o, -1); a != b {
					failf("the popover list's scroll bar is at least %d px (orientation %v), the message list's %d", a, o, b)
				}
			}
			img, err := paintedImage(bar, filepath.Join(tmp, "bar.png"))
			if err != nil {
				failf("%v", err)
				return true
			}
			r, _ := contentRect(slider, bar)
			mid := img.NRGBAAt(r.Min.X+r.Dx()/2, r.Min.Y+r.Dy()/2)
			want := color.NRGBA{thumb.R, thumb.G, thumb.B, uint8(math.Round(rest * 255))}
			if !near8(mid.R, want.R, 3) || !near8(mid.G, want.G, 3) || !near8(mid.B, want.B, 3) || !near8(mid.A, want.A, 4) {
				failf("the popover list's thumb is %v, want %v", mid, want)
			}
			return true
		}},
	)...)
}
