//go:build !race

package gtkui

import (
	"image"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestGalleryPagePaintsPanelToBottom: on "Media, links and docs" the
// list has the panel's colour (not the stock view background) and
// reaches the bottom of the panel: the footer for "loading more" takes
// no room while it shows nothing.
func TestGalleryPagePaintsPanelToBottom(t *testing.T) {
	panel := map[string]string{"dark": "#161717", "light": "#ffffff"}
	for _, theme := range []string{"dark", "light"} {
		for _, tab := range []struct {
			show string
			kind model.GalleryKind
		}{{"m5-gallery-media", model.GalleryMedia}, {"m5-gallery-links", model.GalleryLinks}, {"m5-gallery-docs", model.GalleryDocs}} {
			t.Run(theme+"/"+tab.show, func(t *testing.T) {
				themeLeakProbe(t, ".view { background-color: "+themeLeakColor+"; }")
				dir := t.TempDir()
				runUISteps(t, newM5(t), Options{Theme: theme}, steps(
					stepLoaded,
					stepShotState(tab.show),
					uiStep{"painted", func(u *ui) bool {
						page := galleryOf(u).page
						v := page.views[tab.kind]
						img, err := paintedNRGBA(page.root, dir)
						if err != nil {
							failf("render: %v", err)
							return true
						}
						if n := img.leak(); n > 0 {
							failf("%d pixels of the page are painted by the theme's .view rule", n)
						}
						list, ok := paintRectIn(v.scroll, page.root)
						if !ok || list.Empty() {
							failf("list not placed")
							return true
						}
						// The strip left of the rows (the cell margin) shows the
						// list's own background.
						strip := image.Rect(list.Min.X+1, list.Min.Y, list.Min.X+5, list.Max.Y)
						if !img.all(strip, rgbHex(panel[theme]), 1) {
							failf("list background is not %s everywhere, e.g. %v", panel[theme], img.at(strip.Min.X, strip.Max.Y-2))
						}
						if v.moreSpinner.Visible() || v.moreError.Visible() {
							failf("the footer shows something: the test cannot judge the band")
						}
						if gap := page.root.Height() - list.Max.Y; gap != 0 {
							failf("the list ends %d px above the panel bottom", gap)
						}
						return true
					}},
				)...)
			})
		}
	}
}
