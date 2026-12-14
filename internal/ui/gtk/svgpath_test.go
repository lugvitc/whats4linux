package gtkui

import (
	"math"
	"strings"
	"testing"
)

const svgEps = 1e-6

func svgNear(a, b float64) bool { return math.Abs(a-b) < svgEps }

func opsString(ops []pathOp) string {
	var b strings.Builder
	for _, op := range ops {
		b.WriteByte(op.Op)
	}
	return b.String()
}

func mustParsePath(t *testing.T, d string) []pathOp {
	t.Helper()
	ops, err := parseSVGPath(d)
	if err != nil {
		t.Fatalf("parseSVGPath(%q): %v", d, err)
	}
	return ops
}

func wantPoint(t *testing.T, op pathOp, idx int, x, y float64) {
	t.Helper()
	if !svgNear(op.P[idx], x) || !svgNear(op.P[idx+1], y) {
		t.Fatalf("%c point %d = (%v, %v), want (%v, %v)", op.Op, idx/2, op.P[idx], op.P[idx+1], x, y)
	}
}

func TestParseSVGPathAbsoluteAndRelative(t *testing.T) {
	ops := mustParsePath(t, "M1 2 L3 4 l1 1 H10 h-2 V0 v5 Z")
	if got := opsString(ops); got != "MLLLLLLZ" {
		t.Fatalf("ops = %s", got)
	}
	wantPoint(t, ops[0], 0, 1, 2)
	wantPoint(t, ops[1], 0, 3, 4)
	wantPoint(t, ops[2], 0, 4, 5)
	wantPoint(t, ops[3], 0, 10, 5)
	wantPoint(t, ops[4], 0, 8, 5)
	wantPoint(t, ops[5], 0, 8, 0)
	wantPoint(t, ops[6], 0, 8, 5)
}

func TestParseSVGPathImplicitLinetoAfterMoveto(t *testing.T) {
	ops := mustParsePath(t, "M20 18.69 7.84 6.14 5.27 3.49")
	if got := opsString(ops); got != "MLL" {
		t.Fatalf("ops = %s", got)
	}
	wantPoint(t, ops[2], 0, 5.27, 3.49)

	rel := mustParsePath(t, "m1 1 2 2 3 3")
	wantPoint(t, rel[1], 0, 3, 3)
	wantPoint(t, rel[2], 0, 6, 6)
}

func TestParseSVGPathCompactNumbers(t *testing.T) {
	// "-.66-.662" is two numbers; ".5.5" is 0.5 then 0.5; exponents parse.
	ops := mustParsePath(t, "M0,0l-.66-.662L.5.5L1e1 2E-1")
	wantPoint(t, ops[1], 0, -0.66, -0.662)
	wantPoint(t, ops[2], 0, 0.5, 0.5)
	wantPoint(t, ops[3], 0, 10, 0.2)
}

func TestParseSVGPathExponentWithoutDigitsIsNotConsumed(t *testing.T) {
	// "1e" is not an exponent: 'e' is not a command either, so it is an error.
	if _, err := parseSVGPath("M1e 2"); err == nil {
		t.Fatal("want error for dangling exponent")
	}
}

func TestParseSVGPathCloseResetsCurrentPoint(t *testing.T) {
	ops := mustParsePath(t, "M5 5 L10 10 z l1 1")
	wantPoint(t, ops[3], 0, 6, 6)
}

func TestParseSVGPathCubicAndSmooth(t *testing.T) {
	ops := mustParsePath(t, "M0 0 C1 2 3 4 5 6 S9 10 11 12 s1 1 2 2")
	if got := opsString(ops); got != "MCCC" {
		t.Fatalf("ops = %s", got)
	}
	// First control of S reflects (3,4) about (5,6) → (7,8).
	wantPoint(t, ops[2], 0, 7, 8)
	wantPoint(t, ops[2], 4, 11, 12)
	// Relative s: reflection of (9,10) about (11,12) = (13,14); end (13,14).
	wantPoint(t, ops[3], 0, 13, 14)
	wantPoint(t, ops[3], 2, 12, 13)
	wantPoint(t, ops[3], 4, 13, 14)
}

func TestParseSVGPathSmoothWithoutPreviousCubicUsesCurrentPoint(t *testing.T) {
	ops := mustParsePath(t, "M2 3 S4 5 6 7")
	wantPoint(t, ops[1], 0, 2, 3)
}

func TestParseSVGPathQuadraticConvertedToCubic(t *testing.T) {
	ops := mustParsePath(t, "M0 0 Q3 3 6 0 T12 0 t6 0")
	if got := opsString(ops); got != "MCCC" {
		t.Fatalf("ops = %s", got)
	}
	// Q(0,0)-(3,3)-(6,0) → C (2,2) (4,2) (6,0).
	wantPoint(t, ops[1], 0, 2, 2)
	wantPoint(t, ops[1], 2, 4, 2)
	wantPoint(t, ops[1], 4, 6, 0)
	// T reflects (3,3) about (6,0) → (9,-3) → C (8,-2) (10,-2) (12,0).
	wantPoint(t, ops[2], 0, 8, -2)
	wantPoint(t, ops[2], 2, 10, -2)
	// t reflects (9,-3) about (12,0) → (15,3).
	wantPoint(t, ops[3], 0, 14, 2)
	wantPoint(t, ops[3], 4, 18, 0)
}

func TestParseSVGPathRelativeQuadraticTRepeat(t *testing.T) {
	ops := mustParsePath(t, "M0 0q1 1 2 0 1 0 2 0")
	if got := opsString(ops); got != "MCC" {
		t.Fatalf("ops = %s", got)
	}
	wantPoint(t, ops[2], 4, 4, 0)
}

func TestParseSVGPathArcSemicircle(t *testing.T) {
	// Half circle of radius 1 from (0,0) to (2,0), sweeping through y<0 or y>0.
	for _, tc := range []struct {
		d    string
		midY float64
	}{
		{"M0 0 A1 1 0 0 1 2 0", -1},
		{"M0 0 A1 1 0 0 0 2 0", 1},
	} {
		ops := mustParsePath(t, tc.d)
		if len(ops) != 3 { // M + two 90° cubics
			t.Fatalf("%s: ops = %s", tc.d, opsString(ops))
		}
		wantPoint(t, ops[1], 4, 1, tc.midY)
		wantPoint(t, ops[2], 4, 2, 0)
	}
}

func TestParseSVGPathArcCompactFlags(t *testing.T) {
	// Flags may abut each other and the next number: "a1 1 0 0 1.95 1.31" and "01".
	ops := mustParsePath(t, "M16 3a1 1 0 0 1 .95 1.31M0 0a1 1 0 011 1")
	if ops[len(ops)-1].Op != 'C' {
		t.Fatalf("ops = %s", opsString(ops))
	}
	wantPoint(t, ops[len(ops)-1], 4, 1, 1)
}

func TestParseSVGPathArcRadiiScaledUp(t *testing.T) {
	// Radius 0.1 cannot span 2 units: it is scaled to 1 (a semicircle).
	ops := mustParsePath(t, "M0 0 A0.1 0.1 0 0 1 2 0")
	wantPoint(t, ops[1], 4, 1, -1)
	wantPoint(t, ops[len(ops)-1], 4, 2, 0)
}

func TestParseSVGPathArcEllipseRotated(t *testing.T) {
	ops := mustParsePath(t, "M0 0 A2 1 90 1 1 0 4")
	last := ops[len(ops)-1]
	wantPoint(t, last, 4, 0, 4)
	if len(ops) < 3 {
		t.Fatalf("large arc should need several segments: %s", opsString(ops))
	}
}

func TestParseSVGPathDegenerateArcs(t *testing.T) {
	// Same endpoints: arc omitted.
	if ops := mustParsePath(t, "M1 1 A1 1 0 0 1 1 1"); len(ops) != 1 {
		t.Fatalf("zero-length arc ops = %s", opsString(ops))
	}
	// Zero radius: straight line (as a cubic).
	ops := mustParsePath(t, "M0 0 A0 5 0 0 1 3 4")
	if got := opsString(ops); got != "MC" {
		t.Fatalf("ops = %s", got)
	}
	wantPoint(t, ops[1], 4, 3, 4)
	// Negative radii use their absolute value.
	neg := mustParsePath(t, "M0 0 A-1 -1 0 0 1 2 0")
	wantPoint(t, neg[1], 4, 1, -1)
}

func TestParseSVGPathEmptyAndWhitespace(t *testing.T) {
	for _, d := range []string{"", "   ", " ,\n\t"} {
		ops, err := parseSVGPath(d)
		if err != nil || len(ops) != 0 {
			t.Fatalf("parseSVGPath(%q) = %v, %v", d, ops, err)
		}
	}
}

func TestParseSVGPathLeadingDrawCommandStartsAtOrigin(t *testing.T) {
	ops := mustParsePath(t, "L3 4")
	if got := opsString(ops); got != "ML" {
		t.Fatalf("ops = %s", got)
	}
	wantPoint(t, ops[0], 0, 0, 0)
}

func TestParseSVGPathErrors(t *testing.T) {
	for _, d := range []string{
		"1 2",                 // no command
		"M1",                  // missing coordinate
		"M1 2 L",              // missing numbers
		"M1 2 X3 4",           // unknown command
		"M0 0 A1 1 0 2 1 2 0", // bad flag
		"M0 0 A1 1 0 0",       // truncated arc
		"M0 0 A1 1 0 0 1 2",   // truncated end point
		"M0 0 C1 2 3 4 5",     // truncated cubic
		"M0 0 Z 1 2",          // numbers after close
		"M- 1",                // sign without digits
		"M. 1",                // dot without digits
		"M1e999 0",            // overflow
		"M0 0 Q1 1",           // truncated quad
		"M0 0 S1 1",           // truncated smooth
		"M0 0 T",              // truncated smooth quad
		"M0 0 H",              // truncated H
		"M0 0 V",              // truncated V
		"M0 0 A1",             // truncated radii
		"M0 0 A1 1 0 1",       // missing sweep flag
	} {
		if _, err := parseSVGPath(d); err == nil {
			t.Errorf("parseSVGPath(%q): want error", d)
		}
	}
}

func TestParseSVGPathTooLong(t *testing.T) {
	d := "M0 0" + strings.Repeat(" L1 1", maxPathLen/5+1)
	if _, err := parseSVGPath(d); err == nil {
		t.Fatal("want error for oversized path")
	}
}

func TestIconsParse(t *testing.T) {
	for name, def := range map[string]iconDef{
		"muted": iconMutedBell, "pin": iconPin, "search": iconSearch,
		"newchat": iconNewChat, "menu": iconMenu,
	} {
		ops := mustParsePath(t, def.d)
		if len(ops) < 3 || ops[0].Op != 'M' {
			t.Errorf("%s: ops = %s", name, opsString(ops))
		}
		for _, op := range ops {
			for _, v := range op.P {
				if math.IsNaN(v) || v < -1 || v > def.viewBox+1 {
					t.Errorf("%s: coordinate %v outside viewBox", name, v)
				}
			}
		}
	}
}
