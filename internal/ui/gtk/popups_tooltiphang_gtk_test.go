// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"os/exec"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A tooltip still showing when a popover opened blocked the main loop
// for good: GTK presented the tooltip again under the popover's grab and
// waited for an answer the compositor never sends. A press hides the
// tooltip first, so only a popover opened without one met it: a test
// opening a menu or a drop-down with the compositor's pointer resting on
// a widget with a tooltip (TestSettingsDropdownPopupScales hung that way
// whenever the machine was slow enough for the tooltip to come up).

// shownTooltip is the tooltip showing under root (nil = none).
func shownTooltip(root gtk.Widgetter) *gtk.Widget {
	w := popWalk(root, func(w gtk.Widgetter) bool {
		bw := gtk.BaseWidget(w)
		return bw.CSSName() == "tooltip" && bw.Mapped()
	})
	if w == nil {
		return nil
	}
	return gtk.BaseWidget(w)
}

// A popover that takes the focus hides the tooltip that is showing, and
// one that comes up while the popover is still opening (the delayed
// tooltip of the widget the pointer rests on) is hidden again before the
// next event. Over a popover that has had its first frame tooltips show
// as GTK shows them. The tooltip here is a look-alike (a real one needs
// a resting pointer, see TestRealPointerTooltipThenPopover): what counts
// is the widget with the tooltip's CSS name.
func TestOpeningPopoverHidesTooltip(t *testing.T) {
	var tip *gtk.Box
	var menu *gtk.Popover
	var since time.Time
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		uiStep{"a tooltip is showing", func(u *ui) bool {
			tip, _ = gtk.NewBuilderFromString(tooltipNodes).GetObject("tip").Cast().(*gtk.Box)
			if tip == nil {
				return failNow("no tooltip nodes")
			}
			u.surface.AddOverlay(tip)
			return true
		}},
		uiStep{"tooltip mapped", func(u *ui) bool { return tip.Mapped() && shownTooltip(u.window) != nil }},
		uiStep{"a focus move outside popovers leaves it", func(u *ui) bool {
			u.sidebar.search.GrabFocus()
			if !tip.Visible() {
				return failNow("the tooltip was hidden by a focus move in the window")
			}
			return true
		}},
		uiStep{"a menu opens; the tooltip comes up again at once", func(u *ui) bool {
			u.sidebar.headerMenu.Popup()
			menu = u.sidebar.headerMenu.Popover()
			f := u.window.Focus()
			if f == nil || !gtk.BaseWidget(f).IsAncestor(menu) {
				return failNow("the menu did not take the focus when it opened")
			}
			if tip.Visible() {
				return failNow("the tooltip is still showing after the menu took the focus")
			}
			if popoverLaidOut(menu) {
				return failNow("the menu has its layout at once: the test proves nothing")
			}
			tip.SetVisible(true) // what GTK's tooltip timer does
			since = time.Now()
			return true
		}},
		// The next step runs from a timer: by then the tooltip is gone.
		uiStep{"it is hidden before anything else happens", func(u *ui) bool {
			if tip.Visible() || shownTooltip(u.window) != nil {
				return failNow("a tooltip shows %v after it came up under the opening menu", time.Since(since))
			}
			return true
		}},
		uiStep{"the menu has drawn", func(u *ui) bool {
			return menu.Mapped() && popoverLaidOut(menu) && time.Since(since) > 200*time.Millisecond
		}},
		uiStep{"a tooltip over the open menu stays", func(u *ui) bool {
			tip.SetVisible(true)
			since = time.Now()
			return true
		}},
		uiStep{"still showing", func(u *ui) bool {
			if time.Since(since) < 200*time.Millisecond {
				return false
			}
			if !tip.Visible() {
				return failNow("a tooltip over a menu that has drawn was hidden")
			}
			menu.Popdown()
			u.surface.RemoveOverlay(tip)
			return true
		}},
	)...)
}

// The real thing: the pointer comes to rest on the sidebar's menu button,
// GTK shows the button's tooltip, and the menu is opened without a press.
// Before the fix the test process hung here until it was killed.
func TestRealPointerTooltipThenPopover(t *testing.T) {
	realInput(t)
	t.Setenv("W4L_TEST_WINDOW", "1280x800")
	ctx := t.Context()
	var origin image.Point
	var menu *gtk.Popover
	var since time.Time
	move := func(p image.Point) {
		exec.CommandContext(ctx, "hyprctl", "dispatch", fmt.Sprintf("hl.dsp.cursor.move({ x = %d, y = %d })", p.X, p.Y)).Run()
	}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		uiStep{"where the window is", func(u *ui) bool {
			var ok bool
			origin, ok = hyprWindowAt(ctx, u.app.ApplicationID())
			return ok
		}},
		// The pointer enters the window on the button: no press, which
		// would keep the tooltip away.
		uiStep{"pointer onto the menu button", func(u *ui) bool {
			r, _ := popBoundsIn(u.sidebar.headerMenu, u.window)
			target := origin.Add(image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2))
			go func() {
				move(origin.Sub(image.Pt(60, 60)))
				time.Sleep(300 * time.Millisecond)
				move(target)
			}()
			since = time.Now()
			return true
		}},
		uiStep{"its tooltip shows", func(u *ui) bool {
			if shownTooltip(u.window) != nil {
				return true
			}
			if time.Since(since) > 6*time.Second {
				return failNow("no tooltip under the resting pointer")
			}
			return false
		}},
		uiStep{"the menu opens without a press", func(u *ui) bool {
			u.sidebar.headerMenu.Popup()
			menu = u.sidebar.headerMenu.Popover()
			since = time.Now()
			return true
		}},
		// Reaching this step at all is the test: the main loop still runs.
		uiStep{"the app is alive and the tooltip gone", func(u *ui) bool {
			if !menu.Mapped() || time.Since(since) < time.Second {
				return false
			}
			if shownTooltip(u.window) != nil {
				return failNow("the tooltip is still showing under the open menu")
			}
			menu.Popdown()
			return true
		}},
		uiStep{"pointer away", func(u *ui) bool { go move(image.Pt(1900, 1070)); return true }},
	)...)
}
