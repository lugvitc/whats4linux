// GTK display test of the colour editor's fields (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// paintedImage is w as it paints itself (nothing behind it).
func paintedImage(w gtk.Widgetter, path string) (image.Image, error) {
	bw := gtk.BaseWidget(w)
	if err := saveWidgetPNG(w, bw.Width(), bw.Height(), path); err != nil {
		return nil, err
	}
	return readPNG(path)
}

// rgbaAt is the pixel of img at x, y as 8-bit NRGBA.
func rgbaAt(img image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y)).(color.NRGBA)
}

// TestColourEditorFieldsAreOurs: the hex entries and the swatch buttons
// of the colour editor are drawn in the app's field style in both themes
// (the drop-down next to them: flat, 12 px corners, 40 px high), not as
// the stock theme's framed entry and framed colour button.
func TestColourEditorFieldsAreOurs(t *testing.T) {
	for _, c := range []struct {
		theme string
		fill  color.NRGBA // the field colour: @dark_tertiary, @light_secondary
	}{
		{"dark", color.NRGBA{0x2e, 0x2f, 0x2f, 0xff}},
		{"light", color.NRGBA{0xf0, 0xf2, 0xf5, 0xff}},
	} {
		t.Run(c.theme, func(t *testing.T) {
			advTestIsolate(t, "")
			dir := t.TempDir()
			swatch := color.NRGBA{0xff, 0xd6, 0xa5, 0xff}
			var row *themeSelRow
			runUISteps(t, newAdvTestBackend(""), Options{Theme: c.theme}, steps(advTestOpen,
				uiStep{"pick a component", func(u *ui) bool {
					s := openThemeSelector(u.c.host())
					if s == nil || !s.Select("Chat Bubble") {
						failf("no colour editor")
						return true
					}
					label := themeSelLabels("Chat Bubble", s.dark)[0]
					if !s.SetDraft(label, "#ffd6a5") {
						failf("no row for %q", label)
					}
					row = s.rows[label]
					return true
				}},
				stepFrames(3),
				uiStep{"fields painted", func(u *ui) bool {
					s := openThemeSelector(u.c.host())
					// The box of all rows paints nothing itself: its picture is
					// the fields at their place, at their real size, with the
					// empty gap under the first row's fields.
					rows := s.rowsBox
					img, err := paintedImage(rows, filepath.Join(dir, "fields.png"))
					if err != nil {
						failf("fields: %v", err)
						return true
					}
					eb, _ := boxIn(row.entry, rows)
					bb, _ := boxIn(row.btn, rows)
					if rb, _ := boxIn(rows, rows); bb.bottom()+4 > rb.bottom() || eb.bottom()+4 > rb.bottom() {
						failf("no gap under the first row to look at")
						return true
					}
					dd, _ := boxIn(s.groupDD, s.root)
					at := func(b box, dx, dy float64) color.NRGBA { return rgbaAt(img, int(b.x+dx), int(b.y+dy)) }
					var problems []string
					note := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
					if got := at(eb, 6, eb.h/2); got != c.fill {
						note("entry fill %v, want %v", got, c.fill)
					}
					// No frame: the edges have the fill's colour.
					for _, d := range [][2]float64{{eb.w / 2, 0}, {eb.w / 2, eb.h - 1}, {0, eb.h / 2}, {eb.w - 1, eb.h / 2}} {
						if got := at(eb, d[0], d[1]); got != c.fill {
							note("entry edge at %v is %v, want the fill %v (a frame?)", d, got, c.fill)
						}
					}
					// 12 px corners: nothing painted 2 px in, where a 5 px corner is.
					if got := at(eb, 2, 2); got.A != 0 {
						note("entry corner (2,2) painted %v, want a 12 px round corner", got)
					}
					if eb.h != dd.h {
						note("entry is %.0f px high, the drop-down %.0f", eb.h, dd.h)
					}
					// The colour fills the button: no frame, no padding around it.
					for _, d := range [][2]float64{{bb.w / 2, bb.h / 2}, {bb.w / 2, 3}, {3, bb.h / 2}, {bb.w - 4, bb.h / 2}, {bb.w / 2, bb.h - 4}} {
						if got := at(bb, d[0], d[1]); got != swatch {
							note("swatch at %v is %v, want the colour %v", d, got, swatch)
						}
					}
					if got := at(bb, 2, 2); got.A != 0 {
						note("swatch corner (2,2) painted %v, want a round corner", got)
					}
					if bb.h != eb.h {
						note("swatch is %.0f px high, the entry %.0f", bb.h, eb.h)
					}
					// Nothing under the fields: no shadow of the stock entry or
					// colour button (a 1 px line under the swatch in the light theme).
					for name, b := range map[string]box{"entry": eb, "swatch": bb} {
						for dy := 0.0; dy < 3; dy++ {
							if got := at(b, b.w/2, b.h+dy); got.A != 0 {
								note("%v painted %.0f px under the %s", got, dy+1, name)
							}
						}
					}
					if len(problems) > 0 {
						failf("%s: %s", c.theme, strings.Join(problems, "; "))
					}
					return true
				}},
			)...)
		})
	}
}
