package gtkui

import (
	"fmt"
	"math"
	"strconv"
	"sync"
)

// pathOp is one absolute drawing command produced by parseSVGPath:
// 'M' (x y), 'L' (x y), 'C' (x1 y1 x2 y2 x y) or 'Z'.
type pathOp struct {
	Op byte
	P  [6]float64
}

// maxPathLen bounds the input of parseSVGPath (icons are a few hundred bytes).
const maxPathLen = 64 << 10

// parseSVGPath converts SVG path data (the "d" attribute) into absolute
// move/line/cubic/close operations. Quadratic curves and elliptical arcs are
// converted to cubic Béziers, so any cairo-like backend can draw the result.
func parseSVGPath(d string) ([]pathOp, error) {
	if len(d) > maxPathLen {
		return nil, fmt.Errorf("svg path too long (%d bytes)", len(d))
	}
	// Cache parsed paths: icon path data is reused across widgets.
	svgPathMu.Lock()
	if cached, ok := svgPathCache.Get(d); ok {
		svgPathMu.Unlock()
		// Return a copy so callers cannot mutate the cached slice.
		ops := make([]pathOp, len(cached))
		copy(ops, cached)
		return ops, nil
	}
	svgPathMu.Unlock()
	p := &pathParser{s: d}
	if err := p.run(); err != nil {
		return nil, err
	}
	// Store a copy in the bounded cache.
	svgPathMu.Lock()
	svgPathCache.Add(d, p.ops, 0)
	svgPathMu.Unlock()
	// Return a copy so callers cannot mutate the cached slice.
	ops := make([]pathOp, len(p.ops))
	copy(ops, p.ops)
	return ops, nil
}

// svgPathCacheMax bounds retained parsed SVG paths.
const svgPathCacheMax = 256

// svgPathCache caches parsed SVG path data with thread-safe LRU eviction.
var (
	svgPathMu    sync.Mutex
	svgPathCache = newLRU[string, []pathOp](svgPathCacheMax, 0)
)

type pathParser struct {
	s   string
	i   int
	ops []pathOp

	x, y     float64 // current point
	sx, sy   float64 // subpath start
	cx, cy   float64 // last control point (for S/T reflection)
	lastKind byte    // 'C' after C/S, 'Q' after Q/T, else 0
}

func (p *pathParser) run() error {
	var cmd byte
	for {
		p.skipSep()
		if p.i >= len(p.s) {
			return nil
		}
		ch := p.s[p.i]
		if isCommand(ch) {
			cmd = ch
			p.i++
		} else if cmd == 0 {
			return fmt.Errorf("svg path: expected command at offset %d", p.i)
		} else if cmd == 'Z' || cmd == 'z' {
			return fmt.Errorf("svg path: unexpected %q after close at offset %d", ch, p.i)
		}
		if err := p.command(cmd); err != nil {
			return err
		}
		// Implicit repeats of moveto are linetos.
		switch cmd {
		case 'M':
			cmd = 'L'
		case 'm':
			cmd = 'l'
		}
	}
}

func isCommand(ch byte) bool {
	switch ch {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v', 'C', 'c', 'S', 's', 'Q', 'q', 'T', 't', 'A', 'a', 'Z', 'z':
		return true
	}
	return false
}

func (p *pathParser) command(cmd byte) error {
	rel := cmd >= 'a'
	ox, oy := 0.0, 0.0
	if rel {
		ox, oy = p.x, p.y
	}
	switch cmd {
	case 'Z', 'z':
		p.emit(pathOp{Op: 'Z'})
		p.x, p.y = p.sx, p.sy
		p.lastKind = 0
		return nil
	case 'M', 'm':
		v, err := p.numbers(2)
		if err != nil {
			return err
		}
		p.x, p.y = ox+v[0], oy+v[1]
		p.sx, p.sy = p.x, p.y
		p.emit(pathOp{Op: 'M', P: [6]float64{p.x, p.y}})
		p.lastKind = 0
	case 'L', 'l':
		v, err := p.numbers(2)
		if err != nil {
			return err
		}
		p.lineTo(ox+v[0], oy+v[1])
	case 'H', 'h':
		v, err := p.numbers(1)
		if err != nil {
			return err
		}
		p.lineTo(ox+v[0], p.y)
	case 'V', 'v':
		v, err := p.numbers(1)
		if err != nil {
			return err
		}
		p.lineTo(p.x, oy+v[0])
	case 'C', 'c':
		v, err := p.numbers(6)
		if err != nil {
			return err
		}
		p.cubic(ox+v[0], oy+v[1], ox+v[2], oy+v[3], ox+v[4], oy+v[5])
	case 'S', 's':
		v, err := p.numbers(4)
		if err != nil {
			return err
		}
		x1, y1 := p.reflect('C')
		p.cubic(x1, y1, ox+v[0], oy+v[1], ox+v[2], oy+v[3])
	case 'Q', 'q':
		v, err := p.numbers(4)
		if err != nil {
			return err
		}
		p.quad(ox+v[0], oy+v[1], ox+v[2], oy+v[3])
	case 'T', 't':
		v, err := p.numbers(2)
		if err != nil {
			return err
		}
		x1, y1 := p.reflect('Q')
		p.quad(x1, y1, ox+v[0], oy+v[1])
	case 'A', 'a':
		return p.arcCmd(ox, oy)
	}
	return nil
}

func (p *pathParser) emit(op pathOp) {
	if len(p.ops) == 0 && op.Op != 'M' {
		// A path must start with a moveto; SVG treats this as an error, we
		// start at the origin like most renderers.
		p.ops = append(p.ops, pathOp{Op: 'M', P: [6]float64{p.x, p.y}})
	}
	p.ops = append(p.ops, op)
}

func (p *pathParser) lineTo(x, y float64) {
	p.emit(pathOp{Op: 'L', P: [6]float64{x, y}})
	p.x, p.y = x, y
	p.lastKind = 0
}

func (p *pathParser) cubic(x1, y1, x2, y2, x, y float64) {
	p.emit(pathOp{Op: 'C', P: [6]float64{x1, y1, x2, y2, x, y}})
	p.cx, p.cy = x2, y2
	p.x, p.y = x, y
	p.lastKind = 'C'
}

// quad draws a quadratic Bézier with control point (qx, qy) as a cubic.
func (p *pathParser) quad(qx, qy, x, y float64) {
	x0, y0 := p.x, p.y
	p.emit(pathOp{Op: 'C', P: [6]float64{
		x0 + 2.0/3*(qx-x0), y0 + 2.0/3*(qy-y0),
		x + 2.0/3*(qx-x), y + 2.0/3*(qy-y),
		x, y,
	}})
	p.cx, p.cy = qx, qy
	p.x, p.y = x, y
	p.lastKind = 'Q'
}

// reflect returns the reflection of the previous control point when the
// previous segment was of the given kind, else the current point.
func (p *pathParser) reflect(kind byte) (float64, float64) {
	if p.lastKind == kind {
		return 2*p.x - p.cx, 2*p.y - p.cy
	}
	return p.x, p.y
}

func (p *pathParser) arcCmd(ox, oy float64) error {
	r, err := p.numbers(3)
	if err != nil {
		return err
	}
	large, err := p.flag()
	if err != nil {
		return err
	}
	sweep, err := p.flag()
	if err != nil {
		return err
	}
	end, err := p.numbers(2)
	if err != nil {
		return err
	}
	x, y := ox+end[0], oy+end[1]
	for _, c := range arcToCubics(p.x, p.y, r[0], r[1], r[2], large, sweep, x, y) {
		p.emit(pathOp{Op: 'C', P: c})
	}
	p.x, p.y = x, y
	p.lastKind = 0
	return nil
}

func (p *pathParser) skipSep() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r', '\f', ',':
			p.i++
		default:
			return
		}
	}
}

func (p *pathParser) numbers(n int) ([]float64, error) {
	out := make([]float64, n)
	for k := range out {
		v, err := p.number()
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// number scans one SVG number: [sign] digits [. digits] [e [sign] digits].
// Numbers may abut ("1.5.5" is 1.5 then .5; "-1-2" is -1 then -2).
func (p *pathParser) number() (float64, error) {
	p.skipSep()
	start := p.i
	if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
		p.i++
	}
	digits := p.digits()
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		digits += p.digits()
	}
	if digits == 0 {
		p.i = start
		return 0, fmt.Errorf("svg path: expected number at offset %d", start)
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		save := p.i
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if p.digits() == 0 {
			p.i = save // not an exponent
		}
	}
	v, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, fmt.Errorf("svg path: bad number %q at offset %d", p.s[start:p.i], start)
	}
	return v, nil
}

func (p *pathParser) digits() int {
	n := 0
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
		n++
	}
	return n
}

// flag scans an arc flag, which is a single '0' or '1' (may abut the next number).
func (p *pathParser) flag() (bool, error) {
	p.skipSep()
	if p.i < len(p.s) {
		switch p.s[p.i] {
		case '0':
			p.i++
			return false, nil
		case '1':
			p.i++
			return true, nil
		}
	}
	return false, fmt.Errorf("svg path: expected arc flag at offset %d", p.i)
}

// arcToCubics approximates the SVG elliptical arc from (x1,y1) to (x2,y2)
// with cubic Béziers (SVG 1.1 implementation notes F.6.5/F.6.6), one per
// ≤90° segment. Degenerate arcs become a straight line.
func arcToCubics(x1, y1, rx, ry, phiDeg float64, large, sweep bool, x2, y2 float64) [][6]float64 {
	if x1 == x2 && y1 == y2 {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return [][6]float64{{x1, y1, x2, y2, x2, y2}}
	}
	phi := phiDeg * math.Pi / 180
	sinPhi, cosPhi := math.Sincos(phi)

	dx, dy := (x1-x2)/2, (y1-y2)/2
	x1p := cosPhi*dx + sinPhi*dy
	y1p := -sinPhi*dx + cosPhi*dy

	// Scale radii up if they cannot span the endpoints.
	if lambda := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry); lambda > 1 {
		s := math.Sqrt(lambda)
		rx, ry = rx*s, ry*s
	}

	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	coef := 0.0
	if den != 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if large == sweep {
		coef = -coef
	}
	cxp, cyp := coef*rx*y1p/ry, -coef*ry*x1p/rx
	cx := cosPhi*cxp - sinPhi*cyp + (x1+x2)/2
	cy := sinPhi*cxp + cosPhi*cyp + (y1+y2)/2

	theta1 := vecAngle(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	delta := vecAngle((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}

	n := int(math.Ceil(math.Abs(delta)/(math.Pi/2) - 1e-9))
	if n < 1 {
		n = 1
	}
	step := delta / float64(n)
	alpha := 4.0 / 3 * math.Tan(step/4)

	// point maps a unit-circle point to the ellipse in user space.
	point := func(ux, uy float64) (float64, float64) {
		ex, ey := rx*ux, ry*uy
		return cosPhi*ex - sinPhi*ey + cx, sinPhi*ex + cosPhi*ey + cy
	}
	out := make([][6]float64, 0, n)
	t := theta1
	for k := 0; k < n; k++ {
		s1, c1 := math.Sincos(t)
		s2, c2 := math.Sincos(t + step)
		ax, ay := point(c1-alpha*s1, s1+alpha*c1)
		bx, by := point(c2+alpha*s2, s2-alpha*c2)
		ex, ey := point(c2, s2)
		if k == n-1 {
			ex, ey = x2, y2 // land exactly on the endpoint
		}
		out = append(out, [6]float64{ax, ay, bx, by, ex, ey})
		t += step
	}
	return out
}

// vecAngle is the signed angle from vector u to vector v.
func vecAngle(ux, uy, vx, vy float64) float64 {
	return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
}
