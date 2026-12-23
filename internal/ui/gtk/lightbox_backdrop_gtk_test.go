//go:build !race

package gtkui

import (
	"image"
	"image/color"
	"testing"
)

// TestLightboxBackdropOpaque: the lightbox hides the window behind it;
// beside the picture nothing of the sidebar or the chat shows through,
// in both themes.
func TestLightboxBackdropOpaque(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			dir := t.TempDir()
			runUISteps(t, lbFake(t), Options{SelectChat: shotM4ChatID, Theme: theme}, steps(
				stepLoaded,
				stepShotState("lightbox"),
				uiStep{"backdrop", func(u *ui) bool {
					lb := lightboxSlotOf(u.c.host()).cur
					if lb == nil {
						failf("no lightbox")
						return true
					}
					// The lightbox's own paint: a translucent backdrop keeps
					// its alpha here.
					img, err := paintedNRGBA(lb.root, dir)
					if err != nil {
						failf("render: %v", err)
						return true
					}
					w, h := lb.root.Width(), lb.root.Height()
					for _, p := range []image.Point{{3, h / 2}, {w - 4, h / 2}, {3, h - 4}, {w - 4, h - 4}} {
						if c := img.at(p.X, p.Y); c != (color.NRGBA{0, 0, 0, 0xff}) {
							failf("backdrop at %v is %v, want opaque black", p, c)
						}
					}
					return true
				}},
			)...)
		})
	}
}
