// GTK display tests of the scroll bar in windows that are not the app's
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The app's scroll bar and its cleared list ends are for the app's own
// window. The toolkit's windows in the same process (the file chooser, the
// colour dialog, the inspector) have the toolkit's colours, on which the
// app's thumb can hardly be seen (only the app's window knows about the
// dark theme): they keep the theme's scroll bar and the theme's glow,
// whole, in both of the app's themes.
func TestThemeScrollbarInOtherWindows(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			testUI(t)
			s := newBarStage(t, theme == "dark") // the app's window, its stylesheet and the probe
			_, rest, _, _ := thumbColors(s.dark)

			content := gtk.NewBox(gtk.OrientationVertical, 0)
			content.SetSizeRequest(100, 3000)
			sw := gtk.NewScrolledWindow()
			sw.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
			sw.SetChild(content)
			sw.SetSizeRequest(300, 240)
			sw.SetHAlign(gtk.AlignStart)
			sw.SetVAlign(gtk.AlignStart)
			other := gtk.NewWindow() // a window of the toolkit's: none of the app's classes
			other.SetDefaultSize(700, 560)
			other.SetChild(sw)
			other.Present()
			t.Cleanup(other.Destroy)
			pumpUntil(t, "second window mapped", func() bool { return sw.Mapped() && sw.Height() > 0 })
			pumpFrames(t, other, 3)
			drive, err := driveScrolled(sw)
			if err != nil {
				t.Fatal(err)
			}
			bar := sw.VScrollbar().(*gtk.Scrollbar)
			if !bar.HasCSSClass("overlay-indicator") {
				t.Skip("overlay scrolling is off on this machine")
			}
			tmp := t.TempDir()

			// The scroll bar: the theme's (here the probe's magenta), none of the app's.
			drive.scroll(0, 1)
			pumpUntil(t, "scroll bar shown", func() bool { return bar.Opacity() > 0.999 })
			pumpFrames(t, other, 2)
			img, err := paintedImage(bar, filepath.Join(tmp, "bar.png"))
			if err != nil {
				t.Fatal(err)
			}
			probe, painted := 0, 0
			for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
				for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
					if c := img.NRGBAAt(x, y); probeColor(c) {
						probe++
					} else if c.A > 3 {
						painted++
					}
				}
			}
			if probe == 0 || painted > 0 {
				t.Errorf("the other window's scroll bar has %d px of the theme's and %d px that are not: want the theme's bar, whole", probe, painted)
			}

			// A pulled end: the theme's glow.
			sw.VAdjustment().SetValue(0)
			pumpFrames(t, other, 2)
			restImg, err := paintedImage(sw, filepath.Join(tmp, "rest.png"))
			if err != nil {
				t.Fatal(err)
			}
			drive.begin()
			for range 6 {
				drive.move(0, -40)
			}
			pumpUntil(t, "the theme's glow at the pulled end", func() bool {
				now, err := paintedImage(sw, filepath.Join(tmp, "held.png"))
				sw.QueueDraw()
				return err == nil && newProbePixels(restImg, now) >= 50
			})
			drive.end()

			// The app's own window, beside it, has the app's bar.
			s.checkBar("app-window", s.overlayBar(), thumbThin, rest)
		})
	}
}
