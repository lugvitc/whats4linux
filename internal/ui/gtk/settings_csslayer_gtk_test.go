// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"math"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// TestCSSLayerRanksGTK: ranked layers stack by rank on the display,
// whatever order they are set in; replacing or re-ranking one re-adds the
// providers so GTK's insertion order matches.
func TestCSSLayerRanksGTK(t *testing.T) {
	testUI(t)
	m := newCSSManager(gdk.DisplayGetDefault(), "/tmp", "")
	defer m.stop() // removes every provider from the display
	l := gtk.NewLabel("x")
	l.AddCSSClass("settings-rank-probe")
	win := gtk.NewWindow()
	win.SetChild(l)
	defer win.Destroy()
	win.Present()
	color := func() (r, b float64) {
		for range 20 {
			glib.MainContextDefault().Iteration(false)
		}
		c := l.Color()
		return float64(c.Red()), float64(c.Blue())
	}
	is := func(what string, wantRed bool) {
		t.Helper()
		r, b := color()
		if wantRed && (math.Abs(r-1) > 0.01 || b > 0.01) || !wantRed && (r > 0.01 || math.Abs(b-1) > 0.01) {
			t.Fatalf("%s: red=%v blue=%v (order %v)", what, r, b, m.layerOrder)
		}
	}
	set := func(name, color string, rank int) {
		t.Helper()
		if err := m.setLayerAt(name, ".settings-rank-probe { color: "+color+"; }", rank); err != nil {
			t.Fatal(err)
		}
	}
	// The custom CSS is set first, the theme colours and the font scale
	// later: the ranks still put custom on top.
	set(customCSSLayer, "#ff0000", customCSSRank(customCSSLayer))
	set(themeSelLayer, "#0000ff", customCSSRank(themeSelLayer))
	is("custom above theme colours", true)
	set(fontScaleLayer, "#0000ff", fontScaleRank)
	if err := m.setLayer("other", ".settings-rank-probe { color: #0000ff; }"); err != nil {
		t.Fatal(err)
	}
	is("custom above unranked", true)
	if want := []string{fontScaleLayer, "other", themeSelLayer, customCSSLayer}; !slices.Equal(m.layerOrder, want) {
		t.Fatalf("order %v, want %v", m.layerOrder, want)
	}
	// Replacing a layer keeps its rank (setLayer, Host.SetCSSLayer).
	if err := m.setLayer(themeSelLayer, ".settings-rank-probe { color: #0000ff; }"); err != nil {
		t.Fatal(err)
	}
	is("replaced theme colours stay below custom", true)
	// Re-ranked above custom: the providers follow.
	set(themeSelLayer, "#0000ff", customCSSRankCustom+1)
	is("re-ranked layer wins", false)
	if m.layerOrder[len(m.layerOrder)-1] != themeSelLayer {
		t.Fatalf("order %v", m.layerOrder)
	}
	// A refused sheet keeps the old layer and its rank.
	if err := m.setLayerAt(themeSelLayer, ".settings-rank-probe { colr: red; ", -500); err == nil {
		t.Fatal("parse error accepted")
	}
	if m.layerRanks[themeSelLayer] != customCSSRankCustom+1 {
		t.Fatalf("rank changed by a refused sheet: %d", m.layerRanks[themeSelLayer])
	}
	is("refused sheet changed nothing", false)
	// Removing forgets the rank: set again it is unranked.
	if err := m.setLayer(themeSelLayer, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.layerRanks[themeSelLayer]; ok {
		t.Fatal("rank kept after removal")
	}
	is("removed", true)
	if err := m.setLayer(themeSelLayer, ".settings-rank-probe { color: #0000ff; }"); err != nil {
		t.Fatal(err)
	}
	if want := []string{fontScaleLayer, "other", themeSelLayer, customCSSLayer}; !slices.Equal(m.layerOrder, want) {
		t.Fatalf("order %v, want %v", m.layerOrder, want)
	}
	is("unranked again", true)
}

// TestHostSetCSSLayerAt: the Host facade validates the name and is a no-op
// without a UI; with one, ranks order the layers.
func TestHostSetCSSLayerAt(t *testing.T) {
	if err := (&Host{}).SetCSSLayerAt(" ", "x", 1); err == nil {
		t.Fatal("blank name accepted")
	}
	var nilHost *Host
	if err := nilHost.SetCSSLayerAt("a", "x {", 1); err != nil {
		t.Fatal(err)
	}
	if err := (&Host{}).SetCSSLayerAt("a", "x {", 1); err != nil {
		t.Fatal(err)
	}
	testUI(t)
	m := newCSSManager(gdk.DisplayGetDefault(), "/tmp", "")
	defer m.stop()
	h := &Host{u: &ui{css: m}}
	for _, c := range []struct {
		name string
		rank int
	}{{"c", 5}, {"a", -5}, {"b", 0}} {
		if err := h.SetCSSLayerAt(c.name, ".settings-rank-probe {}", c.rank); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.SetCSSLayer("d", ".settings-rank-probe {}"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "d", "c"}; !slices.Equal(m.layerOrder, want) {
		t.Fatalf("order %v, want %v", m.layerOrder, want)
	}
}
