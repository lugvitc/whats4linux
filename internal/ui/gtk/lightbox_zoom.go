package gtkui

import "math"

// Lightbox zoom and pan geometry (pure). The picture is laid out at its
// fitted size (fitSize: contained in 92 % of the viewport, never
// upscaled, React max-w-[92vw] max-h-[92vh]) times zoomState.Scale. A
// side smaller than the viewport is centred; a larger one scrolls by
// OffX/OffY, kept inside the content.

const (
	minZoom   = 1.0  // fit
	maxZoom   = 4.0  // WhatsApp Web's largest step
	clickZoom = 1.5  // React: a click toggles scale-150
	zoomStep  = 1.25 // one key press or wheel notch

	fitFraction = 0.92 // React max-w-[92vw] / max-h-[92vh]

	// maxLightboxDecode bounds the decoded side of a full picture.
	maxLightboxDecode = 4096
)

// zoomState is the zoom of the shown picture.
type zoomState struct {
	Scale      float64 // 1 = fit to the viewport
	OffX, OffY float64 // scroll offsets in content pixels
}

// fitZoom is the unzoomed state.
func fitZoom() zoomState { return zoomState{Scale: minZoom} }

// Zoomed reports whether the picture is larger than its fitted size.
func (z zoomState) Zoomed() bool { return z.norm().Scale > minZoom+1e-9 }

// norm repairs an invalid scale (zero value, NaN, out of range).
func (z zoomState) norm() zoomState {
	if !finite(z.Scale) || z.Scale < minZoom {
		z.Scale = minZoom
	}
	z.Scale = min(z.Scale, maxZoom)
	if !finite(z.OffX) {
		z.OffX = 0
	}
	if !finite(z.OffY) {
		z.OffY = 0
	}
	return z
}

// clamped keeps the offsets inside the content for viewport (vw,vh) and
// fitted image (iw,ih).
func (z zoomState) clamped(vw, vh, iw, ih float64) zoomState {
	z = z.norm()
	z.OffX = clampOffset(z.OffX, iw*z.Scale, vw)
	z.OffY = clampOffset(z.OffY, ih*z.Scale, vh)
	return z
}

// ZoomAt changes the scale by factor (clamped to minZoom..maxZoom) keeping
// the content point under (px,py) fixed (unless the content edge stops
// it); it returns the new state for viewport (vw,vh) and fitted image
// (iw,ih). Invalid input leaves the scale as it was.
func (z zoomState) ZoomAt(factor, px, py, vw, vh, iw, ih float64) zoomState {
	z = z.norm()
	if !finite(factor) || factor <= 0 || !finite(px, py, vw, vh, iw, ih) || iw <= 0 || ih <= 0 {
		return z.clamped(vw, vh, iw, ih)
	}
	s := clampFloat(z.Scale*factor, minZoom, maxZoom)
	// The content point under the pointer, in fitted-image units.
	cx := (px - zoomPad(iw*z.Scale, vw) + z.OffX) / z.Scale
	cy := (py - zoomPad(ih*z.Scale, vh) + z.OffY) / z.Scale
	n := zoomState{Scale: s}
	n.OffX = cx*s - px + zoomPad(iw*s, vw)
	n.OffY = cy*s - py + zoomPad(ih*s, vh)
	return n.clamped(vw, vh, iw, ih)
}

// Toggle switches between fit and clickZoom at (px,py) (React's click on
// the picture).
func (z zoomState) Toggle(px, py, vw, vh, iw, ih float64) zoomState {
	if z.Zoomed() {
		return fitZoom()
	}
	return z.ZoomAt(clickZoom/z.norm().Scale, px, py, vw, vh, iw, ih)
}

// Pan moves the content by (dx,dy) (a drag to the right shows more of
// the left side), clamped to the content; nothing moves at fit.
func (z zoomState) Pan(dx, dy, vw, vh, iw, ih float64) zoomState {
	z = z.norm()
	if finite(dx) {
		z.OffX -= dx
	}
	if finite(dy) {
		z.OffY -= dy
	}
	return z.clamped(vw, vh, iw, ih)
}

// imageRect is where the zoomed picture lies in viewport coordinates.
func (z zoomState) imageRect(vw, vh, iw, ih float64) (x, y, w, h float64) {
	z = z.norm()
	w, h = iw*z.Scale, ih*z.Scale
	return zoomPad(w, vw) - z.OffX, zoomPad(h, vh) - z.OffY, w, h
}

// hitImage reports whether viewport point (px,py) is on the picture (a
// click there zooms; elsewhere it is the backdrop and closes).
func (z zoomState) hitImage(px, py, vw, vh, iw, ih float64) bool {
	x, y, w, h := z.imageRect(vw, vh, iw, ih)
	return w > 0 && h > 0 && px >= x && px < x+w && py >= y && py < y+h
}

// fitSize is the picture's size at fit: contained in 92 % of the
// viewport, never upscaled; (0,0) for an unknown image or viewport.
func fitSize(iw, ih, vw, vh int) (int, int) {
	if iw <= 0 || ih <= 0 || vw <= 0 || vh <= 0 {
		return 0, 0
	}
	s := math.Min(1, math.Min(float64(vw)*fitFraction/float64(iw), float64(vh)*fitFraction/float64(ih)))
	return max(1, int(math.Round(float64(iw)*s))), max(1, int(math.Round(float64(ih)*s)))
}

// lightboxDecodeBox is the device-pixel box a full picture is decoded
// into for a viewport of vw×vh logical pixels at scale and zoom (clamped
// to minZoom..maxZoom): what the view shows now, at most maxLightboxDecode
// a side (decodes never upscale). The picture is decoded again
// (maybeRedecode) once a zoom in rests, and at the shown size again a
// while after zooming back out, so a 12 MP photo is held at full
// resolution only while zoomed.
func lightboxDecodeBox(vw, vh, scale int, zoom float64) (int, int) {
	scale = max(scale, 1)
	if !finite(zoom) {
		zoom = minZoom
	}
	zoom = clampFloat(zoom, minZoom, maxZoom)
	side := func(v int) int {
		if v <= 0 {
			return maxLightboxDecode
		}
		return min(int(math.Ceil(float64(v*scale)*zoom)), maxLightboxDecode)
	}
	return side(vw), side(vh)
}

// wheelFactor is the zoom factor of a scroll by dy (negative: away from
// the user, zoom in); smooth-scroll deltas zoom proportionally.
func wheelFactor(dy float64) float64 {
	if !finite(dy) {
		return 1
	}
	return math.Pow(zoomStep, -clampFloat(dy, -4, 4))
}

// zoomPad is the centring margin of content side c in viewport side v.
func zoomPad(c, v float64) float64 { return math.Max(0, (v-c)/2) }

// clampOffset keeps a scroll offset inside content c in viewport v.
func clampOffset(off, c, v float64) float64 {
	if !finite(off) {
		return 0
	}
	return clampFloat(off, 0, math.Max(0, c-v))
}

func clampFloat(v, lo, hi float64) float64 { return math.Max(lo, math.Min(v, hi)) }

// finite reports whether every value is a finite number.
func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
