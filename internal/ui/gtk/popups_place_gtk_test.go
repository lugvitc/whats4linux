// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image"
	"testing"

	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// Where real popups land, as the compositor placed them, in a floating
// window of the two sizes the audit used. A floating window has free
// screen around it: that is when the attach menu opened below the
// window's bottom edge and the message menu hung over the sidebar.

// popWindowSizes are the window sizes of the placement tests.
var popWindowSizes = []string{"1280x800", "800x600"}

// windowRect is the window's content in its own coordinates.
func windowRect(u *ui) image.Rectangle {
	return image.Rect(0, 0, u.window.Width(), u.window.Height())
}

// popPointIn is (x, y) of w in the window's coordinates.
func popPointIn(u *ui, w gtk.Widgetter, x, y int) image.Point {
	p, ok := gtk.BaseWidget(w).ComputePoint(u.window, graphene.NewPointAlloc().Init(float32(x), float32(y)))
	if !ok {
		return image.Pt(-1, -1)
	}
	return image.Pt(int(p.X()), int(p.Y()))
}

// The menu buttons of the composer and of the status viewer asked for a
// popover above them, but GtkMenuButton overrode that with its own
// direction (down): with free screen below the window the attach menu
// opened about 170 px outside it.
func TestMenuButtonsOpenUpwardsInsideWindow(t *testing.T) {
	for _, size := range popWindowSizes {
		t.Run(size, func(t *testing.T) {
			t.Setenv("W4L_TEST_WINDOW", size)
			twoVoiceSources(t) // a short recording source menu: room for it above and below
			bad := &popProblems{}
			defer bad.report(t)
			// above checks that the popover asks for the side above its
			// button and opened there; inside also that it stays within
			// the window. Where it opened is not enough: with no room on
			// the screen below the window (the attach menu under a
			// 1280x800 window on a 1080 px screen) the compositor turns a
			// popover that asked for the side below upwards by itself.
			above := func(name string, inside bool, button func(u *ui) gtk.Widgetter) func(u *ui, p *gtk.Popover) {
				return func(u *ui, p *gtk.Popover) {
					menu, ok := popWindowRect(&u.window.Window, p)
					anchor, ok2 := popBoundsIn(button(u), u.window)
					if !ok || !ok2 {
						bad.addf("%s: no geometry", name)
						return
					}
					if side := p.Position(); side != gtk.PosTop {
						bad.addf("%s: the popover asks for the %v side of its button, want the top", name, side)
					}
					if menu.Max.Y > anchor.Min.Y {
						bad.addf("%s: the popover %v does not open above its button %v", name, menu, anchor)
					}
					if inside && !menu.In(windowRect(u)) {
						bad.addf("%s: the popover %v leaves the window %v", name, menu, windowRect(u))
					}
				}
			}
			var bar *gtk.Box
			var emoji *gtk.MenuButton
			runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
				stepLoaded,
				stepOpenSlow(fake.M5GroupID),
				popProbe(t, "attach-"+size, func(u *ui) *gtk.Popover {
					u.chatView.input.attach.Popup()
					return u.chatView.input.attach.Popover()
				}, above("attach menu", true, func(u *ui) gtk.Widgetter { return u.chatView.input.attach })),
				// The recording bar's source button and the status
				// viewer's emoji button, on a bar half way up the window:
				// the screen has room for their popovers on both sides
				// (they are too tall to stay inside the small window).
				uiStep{"a bar in the middle", func(u *ui) bool {
					emoji = statusEmoji(u.c.Host(), func(string) {})
					bar = gtk.NewBox(gtk.OrientationHorizontal, 8)
					bar.AddCSSClass("voice-recording-bar")
					bar.SetHAlign(gtk.AlignCenter)
					bar.SetVAlign(gtk.AlignCenter)
					bar.Append(u.chatView.input.micPicker)
					bar.Append(emoji)
					u.surface.AddOverlay(bar)
					return true
				}},
				uiStep{"bar shown", func(u *ui) bool { return emoji.Mapped() && emoji.Width() > 0 }},
				popProbe(t, "mic-"+size, func(u *ui) *gtk.Popover {
					u.chatView.input.micPicker.Popup()
					return u.chatView.input.micPicker.Popover()
				}, above("recording source menu", false, func(u *ui) gtk.Widgetter { return u.chatView.input.micPicker })),
				popProbe(t, "status-emoji-"+size, func(u *ui) *gtk.Popover {
					emoji.Popup()
					return emoji.Popover()
				}, above("status emoji picker", false, func(u *ui) gtk.Widgetter { return emoji })),
				uiStep{"bar removed", func(u *ui) bool {
					bar.Remove(u.chatView.input.micPicker)
					u.surface.RemoveOverlay(bar)
					return true
				}},
			)...)
		})
	}
}
