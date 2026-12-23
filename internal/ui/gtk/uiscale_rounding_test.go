package gtkui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// pxOf is the number of a "<n>px" value.
func pxOf(t *testing.T, v string) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
	if err != nil || !strings.HasSuffix(v, "px") {
		t.Fatalf("%q is not a px length", v)
	}
	return f
}

// wholePx: each rounding on half pixels, zero and negative lengths. What
// GTK's layout makes of a fractional length of each property is measured in
// TestWholePxMatchesGTK; these are the rules that came out of it.
func TestWholePx(t *testing.T) {
	for _, c := range []struct {
		in                 float64
		floor, ceil, trunc float64
	}{
		{0, 0, 0, 0}, {1, 1, 1, 1}, {6, 6, 6, 6},
		{6.5, 6, 7, 6}, {9.5, 9, 10, 9}, {19.5, 19, 20, 19}, {38.5, 38, 39, 38},
		{0.5, 1, 1, 0}, // a padding under 1 px is 1 px, a spacing none
		{-0.5, 0, 0, 0}, {-1, -1, -1, -1}, {-4.5, -4, -4, -4}, {-19.5, -19, -19, -19},
		{1e15 + 0.5, 1e15, 1e15 + 1, 1e15}, {-1e15 - 0.5, -1e15, -1e15, -1e15},
		{math.MaxFloat64, math.MaxFloat64, math.MaxFloat64, math.MaxFloat64},
	} {
		for round, want := range map[pxRounding]float64{pxHalf: c.in, pxFloor: c.floor, pxCeil: c.ceil, pxTrunc: c.trunc} {
			got := wholePx(c.in, round)
			if got != want || math.Signbit(got) && got == 0 {
				t.Errorf("wholePx(%v, %d) = %v, want %v", c.in, round, got, want)
			}
		}
	}
}

// uiScaleRounding: every scalable property has the rounding of its kind.
func TestUIScaleRounding(t *testing.T) {
	want := map[string]pxRounding{
		"font-size": pxHalf, "line-height": pxHalf, "letter-spacing": pxHalf,
		"border-radius": pxHalf, "border-top-left-radius": pxHalf, "border-bottom-right-radius": pxHalf,
		"padding": pxFloor, "padding-left": pxFloor, "margin": pxFloor, "margin-top": pxFloor,
		"outline-offset": pxFloor,
		"min-width":      pxCeil, "min-height": pxCeil,
		"border-spacing": pxTrunc, "-gtk-icon-size": pxTrunc,
	}
	for prop, r := range want {
		if got := uiScaleRounding(prop); got != r {
			t.Errorf("uiScaleRounding(%q) = %d, want %d", prop, got, r)
		}
	}
	for prop := range uiScaleProps {
		if (uiScaleRounding(prop) == pxHalf) != uiScaleFineProps[prop] {
			t.Errorf("%s: half pixels %v, a type metric or radius %v", prop, uiScaleRounding(prop) == pxHalf, uiScaleFineProps[prop])
		}
	}
}

// Box metrics of the layer are whole pixels at every font size (and at the
// sizes only a platform scale reaches): the half pixel the scaled value is
// rounded to, then down for paddings, margins, spacing and icon sizes and
// up for minimum sizes. So the value is never a pixel or more from the
// exact product, grows with the length, and is the length itself at 100%.
func TestScaleLayerRoundsBoxesToWholePixels(t *testing.T) {
	for _, percent := range append(append([]int(nil), model.FontScales...), 195, 225, 300) {
		for _, round := range []pxRounding{pxFloor, pxCeil, pxTrunc} {
			prev := 0.0
			for n := 2; n <= 400; n++ {
				in := strconv.Itoa(n) + "px"
				got := pxOf(t, scalePxList(in, percent, round))
				exact := float64(n*percent) / 100
				half := math.Round(exact*2) / 2
				want := math.Floor(half)
				if round == pxCeil {
					want = math.Ceil(half)
				}
				if got != want {
					t.Fatalf("%d%%, rounding %d: %s scales to %v, want %v (half pixel %v)", percent, round, in, got, want, half)
				}
				if math.Abs(got-exact) >= 1 {
					t.Fatalf("%d%%, rounding %d: %s scales to %v, exact %v", percent, round, in, got, exact)
				}
				if got < prev {
					t.Fatalf("%d%%, rounding %d: %s scales to %v, the length before it to %v", percent, round, in, got, prev)
				}
				prev = got
				// A negative length (a margin) is cut towards zero.
				if neg := pxOf(t, scalePxList("-"+in, percent, pxFloor)); neg != -math.Floor(half) {
					t.Fatalf("%d%%: -%s scales to %v, want %v", percent, in, neg, -math.Floor(half))
				}
				// Type metrics and corner radii keep the half pixel.
				if fine := pxOf(t, scalePxList(in, percent, pxHalf)); fine != half {
					t.Fatalf("%d%%: %s scales to %v as a type metric, want %v", percent, in, fine, half)
				}
				if percent == 100 && got != float64(n) {
					t.Fatalf("100%%: %s scales to %v", in, got)
				}
			}
		}
	}
}

// The same through the declarations of the layer: which properties are box
// metrics, and the lengths that never scale.
func TestScaleLayerDeclarations(t *testing.T) {
	for _, c := range []struct {
		prop, value string
		percent     int
		want        string
	}{
		// Half-pixel products of box metrics: whole pixels, towards zero.
		{"padding", "3px", 150, "4px"},
		{"padding", "12px", 80, "9px"},
		{"padding", "12px 16px 12px 12px", 80, "9px 13px 9px 9px"},
		{"padding-left", "5px", 110, "5px"},
		{"margin", "-4px", 110, "-4px"},
		{"margin", "-3px", 150, "-4px"},
		{"margin-top", "-2px", 80, "-1px"},
		{"margin", "0 -6px 2px 13px", 150, "0 -9px 3px 19px"},
		{"min-height", "13px", 150, "20px"}, // minimum sizes round up
		{"min-width", "45px", 110, "50px"},
		{"min-height", "48px", 80, "39px"},
		{"-gtk-icon-size", "15px", 130, "19px"},
		{"outline-offset", "-3px", 150, "-4px"},
		{"border-spacing", "5px", 90, "4px"},
		{"padding", "8px !important", 110, "9px !important"},
		{"padding", "calc(4px + 3px)", 150, "calc(6px + 4px)"},
		// Hairlines and zero keep their size at every scale.
		{"padding", "1px", 150, "1px"},
		{"padding", "1px", 80, "1px"},
		{"min-height", "1px", 300, "1px"},
		{"margin", "-1px", 150, "-1px"},
		{"margin", "0.5px", 150, "0.5px"},
		{"padding", "0", 150, "0"},
		{"padding", "0px", 80, "0px"},
		{"margin", "-0px", 150, "-0px"},
		{"padding", "0 1px", 130, "0 1px"},
		// Just above a hairline: never below one pixel, never "-0px".
		{"padding", "1.2px", 80, "1px"},
		{"margin", "-1.2px", 80, "-1px"},
		{"padding", "1.5px", 80, "1px"},
		{"padding", "1.5px", 150, "2px"},
		// Very large and unparsable lengths.
		{"min-width", "9999px", 150, "14999px"},
		{"padding", "9999px", 150, "14998px"},
		{"min-width", "100000001px", 150, "150000002px"},
		{"margin", "1e400px", 150, "1e400px"},
		{"padding", "NaNpx", 150, "NaNpx"},
		{"padding", "50%", 150, "50%"},
		{"padding", "0.5em", 150, "0.5em"},
		// Type metrics and corner radii keep half pixels.
		{"font-size", "13px", 150, "19.5px"},
		{"line-height", "17px", 110, "18.5px"},
		{"letter-spacing", "3px", 150, "4.5px"},
		{"border-radius", "7px", 150, "10.5px"},
		{"border-top-left-radius", "7px", 150, "10.5px"},
		{"border-radius", "9999px", 150, "14998.5px"},
	} {
		if got := scaleDeclValue(c.prop, c.value, c.percent); got != c.want {
			t.Errorf("%s: %s at %d%% = %q, want %q", c.prop, c.value, c.percent, got, c.want)
		}
	}
	// Every scalable property is either a type metric or a box metric.
	for prop := range uiScaleFineProps {
		if !uiScaleProps[prop] {
			t.Errorf("%s keeps half pixels but does not scale", prop)
		}
	}
}

// The real stylesheet: at every font size no box metric of the layer has a
// fraction of a pixel, and each is the half pixel of the old layer rounded
// as its property's kind says (down for the paddings and margins, up for
// the minimum sizes). That these are the pixels GTK laid the half-pixel
// layer out at is shown on the real widgets by TestUIScaleLayerKeepsLayout.
func TestScaleLayerRealStylesheetOnWholePixels(t *testing.T) {
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	for _, percent := range model.FontScales {
		if percent == 100 {
			continue
		}
		_, rest, _ := strings.Cut(fontScaleCSS(app, percent), "\n")
		boxes := 0
		for _, d := range scalableDecls(rest) {
			sel, r, _ := strings.Cut(d, "|")
			prop, value, _ := strings.Cut(r, "|")
			if uiScaleFineProps[prop] {
				continue
			}
			for _, tok := range cssPxToken.FindAllString(value, -1) {
				f := pxOf(t, tok)
				if math.Abs(f) > 1 && f != math.Trunc(f) {
					t.Errorf("%d%%: %s { %s: %s } has a fraction of a pixel", percent, sel, prop, value)
				}
				boxes++
			}
		}
		if boxes < 500 {
			t.Fatalf("%d%%: only %d box lengths in the layer", percent, boxes)
		}
	}
	ups, downs := 0, 0 // half pixels rounded up (minimum sizes) and down
	for _, d := range scalableDecls(app) {
		_, r, _ := strings.Cut(d, "|")
		prop, value, _ := strings.Cut(r, "|")
		if uiScaleFineProps[prop] {
			continue
		}
		for _, percent := range model.FontScales {
			half := scalePxList(value, percent, pxHalf)
			whole := scaleDeclValue(prop, value, percent)
			h, w := cssPxToken.FindAllString(half, -1), cssPxToken.FindAllString(whole, -1)
			if len(h) != len(w) {
				t.Fatalf("%d%%: %s: %q against %q", percent, prop, half, whole)
			}
			for i := range h {
				hf, wf := pxOf(t, h[i]), pxOf(t, w[i])
				if math.Abs(hf) <= 1 {
					continue
				}
				want := math.Trunc(hf)
				if prop == "min-width" || prop == "min-height" {
					want = math.Ceil(hf)
				}
				if wf != want {
					t.Errorf("%d%%: %s: %s became %s, want %s", percent, prop, h[i], w[i], fmt.Sprint(want))
				}
				switch {
				case wf > hf:
					ups++
				case wf < hf:
					downs++
				}
			}
		}
	}
	if ups < 50 || downs < 50 {
		t.Errorf("%d half pixels rounded up and %d down in the app CSS", ups, downs)
	}
}
