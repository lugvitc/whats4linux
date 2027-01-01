package gtkui

import (
	"slices"
	"strings"
	"testing"
)

// TestDatePillContrast: the dark date pill was #1d1f1f on the #161717
// wallpaper (1.08:1), so only its text could be seen. In both themes the
// pill is solid, or the wallpaper's doodles run through the date, and its
// text is readable; in the dark one it also stands out from the wallpaper
// (the light one is white with a shadow).
func TestDatePillContrast(t *testing.T) {
	rules := themedRules("chat.css", readCSS(t, "css/chat.css"))
	base := readCSS(t, "css/base.css")
	hex := func(c string) string {
		name, ok := strings.CutPrefix(c, "@")
		if !ok {
			return c
		}
		_, v, _ := strings.Cut(base, "@define-color "+name+" ")
		v, _, _ = strings.Cut(v, ";")
		return v
	}
	for _, tc := range []struct {
		sel  string
		dark bool
	}{{".date-pill", false}, {".dark .date-pill", true}} {
		i := slices.IndexFunc(rules, func(r themedRule) bool { return slices.Equal(r.sels, []string{tc.sel}) })
		if i < 0 {
			t.Fatalf("no rule %q in chat.css", tc.sel)
		}
		bg, fg := hex(rules[i].decl["background-color"]), hex(rules[i].decl["color"])
		if len(bg) != len("#rrggbb") || bg[0] != '#' {
			t.Errorf("%s: background %q is not a solid #rrggbb", tc.sel, bg)
		}
		if c := themeSelContrast(fg, bg, tc.dark); c < 4.5 {
			t.Errorf("%s: text %s on %s has contrast %.2f:1, want 4.5:1", tc.sel, fg, bg, c)
		}
		if c := themeSelContrast(bg, hex("@wallpaper_dark"), true); tc.dark && c < 1.2 {
			t.Errorf("%s: %s on the wallpaper has contrast %.2f:1, want 1.2:1", tc.sel, bg, c)
		}
	}
}
