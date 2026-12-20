// GTK display tests of the UI-scale layer (see sidebar_gtk_test.go for why
// they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// uiScaleTestPercents are the font sizes of the setting other than 100%.
func uiScaleTestPercents() []int {
	return slices.DeleteFunc(slices.Clone(model.FontScales), func(p int) bool { return p == 100 })
}

// useScaleLayer installs the UI-scale layer of the app CSS for percent on
// w's display, above the app CSS as Host.SetCSSLayerAt does, and returns the
// func that takes it out again. GTK must accept the layer without a parser
// error or warning.
func useScaleLayer(t *testing.T, w gtk.Widgetter, percent int) (remove func()) {
	t.Helper()
	app, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	provider := gtk.NewCSSProvider()
	if errs, warns := loadCSSChecked(provider, fontScaleCSS(app, percent)); len(errs)+len(warns) > 0 {
		t.Fatalf("%d%% layer: parser errors %q, warnings %q", percent, errs, warns)
	}
	display := gtk.BaseWidget(w).Display()
	gtk.StyleContextAddProviderForDisplay(display, provider, gtk.STYLE_PROVIDER_PRIORITY_USER)
	removed := false
	remove = func() {
		if !removed {
			removed = true
			gtk.StyleContextRemoveProviderForDisplay(display, provider)
		}
	}
	t.Cleanup(remove)
	return remove
}

// TestUIScaleLayerParses: GTK takes the layer of every font size (and of the
// larger scales a platform scale can add) without a parser error or warning,
// and what it parsed is not empty. At 100% the layer is installed empty.
func TestUIScaleLayerParses(t *testing.T) {
	testUI(t)
	app, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, percent := range append(uiScaleTestPercents(), 195, 225, 300) {
		provider := gtk.NewCSSProvider()
		errs, warns := loadCSSChecked(provider, fontScaleCSS(app, percent))
		if len(errs)+len(warns) > 0 {
			t.Errorf("%d%%: parser errors %q, warnings %q", percent, errs, warns)
		}
		if n := len(provider.String()); n < 10000 {
			t.Errorf("%d%%: GTK kept %d bytes of the layer", percent, n)
		}
	}
	if fontScaleSheet(100) != "" {
		t.Fatal("a sheet at 100%")
	}
	provider := gtk.NewCSSProvider()
	if errs, warns := loadCSSChecked(provider, fontScaleIdle); len(errs)+len(warns) > 0 || provider.String() != "" {
		t.Fatalf("idle layer: errors %q, warnings %q, parsed %q", errs, warns, provider.String())
	}
}

// minSize is w's minimum width and height.
func minSize(w gtk.Widgetter) (width, height int) {
	return minOf(w, gtk.OrientationHorizontal, -1), minOf(w, gtk.OrientationVertical, -1)
}

// TestUIScaleLayerKeepsCascade: with the layer of any font size installed, a
// rule of the app CSS that resets a length still wins over the weaker rule
// it overrides. A poll bubble keeps no padding (".bubble.poll { padding: 0 }"
// over ".bubble"), and a tailed bubble keeps its square corner next to the
// tail (".bubble.in.tailed { border-top-left-radius: 0 }" over the
// "border-radius" of ".bubble") while its other top corner stays round.
func TestUIScaleLayerKeepsCascade(t *testing.T) {
	testUI(t)
	const cw, ch = 100, 50
	bubble := func(classes ...string) *gtk.Box {
		b := gtk.NewBox(gtk.OrientationVertical, 0)
		for _, c := range classes {
			b.AddCSSClass(c)
		}
		b.SetHAlign(gtk.AlignStart)
		content := gtk.NewBox(gtk.OrientationVertical, 0)
		content.SetSizeRequest(cw, ch)
		b.Append(content)
		return b
	}
	plain, poll, tailed := bubble("bubble", "in"), bubble("bubble", "in", "poll"), bubble("bubble", "in", "tailed")
	col := gtk.NewBox(gtk.OrientationVertical, 8)
	col.Append(plain)
	col.Append(poll)
	col.Append(tailed)
	useAppCSS(t, col)
	win := showInWindow(t, col)
	clock := gdk.BaseFrameClock(win.FrameClock())

	// The top corners of the tailed bubble: opaque where square, clear
	// where round.
	corners := func() (left, right uint32) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "tailed.png")
		w, h := minSize(tailed)
		if err := saveWidgetPNG(tailed, w, h, path); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, left = img.At(0, 0).RGBA()
		_, _, _, right = img.At(img.Bounds().Dx()-1, 0).RGBA()
		return left >> 8, right >> 8
	}

	pumpUntil(t, "bubbles laid out", func() bool { return tailed.Width() > 0 })
	baseW, baseH := minSize(plain)
	if baseW <= cw || baseH <= ch {
		t.Fatalf("plain bubble minimum %dx%d: the app CSS gives it no padding", baseW, baseH)
	}
	if w, h := minSize(poll); w != cw || h != ch {
		t.Fatalf("poll bubble minimum %dx%d at 100%%, want %dx%d", w, h, cw, ch)
	}
	if l, r := corners(); l != 255 || r != 0 {
		t.Fatalf("tailed bubble at 100%%: top-left alpha %d, top-right %d; want 255 and 0", l, r)
	}

	for _, percent := range uiScaleTestPercents() {
		remove := useScaleLayer(t, col, percent)
		// The layer is in force once the plain bubble's padding has scaled.
		pumpUntil(t, fmt.Sprintf("%d%% layer styled", percent), func() bool {
			clock.RequestPhase(gdk.FrameClockPhaseLayout)
			w, _ := minSize(plain)
			return (w-baseW)*(percent-100) > 0
		})
		if w, h := minSize(poll); w != cw || h != ch {
			t.Errorf("%d%%: poll bubble minimum %dx%d, want %dx%d (its padding is 0)", percent, w, h, cw, ch)
		}
		pumpFrames(t, win, 2)
		if l, r := corners(); l != 255 || r != 0 {
			t.Errorf("%d%%: tailed bubble top-left alpha %d, top-right %d; want 255 (square) and 0 (round)", percent, l, r)
		}
		remove()
		pumpUntil(t, fmt.Sprintf("%d%% layer gone", percent), func() bool {
			clock.RequestPhase(gdk.FrameClockPhaseLayout)
			w, h := minSize(plain)
			return w == baseW && h == baseH
		})
	}
}
