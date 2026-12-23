// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The open list of a settings dropdown (Theme, Language, Font size …) had
// GTK's stock 1 px black border, and nothing marked the current value.

// dropdownChecks are the check marks of the rows of dd's open list with
// the position each stands for, top to bottom.
func dropdownChecks(dd *gtk.DropDown) []*gtk.Widget {
	var out []*gtk.Widget
	popWalk(dd, func(w gtk.Widgetter) bool {
		if bw := gtk.BaseWidget(w); bw.HasCSSClass("pick-check") && bw.Mapped() {
			out = append(out, bw)
		}
		return false
	})
	return out
}

// accentPixels counts the pixels of r in img close to the accent green.
func accentPixels(img *image.NRGBA, r image.Rectangle, look popLook) int {
	n := 0
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if popNear(img.NRGBAAt(x, y), look.accent, 24) {
				n++
			}
		}
	}
	return n
}

func TestSettingsDropdownPopup(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) { testSettingsDropdown(t, look) })
	}
}

func testSettingsDropdown(t *testing.T, look popLook) {
	dir := t.TempDir()
	bad := &popProblems{}
	defer bad.report(t)
	var dd *gtk.DropDown
	open := func(u *ui) *gtk.Popover {
		// The dropdown's own toggle button opens the list.
		if b, ok := dd.FirstChild().(*gtk.ToggleButton); ok {
			b.SetActive(true)
		}
		return popFind(dd, func(*gtk.Popover) bool { return true })
	}
	// marked checks that the list marks row want and no other row.
	marked := func(name string, want int) func(u *ui, p *gtk.Popover) {
		return func(u *ui, p *gtk.Popover) {
			img, err := popRender(p, dir)
			if err != nil {
				bad.addf("%s: %v", name, err)
				return
			}
			checks := dropdownChecks(dd)
			if len(checks) < 3 {
				bad.addf("%s: %d rows with a check mark, want the theme list's 3", name, len(checks))
				return
			}
			for i, c := range checks {
				r, _ := popBoundsIn(c, p)
				n := accentPixels(img, r, look)
				if i == want && n < 8 {
					bad.addf("%s: row %d is the current value but shows no check mark (%d accent pixels)", name, i, n)
				}
				if i != want && n > 0 {
					bad.addf("%s: row %d is not the current value but shows a check mark (%d accent pixels)", name, i, n)
				}
			}
		}
	}
	runUISteps(t, newM5(t), Options{Theme: look.theme}, steps(
		stepLoaded,
		uiStep{"settings, chats", func(u *ui) bool {
			if !openSettings(u.c.Host()).Select("chats") {
				return failNow("no chats screen")
			}
			return true
		}},
		uiStep{"theme dropdown", func(u *ui) bool {
			dds := setTestDropdowns(setTestPage(u))
			if len(dds) == 0 || !dds[0].Mapped() || dds[0].Width() == 0 {
				return false
			}
			dd = dds[0]
			dd.SetSelected(1)
			return true
		}},
		popProbe(t, look.theme+"-settings-dropdown", open, func(u *ui, p *gtk.Popover) {
			f, err := readPopFrame(p, dir)
			if err != nil {
				bad.addf("dropdown list: %v", err)
				return
			}
			checkAppFrame(bad, "dropdown list", f, look.sheet, look.border)
			marked("second entry chosen", 1)(u, p)
		}),
		uiStep{"choose the third entry", func(u *ui) bool { dd.SetSelected(2); return true }},
		// The rows are still bound from the first time: the mark must move.
		popProbe(t, look.theme+"-settings-dropdown-moved", open, marked("third entry chosen", 2)),
	)...)
}
