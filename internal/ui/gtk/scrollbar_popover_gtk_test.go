// GTK display tests of the scroll bar in popovers (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// thumbShortest is the least length (px, at every UI scale) of the thumb
// in a popover that is only a scrolled window as tall as its content.
const thumbShortest = 10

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

// A popover that is only a scrolled window as tall as its content (a menu,
// the chat lists, a status's viewers) is not held open at a scroll bar's
// usual least length: a one-item menu and a one-line list are as tall as
// their content. Its thumb still has a least length, so a very long list
// (1,200 rows) keeps a thumb to see and grab. At 80%, 100% and 150%.
func TestPopoverThumbShortest(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "1000x640")
	testUI(t)
	var all []uiStep
	all = append(all, stepLoaded)
	for _, percent := range []int{100, 80, 150} {
		var (
			menu       *gtk.PopoverMenu
			one, long  *gtk.Popover
			oneLabel   *gtk.Label
			f0, f1, f2 frameWait
		)
		// viewers is a popover built as the list of a status's viewers
		// (status_owner.go): rows of text in a box, 8 px apart.
		viewers := func(parent gtk.Widgetter, rows int) (*gtk.Popover, *gtk.Label) {
			pop := gtk.NewPopover()
			pop.AddCSSClass("chat-menu")
			pop.SetAutohide(false)
			sw := gtk.NewScrolledWindow()
			sw.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
			sw.SetPropagateNaturalHeight(true)
			sw.SetMaxContentHeight(320)
			sw.SetMinContentWidth(236)
			box := gtk.NewBox(gtk.OrientationVertical, 8)
			var first *gtk.Label
			for i := range rows {
				l := gtk.NewLabel(fmt.Sprintf("Viewer %d", i+1))
				l.SetXAlign(0)
				box.Append(l)
				if first == nil {
					first = l
				}
			}
			sw.SetChild(box)
			pop.SetChild(sw)
			pop.SetParent(parent)
			pop.Popup()
			return pop, first
		}
		where := fmt.Sprintf("%d%%", percent)
		all = append(all,
			uiStep{"scale " + where, func(u *ui) bool { applyFontScale(u.c.host(), percent); return true }},
			uiStep{"frames", f0.done},
			uiStep{where + ": open", func(u *ui) bool {
				m := gio.NewMenu()
				m.Append("One item", "app.none")
				menu = gtk.NewPopoverMenuFromModel(m)
				menu.AddCSSClass("chat-menu")
				menu.SetAutohide(false)
				menu.SetParent(u.sidebar.headerMenu)
				menu.Popup()
				one, oneLabel = viewers(u.sidebar.newChat, 1)
				long, _ = viewers(u.sidebar.Root, 1200)
				return true
			}},
			uiStep{where + ": popovers shown", func(u *ui) bool { return menu.Mapped() && one.Mapped() && long.Mapped() }},
			uiStep{where + ": frames", f1.done},
			uiStep{where + ": short ones as tall as their content", func(u *ui) bool {
				// What the scrolled window asks for is its content's height:
				// the scroll bar's least length adds nothing to it.
				asks := func(what string, sw *gtk.ScrolledWindow, content gtk.Widgetter) {
					if sw == nil {
						failf("%s: the %s has no scrolled window", where, what)
						return
					}
					_, want, _, _ := gtk.BaseWidget(content).Measure(gtk.OrientationVertical, -1)
					_, got, _, _ := sw.Measure(gtk.OrientationVertical, -1)
					if got != want {
						failf("%s: the %s asks for %d px for content of %d px (the scroll bar is at least %d px long)", where, what, got, want, minOf(sw.VScrollbar(), gtk.OrientationVertical, -1))
					}
					if want >= barMinimum && percent <= 100 {
						failf("%s: content of %d px in the %s says nothing: a scroll bar's usual minimum is %d px", where, want, what, barMinimum)
					}
				}
				msw := findScrolled(menu, func(*gtk.ScrolledWindow) bool { return true })
				if msw != nil {
					asks("one-item menu", msw, msw.Child())
				} else {
					asks("one-item menu", nil, nil)
				}
				asks("one-line list", one.Child().(*gtk.ScrolledWindow), oneLabel)
				return true
			}},
			uiStep{where + ": the long list's thumb", func(u *ui) bool {
				lsw := long.Child().(*gtk.ScrolledWindow)
				bar := lsw.VScrollbar().(*gtk.Scrollbar)
				slider := sliderOf(bar)
				if slider == nil || !bar.Mapped() {
					failf("%s: the long list has no scroll bar", where)
					return true
				}
				const least = thumbShortest // at every scale
				if h := slider.Height(); h < least || slider.Width() == 0 {
					failf("%s: the thumb of a list of 1,200 rows is %dx%d px, want at least %d px long", where, slider.Width(), h, least)
				}
				// What the pointer can grab: the thumb and its border all round.
				if b, ok := slider.ComputeBounds(bar); !ok || int(b.Height()) < least+2*thumbBorder || int(b.Width()) < 2*thumbBorder+1 {
					failf("%s: the long list's thumb can be grabbed in %.0fx%.0f px only", where, b.Width(), b.Height())
				}
				return true
			}},
			uiStep{where + ": close", func(u *ui) bool {
				menu.Popdown()
				one.Popdown()
				long.Popdown()
				menu.Unparent()
				one.Unparent()
				long.Unparent()
				return true
			}},
			uiStep{where + ": frames", f2.done})
	}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, all...)
}
