package gtkui

import (
	"math"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func fnear(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// contentAt is the fitted-image point under viewport point (px,py).
func contentAt(z zoomState, px, py, vw, vh, iw, ih float64) (float64, float64) {
	x, y, _, _ := z.imageRect(vw, vh, iw, ih)
	return (px - x) / z.Scale, (py - y) / z.Scale
}

func TestZoomAt(t *testing.T) {
	const vw, vh, iw, ih = 1000, 800, 920, 600 // fitted landscape picture
	z := fitZoom()

	// Anchor stays put away from the edges.
	px, py := 600.0, 450.0
	cx, cy := contentAt(z, px, py, vw, vh, iw, ih)
	z2 := z.ZoomAt(2, px, py, vw, vh, iw, ih)
	if !fnear(z2.Scale, 2) {
		t.Fatalf("scale %v", z2.Scale)
	}
	if gx, gy := contentAt(z2, px, py, vw, vh, iw, ih); !fnear(gx, cx) || !fnear(gy, cy) {
		t.Fatalf("anchor moved: (%v,%v) → (%v,%v)", cx, cy, gx, gy)
	}
	// Zooming again keeps the anchor too.
	z3 := z2.ZoomAt(1.5, px, py, vw, vh, iw, ih)
	if gx, gy := contentAt(z3, px, py, vw, vh, iw, ih); !fnear(gx, cx) || !fnear(gy, cy) || !fnear(z3.Scale, 3) {
		t.Fatalf("second zoom: scale %v anchor (%v,%v)", z3.Scale, gx, gy)
	}

	// Clamped to 1..4.
	if z4 := z3.ZoomAt(100, px, py, vw, vh, iw, ih); !fnear(z4.Scale, maxZoom) {
		t.Fatalf("max clamp %v", z4.Scale)
	}
	if z5 := z3.ZoomAt(0.001, px, py, vw, vh, iw, ih); !fnear(z5.Scale, minZoom) || z5.OffX != 0 || z5.OffY != 0 {
		t.Fatalf("min clamp %+v", z5)
	}

	// At an edge the offset is clamped (the corner pixel cannot move inward).
	corner := z.ZoomAt(2, 0, 0, vw, vh, iw, ih)
	if corner.OffX != 0 || corner.OffY != 0 {
		t.Fatalf("top-left zoom offsets %+v", corner)
	}
	far := z.ZoomAt(4, vw, vh, vw, vh, iw, ih)
	if !fnear(far.OffX, iw*4-vw) || !fnear(far.OffY, ih*4-vh) {
		t.Fatalf("bottom-right zoom offsets %+v", far)
	}

	// Invalid input keeps the scale.
	for _, bad := range []zoomState{
		z2.ZoomAt(math.NaN(), px, py, vw, vh, iw, ih),
		z2.ZoomAt(-1, px, py, vw, vh, iw, ih),
		z2.ZoomAt(0, px, py, vw, vh, iw, ih),
		z2.ZoomAt(math.Inf(1), px, py, vw, vh, iw, ih),
		z2.ZoomAt(2, math.NaN(), py, vw, vh, iw, ih),
		z2.ZoomAt(2, px, py, vw, vh, 0, ih),
	} {
		if !fnear(bad.Scale, z2.Scale) {
			t.Fatalf("invalid input changed the scale: %+v", bad)
		}
	}

	// A zero/garbage state behaves as fit.
	if g := (zoomState{Scale: math.NaN(), OffX: math.Inf(1), OffY: math.NaN()}).ZoomAt(1, px, py, vw, vh, iw, ih); !fnear(g.Scale, 1) || g.OffX != 0 || g.OffY != 0 {
		t.Fatalf("garbage state %+v", g)
	}
	if g := (zoomState{Scale: 9}).norm(); g.Scale != maxZoom {
		t.Fatalf("over-range scale %v", g.Scale)
	}

	// A picture narrower than the viewport stays centred while zoomed.
	small := fitZoom().ZoomAt(1.5, 500, 400, vw, vh, 300, 200)
	if small.OffX != 0 || small.OffY != 0 {
		t.Fatalf("small picture offsets %+v", small)
	}
	if x, y, w, h := small.imageRect(vw, vh, 300, 200); !fnear(x, (vw-450)/2) || !fnear(y, (vh-300)/2) || !fnear(w, 450) || !fnear(h, 300) {
		t.Fatalf("small rect %v %v %v %v", x, y, w, h)
	}
}

func TestToggle(t *testing.T) {
	const vw, vh, iw, ih = 1000, 800, 920, 600
	z := fitZoom().Toggle(500, 400, vw, vh, iw, ih)
	if !fnear(z.Scale, clickZoom) || !z.Zoomed() {
		t.Fatalf("toggle in: %+v", z)
	}
	// The clicked point stays under the pointer.
	cx, cy := contentAt(fitZoom(), 500, 400, vw, vh, iw, ih)
	if gx, gy := contentAt(z, 500, 400, vw, vh, iw, ih); !fnear(gx, cx) || !fnear(gy, cy) {
		t.Fatalf("toggle anchor (%v,%v) want (%v,%v)", gx, gy, cx, cy)
	}
	if back := z.Toggle(10, 10, vw, vh, iw, ih); back != fitZoom() || back.Zoomed() {
		t.Fatalf("toggle out: %+v", back)
	}
	// From any zoom (e.g. 3×) a click returns to fit.
	if back := (zoomState{Scale: 3, OffX: 50}).Toggle(1, 1, vw, vh, iw, ih); back != fitZoom() {
		t.Fatalf("toggle from 3×: %+v", back)
	}
	// The zero value toggles in.
	if in := (zoomState{}).Toggle(500, 400, vw, vh, iw, ih); !fnear(in.Scale, clickZoom) {
		t.Fatalf("zero toggle %+v", in)
	}
}

func TestPan(t *testing.T) {
	const vw, vh, iw, ih = 1000, 800, 920, 600
	// No pan at fit.
	if p := fitZoom().Pan(-100, -100, vw, vh, iw, ih); p != fitZoom() {
		t.Fatalf("pan at fit: %+v", p)
	}
	z := zoomState{Scale: 2, OffX: 400, OffY: 200}
	p := z.Pan(-50, 30, vw, vh, iw, ih) // drag left and down
	if !fnear(p.OffX, 450) || !fnear(p.OffY, 170) {
		t.Fatalf("pan %+v", p)
	}
	// Clamped to the content.
	p = z.Pan(10000, 10000, vw, vh, iw, ih)
	if p.OffX != 0 || p.OffY != 0 {
		t.Fatalf("pan clamp low %+v", p)
	}
	p = z.Pan(-10000, -10000, vw, vh, iw, ih)
	if !fnear(p.OffX, iw*2-vw) || !fnear(p.OffY, ih*2-vh) {
		t.Fatalf("pan clamp high %+v", p)
	}
	// NaN deltas are ignored.
	if p := z.Pan(math.NaN(), math.Inf(-1), vw, vh, iw, ih); !fnear(p.OffX, 400) || !fnear(p.OffY, 200) {
		t.Fatalf("NaN pan %+v", p)
	}
	// Only the overflowing axis pans.
	wide := zoomState{Scale: 2}.Pan(-100, -100, vw, vh, 920, 300) // 600 high < 800
	if !fnear(wide.OffX, 100) || wide.OffY != 0 {
		t.Fatalf("one-axis pan %+v", wide)
	}
}

func TestHitImage(t *testing.T) {
	const vw, vh, iw, ih = 1000, 800, 500, 400
	z := fitZoom()
	if !z.hitImage(500, 400, vw, vh, iw, ih) {
		t.Fatal("centre misses")
	}
	if z.hitImage(100, 400, vw, vh, iw, ih) || z.hitImage(500, 50, vw, vh, iw, ih) {
		t.Fatal("backdrop hits")
	}
	if z.hitImage(500, 400, vw, vh, 0, 0) {
		t.Fatal("empty picture hits")
	}
	// Zoomed past the viewport: everything is picture.
	big := zoomState{Scale: 4, OffX: 100, OffY: 100}.clamped(vw, vh, iw, ih)
	if !big.hitImage(1, 1, vw, vh, iw, ih) || !big.hitImage(999, 799, vw, vh, iw, ih) {
		t.Fatal("zoomed picture misses")
	}
}

func TestFitSize(t *testing.T) {
	for _, c := range []struct {
		name           string
		iw, ih, vw, vh int
		wantW, wantH   int
	}{
		{"landscape", 4000, 3000, 1000, 800, 920, 690},
		{"portrait", 1080, 1920, 1000, 800, 414, 736},
		{"tiny never upscaled", 8, 8, 1000, 800, 8, 8},
		{"exact fit", 920, 736, 1000, 800, 920, 736},
		{"extreme panorama", 100000, 10, 1000, 800, 920, 1},
		{"zero image", 0, 100, 1000, 800, 0, 0},
		{"negative image", 100, -1, 1000, 800, 0, 0},
		{"zero viewport", 100, 100, 0, 800, 0, 0},
		{"negative viewport", 100, 100, 1000, -5, 0, 0},
	} {
		w, h := fitSize(c.iw, c.ih, c.vw, c.vh)
		if w != c.wantW || h != c.wantH {
			t.Errorf("%s: %d×%d want %d×%d", c.name, w, h, c.wantW, c.wantH)
		}
	}
}

// The full picture is decoded for what the viewport shows at the current
// zoom (not for the largest zoom up front): fit size first, more when
// zoomed in, at most maxLightboxDecode a side.
func TestLightboxDecodeBox(t *testing.T) {
	if w, h := lightboxDecodeBox(800, 600, 1, minZoom); w != 800 || h != 600 {
		t.Fatalf("fit 1×: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(1280, 800, 2, minZoom); w != 2560 || h != 1600 {
		t.Fatalf("fit at scale 2: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(800, 600, 1, 2.5); w != 2000 || h != 1500 {
		t.Fatalf("zoom 2.5: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(800, 600, 1, 99); w != 3200 || h != 2400 {
		t.Fatalf("zoom clamped to maxZoom: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(800, 600, 1, math.NaN()); w != 800 || h != 600 {
		t.Fatalf("NaN zoom: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(1920, 1080, 2, maxZoom); w != maxLightboxDecode || h != maxLightboxDecode {
		t.Fatalf("capped: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(0, -1, 0, minZoom); w != maxLightboxDecode || h != maxLightboxDecode {
		t.Fatalf("unknown viewport: %d×%d", w, h)
	}
	if w, h := lightboxDecodeBox(100, 50, 0, maxZoom); w != 400 || h != 200 {
		t.Fatalf("scale 0 → 1: %d×%d", w, h)
	}
}

func TestWheelFactor(t *testing.T) {
	if f := wheelFactor(-1); !fnear(f, zoomStep) {
		t.Fatalf("notch in %v", f)
	}
	if f := wheelFactor(1); !fnear(f, 1/zoomStep) {
		t.Fatalf("notch out %v", f)
	}
	if f := wheelFactor(0); !fnear(f, 1) {
		t.Fatalf("zero %v", f)
	}
	if f := wheelFactor(-1000); !fnear(f, math.Pow(zoomStep, 4)) {
		t.Fatalf("clamped %v", f)
	}
	if f := wheelFactor(math.NaN()); f != 1 {
		t.Fatalf("NaN %v", f)
	}
}

func TestClampOffset(t *testing.T) {
	if v := clampOffset(math.NaN(), 100, 50); v != 0 {
		t.Fatal(v)
	}
	if v := clampOffset(70, 100, 50); v != 50 {
		t.Fatal(v)
	}
	if v := clampOffset(-3, 100, 50); v != 0 {
		t.Fatal(v)
	}
	if v := clampOffset(10, 40, 50); v != 0 {
		t.Fatal(v)
	}
}

func TestLightboxNaturalSize(t *testing.T) {
	img := func(w, h int) model.Message {
		return model.Message{Kind: model.KindImage, Media: &model.Media{Width: w, Height: h}}
	}
	tex := func(w, h int) *cachedTexture { return &cachedTexture{W: w, H: h} }
	for _, c := range []struct {
		name         string
		msg          model.Message
		tex          *cachedTexture
		full         bool
		wantW, wantH int
	}{
		{"media dims, no texture", img(640, 360), nil, false, 640, 360},
		{"no media", model.Message{}, nil, false, 0, 0},
		{"media dims win over the thumbnail", img(640, 360), tex(96, 54), false, 640, 360},
		{"EXIF-rotated full picture", img(640, 360), tex(360, 640), true, 360, 640},
		{"square media never swaps", img(500, 500), tex(300, 400), true, 500, 500},
		{"unknown dims: full texture", img(0, 0), tex(800, 600), true, 800, 600},
		{"unknown dims: thumbnail aspect, largest size", img(0, 0), tex(96, 48), false, maxLightboxDecode, maxLightboxDecode / 2},
		{"empty texture", img(0, 0), tex(0, 0), true, 0, 0},
	} {
		lb := &lightbox{msg: c.msg, tex: c.tex, full: c.full}
		if w, h := lb.naturalSize(); w != c.wantW || h != c.wantH {
			t.Errorf("%s: %d×%d want %d×%d", c.name, w, h, c.wantW, c.wantH)
		}
	}
}
