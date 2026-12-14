// Package imaging holds memory-frugal image primitives shared by the UI
// and the backend: a streaming area-average scaler and a JPEG decoder
// that downsamples while decoding (libjpeg DCT scaling), so a 12 MP
// photo shown at bubble size never exists at full resolution in memory.
package imaging

import (
	"image"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// Scale scales the sr part of src into all of dst (premultiplied RGBA).
// Downscaling averages the covered source area (box filter, exact
// integer weights) one source row at a time: besides dst it allocates
// one source row and a few destination rows, whatever the ratio.
// Upscaling (either side smaller than dst) uses bilinear interpolation.
// sr is clipped to src's bounds; an empty sr or dst draws nothing.
func Scale(dst *image.RGBA, src image.Image, sr image.Rectangle) {
	sr = sr.Intersect(src.Bounds())
	dr := dst.Rect
	if sr.Empty() || dr.Empty() {
		return
	}
	sw, sh, dw, dh := sr.Dx(), sr.Dy(), dr.Dx(), dr.Dy()
	switch {
	case sw == dw && sh == dh:
		draw.Draw(dst, dr, src, sr.Min, draw.Src)
	case sw < dw || sh < dh:
		xdraw.ApproxBiLinear.Scale(dst, dr, src, sr, draw.Src, nil)
	default:
		areaScale(dst, src, sr)
	}
}

// areaScale is Scale's downscaling path (sr ≥ dst on both sides).
//
// In "units" a source pixel spans dw (horizontally) and a destination
// pixel sw, so the overlap of source x with destination d is an integer
// and every destination pixel's weights sum to sw×sh exactly. A source
// pixel overlaps at most two destination pixels on each axis.
func areaScale(dst *image.RGBA, src image.Image, sr image.Rectangle) {
	sw, sh := sr.Dx(), sr.Dy()
	dr := dst.Rect
	dw, dh := dr.Dx(), dr.Dy()

	// Horizontal: source x adds w0[x] of itself to destination d0[x] and
	// dw-w0[x] to d0[x]+1.
	d0 := make([]int32, sw)
	w0 := make([]int32, sw)
	for x := range sw {
		start, end := x*dw, (x+1)*dw
		d := start / sw
		boundary := (d + 1) * sw
		d0[x] = int32(d)
		if end <= boundary {
			w0[x] = int32(dw)
		} else {
			w0[x] = int32(boundary - start)
		}
	}

	row := &image.RGBA{Pix: make([]byte, sw*4), Stride: sw * 4}
	hrow := make([]uint32, dw*4) // one source row reduced to dw pixels
	cur := make([]uint64, dw*4)  // destination row d
	next := make([]uint64, dw*4) // destination row d+1 (rows straddling the boundary)
	total := uint64(sw) * uint64(sh)
	half := total / 2

	emit := func(d int, acc []uint64) {
		out := dst.Pix[dst.PixOffset(dr.Min.X, dr.Min.Y+d):]
		for i, v := range acc {
			out[i] = uint8(min((v+half)/total, 255))
		}
	}

	d := 0 // destination row being accumulated in cur
	for y := range sh {
		sy := sr.Min.Y + y
		row.Rect = image.Rect(sr.Min.X, sy, sr.Max.X, sy+1)
		draw.Draw(row, row.Rect, src, image.Pt(sr.Min.X, sy), draw.Src)

		clear(hrow)
		p := row.Pix
		for x := range sw {
			i, w := int(d0[x])*4, uint32(w0[x])
			r, g, b, a := uint32(p[x*4]), uint32(p[x*4+1]), uint32(p[x*4+2]), uint32(p[x*4+3])
			hrow[i] += r * w
			hrow[i+1] += g * w
			hrow[i+2] += b * w
			hrow[i+3] += a * w
			if rest := uint32(dw) - w; rest > 0 {
				hrow[i+4] += r * rest
				hrow[i+5] += g * rest
				hrow[i+6] += b * rest
				hrow[i+7] += a * rest
			}
		}

		start, end := y*dh, (y+1)*dh
		boundary := (d + 1) * sh
		if end <= boundary {
			wy := uint64(dh)
			for i, v := range hrow {
				cur[i] += uint64(v) * wy
			}
		} else {
			wa, wb := uint64(boundary-start), uint64(end-boundary)
			for i, v := range hrow {
				cur[i] += uint64(v) * wa
				next[i] += uint64(v) * wb
			}
		}
		if end >= boundary {
			emit(d, cur)
			d++
			cur, next = next, cur
			clear(next)
		}
	}
}
