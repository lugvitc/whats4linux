// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// sbRow is one list row of a sidebar tab, in the sidebar's coordinates.
type sbRow struct {
	what   string
	row    sbRect // the row's own box (what a hover highlights)
	avatar sbRect // the picture or pictogram in the avatar column
	name   sbRect
	font   string
	colour color.NRGBA
	time   sbRect // zero: the row shows no time
}

// sbRowClasses are the row boxes of the five tabs' lists.
var sbRowClasses = []string{"chat-row", "calls-row", "status-row", "community-group-row", "community-create", "community-shortcut"}

// sbMeasureRows reads every list row shown in the sidebar; ok is false
// while one is not laid out yet.
func sbMeasureRows(u *ui) (rows []sbRow, ok bool) {
	side := sbSide(u)
	if side == nil {
		return nil, false
	}
	for _, w := range sbWidgets(side, sbWithClass(sbRowClasses...)) {
		var r sbRow
		if r.row, ok = sbRectIn(w, side); !ok {
			return nil, false
		}
		pic := sbFirst(w, sbWithClass("avatar", "square-avatar", "status-ring", "calls-plus", "community-action-icon"))
		name := sbFirst(w, sbWithClass("chat-name", "calls-name", "status-name"))
		if pic == nil || name == nil {
			return nil, false
		}
		if r.avatar, ok = sbRectIn(pic, side); !ok {
			return nil, false
		}
		if r.name, ok = sbRectIn(name, side); !ok {
			return nil, false
		}
		r.what = name.Cast().(*gtk.Label).Text()
		if w.HasCSSClass("linked-chat") {
			r.what += " (three lines)"
		}
		r.font, r.colour = sbFont(name), sbColour(name)
		if tm := sbFirst(w, sbWithClass("chat-time", "calls-stamp")); tm != nil {
			r.time, _ = sbRectIn(tm, side)
		}
		rows = append(rows, r)
	}
	return rows, len(rows) > 0
}

// TestTabRowsMatchChats: the list rows of every sidebar tab have the
// Chats tab's metrics: the row box (inset 10 px, 72 px high), the avatar
// column (48 px wide, 12 px in), the name column 16 px after it in the
// same font and colour, and the time ending 12 px before the row's right
// edge. Calls rows were 76 px, full-bleed, with avatar, name and time at
// other x; "Add favourite" stood 12 px left of the names under it;
// Status names were 6 px left and medium weight; Communities rows were
// 76 px with the time 14 px short, and "Announcements" 8 px right of the
// groups in the same card. Checked in both themes and at the 150 % and
// 80 % UI scales (sizes do not depend on the theme).
func TestTabRowsMatchChats(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		scales := []int{100}
		if theme == "dark" {
			scales = []int{100, 150, 80}
		}
		got := map[string][]sbRow{}
		var all []uiStep
		for _, pc := range scales {
			all = append(all, sbStepScale(pc)...)
			all = append(all, sbTour(func(name string) []uiStep {
				key := fmt.Sprintf("%d%% %s", pc, name)
				return steps(sbStepPainted(3), uiStep{"measure " + key, func(u *ui) bool {
					rows, ok := sbMeasureRows(u)
					if ok {
						got[key] = rows
					}
					return ok
				}})
			})...)
		}
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(patient(stepLoaded, 3), stepSelf, all, sbStepScale(100))...)
		if t.Failed() {
			return
		}
		for _, pc := range scales {
			sbCheckRows(t, fmt.Sprintf("%s, %d%%", theme, pc), pc, func(name string) []sbRow { return got[fmt.Sprintf("%d%% %s", pc, name)] })
		}
	}
}

func sbCheckRows(t *testing.T, run string, percent int, got func(name string) []sbRow) {
	t.Helper()
	var ref sbRow
	for _, r := range got("chats") {
		if r.time != (sbRect{}) && r.avatar.h == scaleSize(48, percent) {
			ref = r
			break
		}
	}
	if ref.row.w == 0 {
		t.Fatalf("%s: no Chats row measured: %+v", run, got("chats"))
	}
	// The reference itself: what a Chats row is today. Other scales have
	// half-pixel sizes, which GTK rounds per widget: there the tabs are
	// compared with the Chats tab to the pixel next to it.
	tol := 1
	if percent == 100 {
		tol = 0
		if ref.row.x != 10 || ref.row.h != 72 || ref.avatar != (sbRect{22, ref.row.y + 12, 48, 48}) || ref.name.x != 86 || ref.time.right() != ref.row.right()-12 {
			t.Fatalf("%s: Chats row changed: %+v", run, ref)
		}
	}
	want := map[string]int{"chats": 4, "calls": 4, "status": 4, "channels": 3, "communities": 5, "community home": 5}
	if percent != 100 {
		// The ring around a Status picture keeps its 48 px at every UI
		// scale (a known gap of the scale layer, not of these rows).
		delete(want, "status")
	}
	for name, min := range want {
		rows := got(name)
		if len(rows) < min {
			t.Errorf("%s, %s: %d rows measured, want at least %d: %+v", run, name, len(rows), min, rows)
		}
		times := 0
		for _, r := range rows {
			where := fmt.Sprintf("%s, %s, %q", run, name, r.what)
			// A community group in Chats has three lines and a pair of
			// small pictures in the avatar column: taller, as designed.
			three := name == "chats" && r.row.h != ref.row.h
			if r.row.x != ref.row.x || r.row.w != ref.row.w || r.row.h != ref.row.h && !three {
				t.Errorf("%s: row box x=%d w=%d h=%d, Chats x=%d w=%d h=%d", where, r.row.x, r.row.w, r.row.h, ref.row.x, ref.row.w, ref.row.h)
			}
			// A 40 px picture stands in the middle of the 48 px column.
			if !three && (sbOff(2*r.avatar.x+r.avatar.w, 2*ref.avatar.x+ref.avatar.w, 2*tol) || sbOff(r.avatar.w, ref.avatar.w, tol) && r.avatar.w != scaleSize(40, percent)) {
				t.Errorf("%s: avatar x=%d w=%d, Chats column x=%d w=%d", where, r.avatar.x, r.avatar.w, ref.avatar.x, ref.avatar.w)
			}
			if !three && sbOff(2*r.avatar.y+r.avatar.h, 2*r.row.y+r.row.h, 2*tol) {
				t.Errorf("%s: avatar %+v not centred in its row %+v", where, r.avatar, r.row)
			}
			// (The pair of pictures of a three-line row keeps its 48 px at
			// every UI scale: its name is compared at 100 % only.)
			if sbOff(r.name.x, ref.name.x, tol) && !(three && percent != 100) {
				t.Errorf("%s: name at x=%d, Chats at x=%d", where, r.name.x, ref.name.x)
			}
			// A community's own row is the heading of its card: bold by design.
			if heading := name == "communities" && r.time == (sbRect{}) && r.avatar.w == ref.avatar.w && r.what != "New community"; r.font != ref.font && !heading {
				t.Errorf("%s: name in %s, Chats in %s", where, r.font, ref.font)
			}
			if r.colour != ref.colour {
				t.Errorf("%s: name colour %s, Chats %s", where, sbHex(r.colour), sbHex(ref.colour))
			}
			if r.time != (sbRect{}) {
				times++
				if r.time.right() != ref.time.right() {
					t.Errorf("%s: time ends at x=%d, Chats at x=%d", where, r.time.right(), ref.time.right())
				}
			}
		}
		if name != "status" && times == 0 {
			t.Errorf("%s, %s: no row with a time measured", run, name)
		}
	}
}
