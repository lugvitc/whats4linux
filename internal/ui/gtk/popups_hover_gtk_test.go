// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// pickedRow is the menu row GTK finds at (x, y) of the popover p, as it
// does for a pointer there (-1 = none).
func pickedRow(p *gtk.Popover, x, y float64) int {
	w := p.Pick(x, y, gtk.PickDefault)
	for i, r := range menuRows(p) {
		if w != nil && (sameObject(w, r) || gtk.BaseWidget(w).IsAncestor(r)) {
			return i
		}
	}
	return -1
}

// When a popover takes the grab GTK looks for the widget under the
// pointer in it before its first layout. Every row of a menu is then
// still at the origin, and the last one was found and drawn hovered
// (TestRealPointerButtonMenusOpenWithoutHover shows it with a real
// pointer). Until the layout nothing in the popover can be found; after
// it the rows can.
func TestMenuRowsNotUnderPointerBeforeLayout(t *testing.T) {
	bad := &popProblems{}
	defer bad.report(t)
	var row *timelineRow
	var menu *gtk.Popover
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		stepOpenSlow(fake.GroupChatID),
		uiStep{"a row", func(u *ui) bool {
			row = onScreenRow(u, false)
			return row != nil && row.menu.chevron.Width() > 0
		}},
		uiStep{"open, before the first layout", func(u *ui) bool {
			if !row.menu.open(nil) {
				return failNow("no menu")
			}
			menu = row.menu.popover
			if popoverLaidOut(menu) {
				return failNow("the menu has its layout at once: the test proves nothing")
			}
			for _, at := range [][2]float64{{-1, -1}, {0, 0}, {4, 4}, {12, 8}} {
				if i := pickedRow(menu, at[0], at[1]); i >= 0 {
					bad.addf("before its first layout the menu has row %d of %d under a pointer at %v", i+1, len(menuRows(menu)), at)
				}
			}
			return true
		}},
		uiStep{"laid out", func(u *ui) bool {
			return menu.Mapped() && popoverLaidOut(menu) && popContents(menu).CanTarget()
		}},
		uiStep{"rows are found again", func(u *ui) bool {
			rows := menuRows(menu)
			r, _ := popBoundsIn(rows[1], menu)
			if i := pickedRow(menu, float64(r.Min.X+r.Dx()/2), float64(r.Min.Y+r.Dy()/2)); i != 1 {
				bad.addf("after the layout a pointer on row 2 finds row %d", i+1)
			}
			menu.Popdown()
			return true
		}},
	)...)
}
