//go:build !race

package gtkui

import (
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// lightboxButtonProbe copies the stock button rules that paint a
// gradient body in every state.
const lightboxButtonProbe = `
button { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
button:hover { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
button:active { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
`

// TestLightboxPlayButtonPaint: the video play button of the lightbox is
// a translucent black disc with a white triangle at rest, hovered and
// pressed, in both themes.
func TestLightboxPlayButtonPaint(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			themeLeakProbe(t, lightboxButtonProbe)
			dir := t.TempDir()
			var lb *lightbox
			disc := func(state string, minAlpha, maxAlpha uint8) {
				img, err := paintedNRGBA(lb.play, dir)
				if err != nil {
					failf("%s: render: %v", state, err)
					return
				}
				if n := img.leak(); n > 0 {
					failf("%s: %d pixels of the play button are painted by the theme's button rule", state, n)
				}
				// The button is its 36 px icon with 18 px of padding around.
				w, h := lb.play.Width(), lb.play.Height()
				if c := img.at(-10, h/2); c.R > 4 || c.G > 4 || c.B > 4 || c.A < minAlpha || c.A > maxAlpha {
					failf("%s: disc is %v, want black with alpha %d..%d", state, c, minAlpha, maxAlpha)
				}
				if c := img.at(w/2, h/2); c != (color.NRGBA{0xff, 0xff, 0xff, 0xff}) {
					failf("%s: the triangle is %v, want white", state, c)
				}
			}
			runUISteps(t, lbFake(t), Options{SelectChat: shotM4ChatID, Theme: theme}, steps(
				stepLoaded,
				stepShotState("lightbox-video"),
				uiStep{"unhover", func(u *ui) bool {
					lb = lightboxSlotOf(u.c.host()).cur
					if lb == nil || !lb.play.Visible() {
						failf("no play button")
						return true
					}
					// The compositor's pointer may rest on the button, in the
					// middle of the window.
					lb.play.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"rest", func(u *ui) bool {
					disc("rest", 135, 146) // 55 %
					lb.play.SetStateFlags(gtk.StateFlagPrelight, false)
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"hover", func(u *ui) bool {
					disc("hover", 173, 184) // 70 %
					lb.play.SetStateFlags(gtk.StateFlagActive, false)
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"pressed", func(u *ui) bool {
					disc("pressed", 199, 210) // 80 %
					lb.play.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
					return true
				}},
			)...)
		})
	}
}
