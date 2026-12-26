//go:build !race

package gtkui

import (
	"fmt"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// checkIndicatorProbe copies the stock rules that paint check boxes and
// radio buttons: a gradient body and a frame, blue when checked.
const checkIndicatorProbe = `
check, radio { border-color: ` + themeLeakColor + `; background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
check:hover, radio:hover { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
check:active, radio:active { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
check:checked, radio:checked { border-color: ` + themeLeakColor + `; background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
check:checked:hover, radio:checked:hover { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
check:checked:active, radio:checked:active { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
`

// The app's ring of an unchecked indicator (@muted in css/base.css).
const checkRingOff = "#8696a0"

// checkIndicatorPaint checks how cb's indicator (CSS node name) is
// painted: no theme paint; unchecked a ring in @muted around nothing,
// checked a shape filled in theme's accent green. It returns "" or what is wrong.
func checkIndicatorPaint(cb *gtk.CheckButton, node, theme, dir string) string {
	img, err := paintedNRGBA(cb, dir)
	if err != nil {
		return "render: " + err.Error()
	}
	if n := img.leak(); n > 0 {
		return "the theme paints the indicator"
	}
	ind := findCSS(cb, node)
	if ind == nil {
		return "no " + node + " node"
	}
	// The indicator's border box: 16 px and a 2 px ring.
	r, _ := paintRectIn(ind, cb)
	if r.Dx() != 20 || r.Dy() != 20 {
		return "indicator is " + r.String() + ", want 20x20"
	}
	// Samples clear of the rounded outline and of the mark in the middle.
	cy := r.Min.Y + r.Dy()/2
	ring, inside, mid := img.at(r.Min.X+1, cy), img.at(r.Min.X+4, cy), img.at(r.Min.X+r.Dx()/2, cy)
	if node == "check" {
		inside = img.at(r.Min.X+3, r.Min.Y+3)
	}
	if cb.Active() {
		if on := rgbHex(themeAccent(theme)); !rgbNear(ring, on, 3) || !rgbNear(inside, on, 3) {
			return fmt.Sprintf("checked indicator is %v / %v, want the accent colour", ring, inside)
		}
		return ""
	}
	if !rgbNear(ring, rgbHex(checkRingOff), 3) {
		return fmt.Sprintf("unchecked ring is %v, want @muted", ring)
	}
	if mid.A != 0 {
		return fmt.Sprintf("unchecked indicator is filled with %v", mid)
	}
	return ""
}

// TestTimerRadiosUsePalette: the radio buttons of Info > Disappearing
// messages are the app's own in every state, both themes.
func TestTimerRadiosUsePalette(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			themeLeakProbe(t, checkIndicatorProbe)
			dir := t.TempDir()
			check := func(u *ui, state string) {
				for d, cb := range panelOf(u).mute.radios {
					if msg := checkIndicatorPaint(cb, "radio", theme, dir); msg != "" {
						failf("%s, radio %v (active %v): %s", state, d, cb.Active(), msg)
						return
					}
				}
			}
			each := func(u *ui, f func(ind *gtk.Widget)) {
				for _, cb := range panelOf(u).mute.radios {
					f(gtk.BaseWidget(findCSS(cb, "radio")))
				}
			}
			runUISteps(t, newM5(t), Options{Theme: theme}, steps(
				stepLoaded,
				stepInfo(fake.M5ContactID),
				uiStep{"open timer page", func(u *ui) bool {
					m := panelOf(u).mute
					m.openTimerPage()
					if len(m.radios) < 2 || !m.radios[0].Active() {
						failf("timer page")
					}
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"rest", func(u *ui) bool {
					check(u, "rest")
					each(u, func(ind *gtk.Widget) { ind.SetStateFlags(gtk.StateFlagPrelight, false) })
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"hover", func(u *ui) bool {
					check(u, "hover")
					each(u, func(ind *gtk.Widget) { ind.SetStateFlags(gtk.StateFlagActive, false) })
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"pressed", func(u *ui) bool {
					check(u, "pressed")
					each(u, func(ind *gtk.Widget) { ind.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive) })
					return true
				}},
			)...)
		})
	}
}

// TestPlainCheckButtonUsesPalette: a check box or radio without a class
// of its own (the selection boxes of the Calls tab) is the app's too.
func TestPlainCheckButtonUsesPalette(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			testUI(t)
			themeLeakProbe(t, checkIndicatorProbe)
			box := gtk.NewBox(gtk.OrientationVertical, 6)
			off, on := gtk.NewCheckButton(), gtk.NewCheckButton()
			on.SetActive(true)
			radioOff, radioOn := gtk.NewCheckButton(), gtk.NewCheckButton()
			radioOff.SetGroup(radioOn)
			radioOn.SetActive(true)
			for _, cb := range []*gtk.CheckButton{off, on, radioOff, radioOn} {
				cb.SetHAlign(gtk.AlignStart)
				box.Append(cb)
			}
			win := showInWindow(t, box)
			if theme == "dark" {
				win.AddCSSClass("dark")
			}
			css := newCSSManager(gtk.BaseWidget(win).Display(), "", "")
			if err := css.start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(css.stop)
			pumpFrames(t, win, 6)
			pumpFor(250 * time.Millisecond) // the theme animates a toggle
			pumpFrames(t, win, 2)
			dir := t.TempDir()
			for name, cb := range map[string]*gtk.CheckButton{"check off": off, "check on": on} {
				if msg := checkIndicatorPaint(cb, "check", theme, dir); msg != "" {
					t.Errorf("%s: %s", name, msg)
				}
			}
			for name, cb := range map[string]*gtk.CheckButton{"radio off": radioOff, "radio on": radioOn} {
				if msg := checkIndicatorPaint(cb, "radio", theme, dir); msg != "" {
					t.Errorf("%s: %s", name, msg)
				}
			}
		})
	}
}

// TestDialogCheckBoxesKeepTheirMargin: the check boxes of the dialogs
// are the app's check box with 8 px before their label.
func TestDialogCheckBoxesKeepTheirMargin(t *testing.T) {
	testUI(t)
	themeLeakProbe(t, checkIndicatorProbe)
	box := gtk.NewBox(gtk.OrientationVertical, 6)
	plain := gtk.NewCheckButton()
	plain.SetHAlign(gtk.AlignStart)
	box.Append(plain)
	classed := map[string]*gtk.CheckButton{}
	for _, class := range []string{"poll-dialog-multiple", "forward-check", "info-dialog-check"} {
		cb := gtk.NewCheckButton()
		cb.AddCSSClass(class)
		cb.SetActive(class == "forward-check")
		cb.SetHAlign(gtk.AlignStart)
		box.Append(cb)
		classed[class] = cb
	}
	win := showInWindow(t, box)
	css := newCSSManager(gtk.BaseWidget(win).Display(), "", "")
	if err := css.start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(css.stop)
	pumpFrames(t, win, 6)
	pumpFor(250 * time.Millisecond) // the theme animates a toggle
	pumpFrames(t, win, 2)
	dir := t.TempDir()
	for class, cb := range classed {
		if msg := checkIndicatorPaint(cb, "check", "light", dir); msg != "" {
			t.Errorf("%s: %s", class, msg)
		}
		if got := cb.Width() - plain.Width(); got != 8 {
			t.Errorf("%s: %d px wider than a plain check box, want 8", class, got)
		}
	}
}
