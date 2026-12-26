// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// sbHeader is what a sidebar tab's header looks like, in the sidebar's
// coordinates. The sidebar may be narrower on a tab whose content pane
// needs more room (a small window at a large UI scale), so what hangs on
// its right edge is compared by its distance from that edge.
type sbHeader struct {
	sideW    int // the sidebar's width while this tab was shown
	bar      sbRect
	title    sbRect
	font     string
	buttons  []sbRect // every button in the bar
	icons    []sbRect // their icons
	newBtn   sbRect   // the tab's "new" action (zero: the tab has none)
	newDisc  color.NRGBA
	newGlyph color.NRGBA
	newHover color.NRGBA // the disc under the pointer
	pill     sbRect      // the search pill (zero: none shown)
}

// sbNewActions are the tooltips of the "new" action of each tab.
var sbNewActions = []string{"New chat", "New call", "Add status", "New community"}

// sbNewButton is the "new" action in the header shown in the sidebar (nil:
// the tab has none).
func sbNewButton(u *ui) *gtk.Widget {
	bar := sbFirst(sbSide(u), sbWithClass("sidebar-header", "community-overview-header"))
	return sbFirst(bar, func(w *gtk.Widget) bool {
		return (sbTypeName(w) == "GtkButton" || sbTypeName(w) == "GtkMenuButton") && slices.Contains(sbNewActions, w.TooltipText())
	})
}

// sbHover puts b in the state the pointer over it gives (a menu button
// paints its inner button), or takes it out of it.
func sbHover(b *gtk.Widget, on bool) {
	for _, w := range []*gtk.Widget{b, gtk.BaseWidget(b.FirstChild())} {
		if on {
			w.SetStateFlags(gtk.StateFlagPrelight, false)
		} else {
			w.UnsetStateFlags(gtk.StateFlagPrelight)
		}
	}
}

// sbStepsHover reads the disc colour of the tab's "new" action while it
// is hovered (after its colour transition), then lets go of it.
func sbStepsHover(dir, name string, keep func(color.NRGBA)) []uiStep {
	var last color.NRGBA
	var shot time.Time
	return []uiStep{
		{"hover the new button of " + name, func(u *ui) bool {
			if b := sbNewButton(u); b != nil {
				sbHover(b, true)
			}
			return true
		}},
		sbStepPainted(3),
		{"read the hovered disc of " + name, func(u *ui) bool {
			b := sbNewButton(u)
			if b == nil {
				return true
			}
			if time.Since(shot) < sbRenderGap {
				return false
			}
			img, err := sbPainted(b, dir, name+"-hover")
			shot = time.Now()
			if err != nil {
				return false
			}
			c := sbPixel(img, 5, b.Height()/2)
			settled := c == last
			if last = c; settled {
				keep(c)
				sbHover(b, false)
			}
			return settled
		}},
	}
}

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
	h.sideW = side.Width()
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
// a bare outlined plus as their "new" button. Checked in both themes and
// at the 150 % and 80 % UI scales (sizes do not depend on the theme).
func TestTabHeadersMatchChats(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"dark", "light"} {
		scales := []int{100}
		if theme == "dark" {
			scales = []int{100, 150, 80}
		}
		got := map[string]sbHeader{}
		var all []uiStep
		for _, pc := range scales {
			all = append(all, sbStepScale(pc)...)
			// Polled until two measurements in a row agree: nothing is
			// read while the tab's page is still being laid out.
			all = append(all, sbTour(func(name string) []uiStep {
				key := fmt.Sprintf("%d%% %s", pc, name)
				var last sbHeader
				return steps(sbStepPainted(3), uiStep{"measure " + key, func(u *ui) bool {
					h, ok := sbMeasureHeader(u, dir, theme+"-"+key)
					settled := ok && reflect.DeepEqual(h, last)
					if last = h; settled {
						h.newHover = got[key].newHover
						got[key] = h
					}
					return settled
				}}, sbStepsHover(dir, theme+"-"+key, func(c color.NRGBA) {
					h := got[key]
					h.newHover = c
					got[key] = h
				}), sbStepPainted(3))
			})...)
		}
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(patient(stepLoaded, 3), stepSelf, sbStepNoPointer, all, sbStepScale(100))...)
		if t.Failed() {
			return
		}
		for _, pc := range scales {
			sbCheckHeaders(t, theme, fmt.Sprintf("%s, %d%%", theme, pc), pc, func(name string) sbHeader { return got[fmt.Sprintf("%d%% %s", pc, name)] })
		}
	}
}

func sbCheckHeaders(t *testing.T, theme, run string, percent int, got func(name string) sbHeader) {
	t.Helper()
	ref := got("chats")
	if len(ref.buttons) != 2 || len(ref.icons) != 2 || ref.newBtn == (sbRect{}) {
		t.Fatalf("%s: Chats header not measured: %+v", run, ref)
	}
	// The reference itself: what the Chats tab is today. Other scales
	// have half-pixel sizes, which GTK rounds per widget: there the tabs
	// are compared with the Chats tab to the pixel next to it.
	tol := 1
	if percent == 100 {
		tol = 0
		if ref.bar.h != 64 || ref.bar.w != ref.sideW || ref.title.x != 20 || ref.buttons[0].w != 40 || ref.icons[0].w != 24 || ref.pill != (sbRect{20, 66, ref.sideW - 40, 40}) {
			t.Fatalf("%s: Chats header changed: %+v", run, ref)
		}
	}
	accent := rgbHex(themeAccent(theme))
	for _, name := range []string{"chats", "calls", "status", "channels", "communities", "community home"} {
		h := got(name)
		where := run + ", " + name
		if h.bar.h != ref.bar.h || h.bar.y != 0 {
			t.Errorf("%s: header is %d px high at y=%d, Chats %d at 0", where, h.bar.h, h.bar.y, ref.bar.h)
		}
		if len(h.buttons) == 0 || len(h.icons) != len(h.buttons) {
			t.Errorf("%s: %d buttons, %d icons measured", where, len(h.buttons), len(h.icons))
		}
		for i, b := range h.buttons {
			if sbOff(b.w, ref.buttons[0].w, tol) || sbOff(b.h, ref.buttons[0].h, tol) {
				t.Errorf("%s: header button %d is %dx%d, Chats %dx%d", where, i, b.w, b.h, ref.buttons[0].w, ref.buttons[0].h)
			}
			if sbOff(2*b.y+b.h, 2*h.bar.y+h.bar.h, 2*tol) {
				t.Errorf("%s: header button %d is centred on y=%.1f, the header on %.1f", where, i, float64(b.y)+float64(b.h)/2, float64(h.bar.y)+float64(h.bar.h)/2)
			}
		}
		for i, ic := range h.icons {
			if ic.w != ref.icons[0].w || ic.h != ref.icons[0].h {
				t.Errorf("%s: header icon %d is %dx%d, Chats %dx%d", where, i, ic.w, ic.h, ref.icons[0].w, ref.icons[0].h)
			}
		}
		if name == "community home" {
			continue // a sub-page: back button and the community's name
		}
		if h.title.x != ref.title.x || h.font != ref.font {
			t.Errorf("%s: title at x=%d in %s, Chats at x=%d in %s", where, h.title.x, h.font, ref.title.x, ref.font)
		}
		if sbOff(2*h.title.y+h.title.h, 2*h.bar.y+h.bar.h, 2*tol) {
			t.Errorf("%s: title not on the header's centre line: %+v in %+v", where, h.title, h.bar)
		}
		if name != "communities" && name != "status" { // these two show no search pill
			if p, r := h.pill, ref.pill; p.x != r.x || p.y != r.y || p.h != r.h || h.sideW-p.right() != ref.sideW-r.right() {
				t.Errorf("%s: search pill at %+v in a %d px sidebar, Chats at %+v in %d px", where, p, h.sideW, r, ref.sideW)
			}
		}
		if name == "channels" {
			if h.newBtn != (sbRect{}) {
				t.Errorf("%s: unexpected new action %+v", where, h.newBtn)
			}
			continue
		}
		if n, r := h.newBtn, ref.newBtn; sbOff(h.sideW-n.right(), ref.sideW-r.right(), tol) || sbOff(n.y, r.y, tol) || n.w != r.w || n.h != r.h {
			t.Errorf("%s: new button at %+v in a %d px sidebar, Chats at %+v in %d px", where, n, h.sideW, r, ref.sideW)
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
		// One hover colour too, and one that differs from the resting disc.
		if h.newHover != ref.newHover || h.newHover == h.newDisc {
			t.Errorf("%s: hovered new button is %s (resting %s), Chats hovered %s", where, sbHex(h.newHover), sbHex(h.newDisc), sbHex(ref.newHover))
		}
	}
}
