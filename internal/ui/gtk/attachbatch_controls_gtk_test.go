//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// attachTileProbe copies the stock button rules: text colour, frame,
// gradient body and shadow in every state.
const attachTileProbe = `
button { color: ` + themeLeakColor + `; border-color: ` + themeLeakColor + `; background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); box-shadow: 0 0 0 1px ` + themeLeakColor + `; }
button:hover { color: ` + themeLeakColor + `; border-color: ` + themeLeakColor + `; background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
`

// iconChild is b's child when it is one of the app's drawn icons.
func iconChild(b *gtk.Widget) *gtk.DrawingArea {
	btn, ok := b.Cast().(*gtk.Button)
	if !ok {
		return nil
	}
	da, _ := btn.Child().(*gtk.DrawingArea)
	return da
}

// TestAttachPreviewControls: the close, add and remove controls of the
// attachment preview are the app's drawn icons at the sizes its other
// close and add controls use, in palette colours, and the selected tile
// is as large as the add tile.
func TestAttachPreviewControls(t *testing.T) {
	type palette struct{ header, tile, frame string }
	colors := map[string]palette{
		"light": {"#6a7282", "#54656f", "#e5e7e7"}, // .header-button, @secondary, @divider
		"dark":  {"#fafafa", "#ababab", "#333535"}, // .header-button, @secondary_dark, @divider_dark
	}
	for _, theme := range []string{"dark", "light"} {
		for _, show := range []string{"attach-document", "attach-image"} {
			t.Run(theme+"/"+show, func(t *testing.T) {
				withCacheDir(t)
				themeLeakProbe(t, attachTileProbe)
				dir := t.TempDir()
				want := colors[theme]
				runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{Theme: theme}, steps(
					stepLoaded,
					stepShotState(show),
					uiStep{"controls", func(u *ui) bool {
						b := attachmentBatchOf(u.c.host()).cur
						if b == nil {
							failf("no attachment preview")
							return true
						}
						one := func(class string) *gtk.Widget {
							ws := setTestFind(b.root, class)
							if len(ws) != 1 {
								failf("%d widgets with class %s", len(ws), class)
								return nil
							}
							return ws[0]
						}
						closeBtn, add, remove := one("attach-batch-close"), one("attach-batch-add"), one("attach-batch-tile-remove")
						selected := one("selected")
						if closeBtn == nil || add == nil || remove == nil || selected == nil {
							return true
						}
						for _, c := range []struct {
							name  string
							w     *gtk.Widget
							size  int
							color string
						}{
							{"close", closeBtn, 24, want.header},
							{"add", add, 24, want.tile},
							{"remove", remove, 14, "#ffffff"},
						} {
							icon := iconChild(c.w)
							if icon == nil {
								failf("%s is not a drawn icon", c.name)
								continue
							}
							if icon.Width() != c.size || icon.Height() != c.size {
								failf("%s icon is %dx%d, want %d", c.name, icon.Width(), icon.Height(), c.size)
							}
							if got := textColorOf(icon); got != rgbHex(c.color) {
								failf("%s icon is drawn in %v, want %s", c.name, got, c.color)
							}
						}
						if w, h := closeBtn.Width(), closeBtn.Height(); w != 24 || h != 24 {
							// 24 px content in 8 px of padding: a 40 px target.
							failf("close button content is %dx%d", w, h)
						}
						sel, _ := paintRectIn(selected, b.root)
						plus, _ := paintRectIn(add, b.root)
						if sel.Dx() != plus.Dx() || sel.Dy() != plus.Dy() || sel.Dx() != 64 || sel.Dy() != 64 {
							failf("selected tile is %dx%d, add tile %dx%d, want both 64x64", sel.Dx(), sel.Dy(), plus.Dx(), plus.Dy())
						}
						if sel.Min.Y != plus.Min.Y {
							failf("tiles are not on one line: %v, %v", sel, plus)
						}
						if file := iconChild(selected); file != nil { // a document tile
							if got := textColorOf(file); got != rgbHex(want.tile) {
								failf("file icon is drawn in %v, want %s", got, want.tile)
							}
						}
						// Nothing of the header or the strip is theme-painted, and
						// the add tile's frame is the divider colour.
						for _, class := range []string{"attach-batch-header", "attach-batch-footer"} {
							img, err := paintedNRGBA(one(class), dir)
							if err != nil {
								failf("render %s: %v", class, err)
								continue
							}
							if n := img.leak(); n > 0 {
								failf("%d pixels of .%s are painted by the theme's button rules", n, class)
							}
						}
						img, err := paintedNRGBA(add, dir)
						if err != nil {
							failf("render: %v", err)
							return true
						}
						frame := img.at(int(img.x0), add.Height()/2) // the border box's left edge
						frame.A = 0xff
						if !rgbNear(frame, rgbHex(want.frame), 6) {
							failf("add tile frame is %v, want %s", frame, want.frame)
						}
						if c := img.at(4, 4); c != (color.NRGBA{}) {
							failf("add tile body is %v, want nothing", c)
						}
						return true
					}},
				)...)
			})
		}
	}
}

// TestAttachPreviewTilesAtUIScales: the selected tile and the add tile
// keep one size at 80 % and 150 %, and the drawn icons follow the scale.
func TestAttachPreviewTilesAtUIScales(t *testing.T) {
	for _, percent := range []int{80, 150} {
		t.Run(fmt.Sprint(percent), func(t *testing.T) {
			withCacheDir(t)
			runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{Theme: "dark"}, steps(
				stepLoaded,
				stepShotState("attach-image"),
				uiStep{"scale", func(u *ui) bool { applyFontScale(u.c.host(), percent); return true }},
				stepSettle("restyle", 800*time.Millisecond),
				uiStep{"tiles", func(u *ui) bool {
					b := attachmentBatchOf(u.c.host()).cur
					if b == nil {
						failf("no attachment preview")
						return true
					}
					sel, add := setTestFind(b.root, "selected"), setTestFind(b.root, "attach-batch-add")
					closeBtn := setTestFind(b.root, "attach-batch-close")
					if len(sel) != 1 || len(add) != 1 || len(closeBtn) != 1 {
						failf("tiles: %d selected, %d add, %d close", len(sel), len(add), len(closeBtn))
						return true
					}
					s, _ := paintRectIn(sel[0], b.root)
					a, _ := paintRectIn(add[0], b.root)
					if s.Dx() != a.Dx() || s.Dy() != a.Dy() || s.Dx() != s.Dy() || s.Min.Y != a.Min.Y {
						failf("selected tile %v, add tile %v", s, a)
					}
					want := scaleSize(24, percent)
					for name, w := range map[string]*gtk.Widget{"close": closeBtn[0], "add": add[0]} {
						if icon := iconChild(w); icon == nil || icon.Width() != want || icon.Height() != want {
							failf("%s icon is not %d px", name, want)
						}
					}
					applyFontScale(u.c.host(), 100)
					return true
				}},
			)...)
		})
	}
}
