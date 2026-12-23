package gtkui

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// scrollCSS is css/base-scroll.css without its comments.
func scrollCSS(t *testing.T) string {
	t.Helper()
	return stripCSSComments(cssText(t, "base-scroll.css"))
}

// The UI-scale layer scales the thumb's thickness and leaves the scroll
// bar's least length alone: a scrolled window is never shorter than it,
// and the composer, the window's minimum size and short popover lists are
// built on GTK's 46 px (40 px of thumb, 3 px of border at each end).
func TestScrollbarLengthNotScaled(t *testing.T) {
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	css := scrollCSS(t)
	for sel, want := range map[string][]string{
		"scrollbar slider":            {"border: 3px solid transparent;"},
		"scrollbar.vertical slider":   {"min-width: 6px;", "min-height: calc(40 * 1px);"},
		"scrollbar.horizontal slider": {"min-width: calc(40 * 1px);", "min-height: 6px;"},
	} {
		body := cssRuleBody(t, css, sel)
		for _, d := range want {
			if !strings.Contains(body, d) {
				t.Errorf("%s lacks %q: %s", sel, d, strings.Join(strings.Fields(body), " "))
			}
		}
	}
	for _, percent := range model.FontScales {
		if percent == 100 {
			continue
		}
		layer := fontScaleCSS(app, percent)
		thick, _ := scalePx("6px", percent)
		for _, rule := range []string{
			"scrollbar.vertical slider { min-width: " + thick + "; min-height: calc(40 * 1px); }",
			"scrollbar.horizontal slider { min-width: calc(40 * 1px); min-height: " + thick + "; }",
		} {
			if !strings.Contains(layer, rule+"\n") {
				t.Errorf("%d%%: the layer lacks %q", percent, rule)
			}
		}
	}
}

// The scroll bar never animates on its own: short transitions between
// its states only (an endless animation would keep the app drawing).
func TestScrollbarCSSDoesNotAnimate(t *testing.T) {
	css := scrollCSS(t)
	for _, bad := range []string{"animation", "@keyframes", "infinite"} {
		if strings.Contains(css, bad) {
			t.Errorf("base-scroll.css has %q", bad)
		}
	}
	for _, r := range cssRules(css) {
		for _, d := range splitCSSTop(r.body, ';') {
			name, value, _ := strings.Cut(d, ":")
			if strings.TrimSpace(name) != "transition" || strings.TrimSpace(value) == "none" {
				continue
			}
			for _, part := range splitCSSTop(value, ',') {
				if f := strings.Fields(part); len(f) != 3 || f[1] != "120ms" {
					t.Errorf("%s: transition %q, want motionFast (120ms) per property", r.selector, strings.TrimSpace(part))
				}
			}
		}
	}
}
