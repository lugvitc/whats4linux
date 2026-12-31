package gtkui

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type pillRGBA struct{ r, g, b, a float64 }

var pillDefineColor = regexp.MustCompile(`@define-color\s+([A-Za-z0-9_]+)\s+([^;]+);`)

func pillDefinitions(css string) map[string]string {
	defs := map[string]string{}
	for _, m := range pillDefineColor.FindAllStringSubmatch(css, -1) {
		defs[m[1]] = strings.TrimSpace(m[2])
	}
	return defs
}

func pillColor(t *testing.T, value string, defs map[string]string) pillRGBA {
	t.Helper()
	value = strings.TrimSpace(value)
	if name, ok := strings.CutPrefix(value, "@"); ok {
		v, ok := defs[name]
		if !ok {
			t.Fatalf("undefined colour @%s", name)
		}
		return pillColor(t, v, defs)
	}
	if value, ok := strings.CutPrefix(value, "#"); ok {
		if len(value) == 3 {
			value = string([]byte{value[0], value[0], value[1], value[1], value[2], value[2]})
		}
		if len(value) != 6 {
			t.Fatalf("colour %q is not #rrggbb", value)
		}
		n, err := strconv.ParseUint(value, 16, 32)
		if err != nil {
			t.Fatalf("colour #%s: %v", value, err)
		}
		return pillRGBA{float64(n>>16) / 255, float64(n>>8&0xff) / 255, float64(n&0xff) / 255, 1}
	}
	if strings.HasPrefix(value, "rgb(") || strings.HasPrefix(value, "rgba(") {
		inner := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(value, "rgba("), "rgb("), ")")
		parts := strings.Split(inner, ",")
		if len(parts) != 3 && len(parts) != 4 {
			t.Fatalf("colour %q: %d components", value, len(parts))
		}
		var c [4]float64
		c[3] = 1
		for i, p := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil {
				t.Fatalf("colour %q: %v", value, err)
			}
			if i < 3 {
				f /= 255
			}
			c[i] = f
		}
		return pillRGBA{c[0], c[1], c[2], c[3]}
	}
	t.Fatalf("unsupported CSS colour %q", value)
	return pillRGBA{}
}

func pillOver(fg, bg pillRGBA) pillRGBA {
	return pillRGBA{
		fg.r*fg.a + bg.r*(1-fg.a),
		fg.g*fg.a + bg.g*(1-fg.a),
		fg.b*fg.a + bg.b*(1-fg.a),
		1,
	}
}

func pillLuminance(c pillRGBA) float64 {
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.r) + 0.7152*lin(c.g) + 0.0722*lin(c.b)
}

func pillContrast(a, b pillRGBA) float64 {
	la, lb := pillLuminance(a), pillLuminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

// TestDarkDatePillContrast: the dark date pill over the dark wallpaper was
// once #1d1f1f, only 1.08:1 against the #161717 wallpaper, so the pill
// disappeared. Keep the pill visibly separate from the wallpaper and its
// text readable, leaving the light pill untouched.
func TestDarkDatePillContrast(t *testing.T) {
	defs := pillDefinitions(readCSS(t, "css/base.css"))
	rules := themedRules("chat.css", readCSS(t, "css/chat.css"))
	rule := func(sel string) themedRule {
		t.Helper()
		for _, r := range rules {
			if len(r.sels) == 1 && r.sels[0] == sel {
				return r
			}
		}
		t.Fatalf("no rule %q in chat.css", sel)
		return themedRule{}
	}
	light := rule(".date-pill")
	if light.decl["background-color"] != "@recv_bg" || light.decl["color"] != "#54656f" {
		t.Errorf("light date pill changed: background %q, color %q", light.decl["background-color"], light.decl["color"])
	}
	dark := rule(".dark .date-pill")
	wallpaper := pillColor(t, "@wallpaper_dark", defs)
	pill := pillOver(pillColor(t, dark.decl["background-color"], defs), wallpaper)
	if c := pillContrast(pill, wallpaper); c < 1.2 {
		t.Errorf("dark date pill %s on wallpaper %s: contrast %.2f:1, want >= 1.2:1",
			dark.decl["background-color"], defs["wallpaper_dark"], c)
	}
	text := pillColor(t, dark.decl["color"], defs)
	if c := pillContrast(text, pill); c < 4.5 {
		t.Errorf("dark date pill text %s on %s: contrast %.2f:1, want >= 4.5:1",
			dark.decl["color"], dark.decl["background-color"], c)
	}
}
