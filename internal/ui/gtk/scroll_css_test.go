package gtkui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// scrollCSS is css/base-scroll.css without its comments.
func scrollCSS(t *testing.T) string {
	t.Helper()
	return stripCSSComments(cssText(t, "base-scroll.css"))
}

// Every end of every scrolled window is cleared, and the message list
// has the same glow at its top as at its bottom.
func TestOvershootCSS(t *testing.T) {
	body := strings.Join(strings.Fields(cssRuleBody(t, scrollCSS(t), ".main-window scrolledwindow > overshoot")), " ")
	for _, d := range []string{"background: none;", "border: none;", "box-shadow: none;"} {
		if !strings.Contains(body, d) {
			t.Errorf("the overshoot rule lacks %q: %s", d, body)
		}
	}
	chat := cssText(t, "chat.css")
	for _, sel := range []string{"scrolledwindow.chat-scroll > overshoot.%s", ".dark scrolledwindow.chat-scroll > overshoot.%s"} {
		top := strings.Join(strings.Fields(cssRuleBody(t, chat, fmt.Sprintf(sel, "top"))), " ")
		bottom := strings.Join(strings.Fields(cssRuleBody(t, chat, fmt.Sprintf(sel, "bottom"))), " ")
		if top != strings.ReplaceAll(bottom, "bottom", "top") {
			t.Errorf("%s: the top glow %q is not the bottom glow %q mirrored", sel, top, bottom)
		}
	}
}

func TestScrollbarTroughCSS(t *testing.T) {
	resets := map[string]string{
		".main-window scrollbar":                     "",
		".main-window scrollbar > range":             "",
		".main-window scrollbar > range > trough":    "",
	}
	for _, r := range cssRules(scrollCSS(t)) {
		for _, selector := range splitCSSTop(r.selector, ',') {
			selector = strings.TrimSpace(selector)
			if _, ok := resets[selector]; ok {
				resets[selector] = r.body
			}
		}
	}
	for selector, body := range resets {
		if body == "" {
			t.Errorf("no rule clears %s", selector)
			continue
		}
		body = strings.Join(strings.Fields(body), " ")
		for _, d := range []string{"background: none;", "border: none;", "box-shadow: none;", "outline: none;"} {
			if !strings.Contains(body, d) {
				t.Errorf("%s reset lacks %q: %s", selector, d, body)
			}
		}
	}
}

// The UI-scale layer scales the thumb's thickness and leaves alone the
// scroll bar's least length (a scrolled window is never shorter than it,
// and the composer, the window's minimum size and short popover lists are
// built on GTK's 46 px: 40 px of thumb, 3 px of border at each end) and
// the 3 px the bar stands off the edge and the thumb reaches out of it
// (the thumb's border, which is not scaled either).
// The same goes for how far a sidebar list's bar stands off the pane
// divider: the divider's reach is 6 px at every scale.
func TestScrollbarLengthNotScaled(t *testing.T) {
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	css := scrollCSS(t)
	for sel, want := range map[string][]string{
		".main-window scrollbar slider":                                   {"border: 3px solid transparent;"},
		".main-window scrollbar.vertical slider":                          {"min-width: 6px;", "min-height: calc(40 * 1px);", "margin: 0 calc(-3 * 1px);"},
		".main-window scrollbar.horizontal slider":                        {"min-width: calc(40 * 1px);", "min-height: 6px;", "margin: calc(-3 * 1px) 0;"},
		".main-window scrollbar.vertical":                                 {"margin: 0 calc(3 * 1px);"},
		".main-window .sidebar scrolledwindow > scrollbar.vertical.right": {"margin-right: calc(6 * 1px);"},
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
		thick, _ := scalePxTo("6px", percent, pxCeil) // a minimum size, as GTK rounds it
		for _, rule := range []string{
			".main-window scrollbar.vertical { margin: 0 calc(3 * 1px); }",
			".main-window scrollbar.vertical slider { min-width: " + thick + "; min-height: calc(40 * 1px); margin: 0 calc(-3 * 1px); }",
			".main-window scrollbar.horizontal slider { min-width: calc(40 * 1px); min-height: " + thick + "; margin: calc(-3 * 1px) 0; }",
			".main-window .sidebar scrolledwindow > scrollbar.vertical.right { margin-right: calc(6 * 1px); }",
			".main-window .sidebar scrolledwindow > scrollbar.vertical.left { margin-left: calc(7 * 1px); }",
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

// No rule takes a scroll bar's thumb down to no thickness or no length:
// the rule that keeps a menu as short as its one item cleared both of the
// thumb's minimums (the thumb of the New chat list was 0 px wide), and
// later its length (nothing left of it in a very long list).
func TestNoRuleHidesTheScrollbarThumb(t *testing.T) {
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range cssRules(stripCSSComments(app)) {
		if !strings.Contains(r.selector, "scrollbar") {
			continue
		}
		sel := strings.Join(strings.Fields(r.selector), " ")
		body := " " + strings.Join(strings.Fields(r.body), " ")
		for _, none := range []string{" min-width: 0;", " min-height: 0;"} {
			if strings.Contains(body, none) {
				t.Errorf("%s {%s }: no thumb left", sel, body)
			}
		}
		if sel == ".main-window popover.chat-menu > contents > scrolledwindow > scrollbar.vertical slider" {
			found = strings.TrimSpace(body) == "min-height: calc(10 * 1px);"
		}
	}
	if !found {
		t.Error("no rule lets a popover that is only a scrolled window (a menu) be as short as its content")
	}
}
