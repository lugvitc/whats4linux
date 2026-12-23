// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"testing"
)

// sbHeader is what a sidebar tab's header looks like, in the sidebar's
// coordinates.
type sbHeader struct {
	bar      sbRect
	title    sbRect
	font     string
	buttons  []sbRect // every button in the bar
	icons    []sbRect // their icons
	newBtn   sbRect   // the tab's "new" action (zero: the tab has none)
	newDisc  color.NRGBA
	newGlyph color.NRGBA
	pill     sbRect // the search pill (zero: none shown)
}

// sbNewActions are the tooltips of the "new" action of each tab.
var sbNewActions = []string{"New chat", "New call", "Add status", "New community"}

// sbMeasureHeader reads the header shown in the sidebar; ok is false
// while it is not laid out yet.
func sbMeasureHeader(u *ui, dir, name string) (h sbHeader, ok bool) {
	side := sbSide(u)
	if side == nil {
		return h, false
	}
	bar := sbFirst(side, sbWithClass("sidebar-header", "community-overview-header", "community-topbar"))
	if bar == nil {
		return h, false
	}
	if h.bar, ok = sbRectIn(bar, side); !ok {
		return h, false
	}
	if title := sbFirst(bar, sbWithClass("sidebar-title", "community-title")); title != nil {
		h.title, _ = sbRectIn(title, side)
		h.font = sbFont(title)
	}
	for _, b := range sbWidgets(bar, sbOfType("GtkButton", "GtkMenuButton")) {
		r, ok := sbRectIn(b, side)
		if !ok {
			return h, false
		}
		h.buttons = append(h.buttons, r)
		icon := sbFirst(b, sbOfType("GtkDrawingArea"))
		if icon == nil {
			continue // a text button (Delete in the Calls selection)
		}
		ir, ok := sbRectIn(icon, side)
		if !ok {
			return h, false
		}
		h.icons = append(h.icons, ir)
		for _, tip := range sbNewActions {
			if b.TooltipText() != tip {
				continue
			}
			h.newBtn = r
			img, err := sbPainted(b, dir, name+"-new")
			if err != nil {
				return h, false
			}
			// Left of the glyph, inside the disc; then the glyph's colour.
			h.newDisc = sbPixel(img, 5, r.h/2)
			h.newGlyph, _, _ = sbPaintedContrast(img, sbRect{ir.x - r.x, ir.y - r.y, ir.w, ir.h})
		}
	}
	if pill := sbFirst(side, sbWithClass("search-pill")); pill != nil {
		h.pill, _ = sbRectIn(pill, side)
	}
	return h, true
}

// TestTabHeadersMatchChats: the header of every sidebar tab has the Chats
// tab's shape: the same height, the title at the same place in the same
// font, 40 px buttons with 24 px icons on the header's centre line, the
// search pill at the same place, and one look for the "new" action (a
// green disc). Calls and Status had a title 4 px further left in a
// regular weight, 38 px buttons with 22 px icons and the pill 4 px left
// and 2 px lower; Communities was 60 px high; Status and Communities had
// a bare outlined plus as their "new" button.
func TestTabHeadersMatchChats(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"dark", "light"} {
		got := map[string]sbHeader{}
		measure := func(name string) []uiStep {
			return steps(sbStepPainted(3), uiStep{"measure " + name, func(u *ui) bool {
				h, ok := sbMeasureHeader(u, dir, theme+"-"+name)
				if ok {
					got[name] = h
				}
				return ok
			}})
		}
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), stepSelf,
			measure("chats"),
			stepTab(callsTabID),
			uiStep{"calls listed", func(u *ui) bool { c := visibleCalls(u.c.host()); return c != nil && len(c.recent) > 0 }},
			measure("calls"),
			stepTab(statusTabID),
			uiStep{"status listed", func(u *ui) bool { return len(statusTabIn(u).groups) > 0 }},
			measure("status"),
			stepTab(channelsTabID),
			measure("channels"),
			stepTab(communitiesTabID),
			patient(stepCommState(tabStateList), 2),
			measure("communities"),
			uiStep{"open the community", func(u *ui) bool {
				tab := commTab(u)
				if len(tab.order) == 0 {
					return false
				}
				tab.open(tab.order[0].c)
				return tab.home != nil
			}},
			measure("community home"),
		)...)
		if t.Failed() {
			return
		}
		ref := got["chats"]
		// The reference itself: what the Chats tab is today.
		if ref.bar.h != 64 || ref.title.x != 20 || len(ref.buttons) != 2 || ref.pill != (sbRect{20, 66, ref.bar.w - 40, 40}) {
			t.Fatalf("%s: Chats header changed: %+v", theme, ref)
		}
		accent := color.NRGBA{0x21, 0xc0, 0x63, 0xff}
		for _, name := range []string{"chats", "calls", "status", "channels", "communities", "community home"} {
			h := got[name]
			where := fmt.Sprintf("%s, %s", theme, name)
			if h.bar.h != ref.bar.h || h.bar.y != 0 {
				t.Errorf("%s: header is %d px high at y=%d, Chats %d at 0", where, h.bar.h, h.bar.y, ref.bar.h)
			}
			for i, b := range h.buttons {
				if b.w != 40 || b.h != 40 {
					t.Errorf("%s: header button %d is %dx%d, want 40x40", where, i, b.w, b.h)
				}
				if 2*b.y+b.h != 2*h.bar.y+h.bar.h {
					t.Errorf("%s: header button %d is centred on y=%.1f, the header on %.1f", where, i, float64(b.y)+float64(b.h)/2, float64(h.bar.y)+float64(h.bar.h)/2)
				}
			}
			for i, ic := range h.icons {
				if ic.w != 24 || ic.h != 24 {
					t.Errorf("%s: header icon %d is %dx%d, want 24x24", where, i, ic.w, ic.h)
				}
			}
			if name == "community home" {
				continue // a sub-page: back button and the community's name
			}
			if h.title.x != ref.title.x || h.font != ref.font {
				t.Errorf("%s: title at x=%d in %s, Chats at x=%d in %s", where, h.title.x, h.font, ref.title.x, ref.font)
			}
			if 2*h.title.y+h.title.h != 2*h.bar.y+h.bar.h {
				t.Errorf("%s: title not on the header's centre line: %+v in %+v", where, h.title, h.bar)
			}
			if name != "communities" && name != "status" { // these two show no search pill
				if h.pill != ref.pill {
					t.Errorf("%s: search pill at %+v, Chats at %+v", where, h.pill, ref.pill)
				}
			}
			if name == "channels" {
				if h.newBtn != (sbRect{}) {
					t.Errorf("%s: unexpected new action %+v", where, h.newBtn)
				}
				continue
			}
			if h.newBtn != ref.newBtn {
				t.Errorf("%s: new button at %+v, Chats at %+v", where, h.newBtn, ref.newBtn)
			}
			if !sbNear(h.newDisc, accent, 2) {
				t.Errorf("%s: new button is %s, want the green disc %s", where, sbHex(h.newDisc), sbHex(accent))
			}
			if !sbNear(h.newGlyph, ref.newGlyph, 8) {
				t.Errorf("%s: new button glyph is %s, Chats %s", where, sbHex(h.newGlyph), sbHex(ref.newGlyph))
			}
			if k := sbContrast(h.newGlyph, h.newDisc); k < 3 {
				t.Errorf("%s: new button glyph %s on %s is %.2f:1, want 3:1", where, sbHex(h.newGlyph), sbHex(h.newDisc), k)
			}
		}
	}
}
