//go:build !race

package gtkui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// appCSS loads the app's stylesheet on w's display for the test, so CSS
// animations (badge pops, toast rises) run as in the app.
func appCSS(t *testing.T, w gtk.Widgetter) {
	t.Helper()
	assets, err := prepareAssets()
	if err != nil {
		t.Fatal(err)
	}
	css, err := embeddedCSS(dirURI(assets))
	if err != nil {
		t.Fatal(err)
	}
	prov := gtk.NewCSSProvider()
	if errs, _ := loadCSSChecked(prov, css); len(errs) > 0 {
		t.Fatalf("css errors: %v", errs)
	}
	d := gtk.BaseWidget(w).Display()
	gtk.StyleContextAddProviderForDisplay(d, prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	t.Cleanup(func() { gtk.StyleContextRemoveProviderForDisplay(d, prov) })
}

// paintedCenter is the color of w's center pixel in win's next painted
// frame; painted is false when w paints nothing (hidden, or a CSS fade
// at opacity 0). w's own CSS opacity is part of its rendering.
func paintedCenter(t *testing.T, win *gtk.Window, w gtk.Widgetter) (r, g, b, a uint32, painted bool) {
	t.Helper()
	pumpFrames(t, win, 1)
	r, g, b, a, painted, err := centerPixel(w, filepath.Join(t.TempDir(), "w.png"))
	if err != nil {
		t.Fatal(err)
	}
	return r, g, b, a, painted
}

// centerPixel is the color of w's center pixel as last painted, rendered
// through path; painted is false when w paints nothing. For main-loop
// steps, which cannot pump frames or fail the test themselves.
func centerPixel(w gtk.Widgetter, path string) (r, g, b, a uint32, painted bool, err error) {
	bw := gtk.BaseWidget(w)
	if err := saveWidgetPNG(w, bw.Width(), bw.Height(), path); err != nil {
		if strings.Contains(err.Error(), "empty render node") {
			return 0, 0, 0, 0, false, nil
		}
		return 0, 0, 0, 0, false, err
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, 0, 0, false, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return 0, 0, 0, 0, false, err
	}
	bb := img.Bounds()
	r, g, b, a = img.At(bb.Min.X+bb.Dx()/2, bb.Min.Y+bb.Dy()/2).RGBA()
	return r, g, b, a, true, nil
}

// paintedAlpha is the alpha of w's center pixel in win's next painted
// frame (0 when w paints nothing).
func paintedAlpha(t *testing.T, win *gtk.Window, w gtk.Widgetter) uint32 {
	t.Helper()
	_, _, _, a, _ := paintedCenter(t, win, w)
	return a
}

// fadesWithin reports whether w paints translucent in any of win's
// frames during d: an entrance animation (opacity from 0) is running.
func fadesWithin(t *testing.T, win *gtk.Window, w gtk.Widgetter, d time.Duration) bool {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		if paintedAlpha(t, win, w) < 0xffff {
			return true
		}
	}
	return false
}
