// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// sbPane is what the empty content pane of a tab paints: its background
// and the green bar along its bottom edge.
type sbPane struct {
	bg   color.NRGBA // away from the centred content
	bar  color.NRGBA // the bottom row of pixels
	barH int         // rows of that colour from the bottom, on the left edge, the middle and the right edge
}

// sbMeasurePane renders the content pane and reads its background and
// bottom bar; ok is false while it paints nothing. The bar ends the
// pane's content: in a window too short for the content it is scrolled
// to first.
func sbMeasurePane(u *ui, dir, name string) (p sbPane, ok bool) {
	if sw := sbFirst(u.content, sbOfType("GtkScrolledWindow")); sw != nil {
		adj := sw.Cast().(*gtk.ScrolledWindow).VAdjustment()
		if end := adj.Upper() - adj.PageSize(); end > adj.Value()+0.5 {
			adj.SetValue(end)
			return p, false
		}
	}
	img, err := sbPainted(u.content, dir, name)
	if err != nil {
		return p, false
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 100 || h < 100 {
		return p, false
	}
	// Left and right of the centred content (and of an overlay scrollbar).
	p.bg = sbPixel(img, 4, 8)
	for _, pt := range [][2]int{{4, h / 2}, {w - 13, 8}, {w - 13, h / 2}} {
		if c := sbPixel(img, pt[0], pt[1]); c != p.bg {
			return sbPane{bg: c}, true // not one flat background: reported by the caller
		}
	}
	p.bar = sbPixel(img, w/2, h-1)
	p.barH = h
	for _, x := range []int{4, w / 2, w - 13} {
		n := 0
		for n < h && sbPixel(img, x, h-1-n) == p.bar {
			n++
		}
		p.barH = min(p.barH, n)
	}
	return p, true
}

// TestWelcomePanesShareOneLook: the empty content pane of all five tabs
// has the look of the Chats one: the chat wallpaper colour with the 6 px
// green bar along the bottom. Status had no bar on the panel colour (white
// in the light theme), Calls no bar on a third background. The other page
// of the Calls pane, the dial pad, looks like its welcome page.
func TestWelcomePanesShareOneLook(t *testing.T) {
	dir := t.TempDir()
	want := map[string]color.NRGBA{
		"dark":  {0x16, 0x17, 0x17, 0xff}, // @wallpaper_dark
		"light": {0xef, 0xea, 0xe2, 0xff}, // @wallpaper
	}
	bar := color.NRGBA{0x43, 0xd1, 0x87, 0xff} // @welcome_border
	for _, theme := range []string{"dark", "light"} {
		got := map[string]sbPane{}
		// Polled until two renders in a row, sbRenderGap apart, agree:
		// the panes cross-fade.
		measure := func(name string) []uiStep {
			var last sbPane
			var shot time.Time
			return steps(sbStepPainted(3), uiStep{"measure " + name, func(u *ui) bool {
				if !sbQuiet(u) || time.Since(shot) < sbRenderGap {
					return false
				}
				p, ok := sbMeasurePane(u, dir, theme+"-"+name)
				shot = time.Now()
				settled := ok && p == last
				if last = p; settled {
					got[name] = p
				}
				return settled
			}})
		}
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), stepSelf, sbStepNoPointer,
			measure("chats"),
			stepTab(callsTabID), measure("calls"),
			uiStep{"open the dial pad", func(u *ui) bool { visibleCalls(u.c.host()).dial(); return true }},
			measure("calls, dial pad"),
			stepTab(statusTabID), measure("status"),
			stepTab(channelsTabID), measure("channels"),
			stepTab(communitiesTabID), measure("communities"),
		)...)
		if t.Failed() {
			return
		}
		ref := got["chats"]
		// The reference itself: what the Chats pane is today.
		if ref.bg != want[theme] || ref.bar != bar || ref.barH != 6 {
			t.Fatalf("%s: Chats welcome pane changed: background %s, bar %s %d px", theme, sbHex(ref.bg), sbHex(ref.bar), ref.barH)
		}
		for _, name := range []string{"calls", "calls, dial pad", "status", "channels", "communities"} {
			if p := got[name]; p != ref {
				t.Errorf("%s, %s: background %s with a %d px bar %s, Chats: %s with a %d px bar %s",
					theme, name, sbHex(p.bg), p.barH, sbHex(p.bar), sbHex(ref.bg), ref.barH, sbHex(ref.bar))
			}
		}
	}
}
