package gtkui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The CSS motion values that mirror motion.go (motionFast 120ms,
// motionBase 160ms, motionPage 220ms; exits at 75%).

// cssText is an embedded stylesheet.
func cssText(t *testing.T, file string) string {
	t.Helper()
	data, err := cssFS.ReadFile("css/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// cssRuleBody is the declaration block of the rule whose selector list is
// exactly selector (one or more selectors on their own lines, as written).
func cssRuleBody(t *testing.T, css, selector string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)(?:^|\n)` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
	m := re.FindStringSubmatch(css)
	if m == nil {
		t.Fatalf("no rule %q", selector)
	}
	return m[1]
}

// cssKeyframes is the body of @keyframes name.
func cssKeyframes(t *testing.T, css, name string) string {
	t.Helper()
	start := strings.Index(css, "@keyframes "+name+" {")
	if start < 0 {
		t.Fatalf("no @keyframes %s", name)
	}
	depth, body := 0, css[start:]
	for i, r := range body {
		switch r {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return body[:i+1]
			}
		}
	}
	t.Fatalf("@keyframes %s not closed", name)
	return ""
}

var cssScale = regexp.MustCompile(`scale\(([0-9.]+)\)`)

// maxScale is the largest scale() in css.
func maxScale(t *testing.T, css string) float64 {
	t.Helper()
	best := 0.0
	for _, m := range cssScale.FindAllStringSubmatch(css, -1) {
		f, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		best = max(best, f)
	}
	return best
}

func TestReactionPickerMotionCSS(t *testing.T) {
	css := cssText(t, "message-features-emoji.css")
	for _, name := range []string{"reaction-spring", "reaction-spring-again"} {
		kf := cssKeyframes(t, css, name)
		if s := maxScale(t, kf); s > 1.04 {
			t.Errorf("%s overshoots to scale %v", name, s)
		}
		if strings.Contains(kf, "scale(0.9") {
			t.Errorf("%s bounces back below 1: %s", name, kf)
		}
	}
	for cls, name := range map[string]string{"motion-in": "reaction-spring", "motion-again": "reaction-spring-again"} {
		body := cssRuleBody(t, css, "popover.reaction-popover."+cls+" .reaction-bar > button")
		if !strings.Contains(body, "animation: "+name+" 160ms ease-out both") {
			t.Errorf("%s: %s", cls, body)
		}
	}
	delays := regexp.MustCompile(`nth-child\((\d+)\) \{ animation-delay: (\d+)ms; \}`).FindAllStringSubmatch(css, -1)
	if len(delays) != 6 {
		t.Fatalf("want delays for buttons 2..7, got %d", len(delays))
	}
	for _, d := range delays {
		n, _ := strconv.Atoi(d[1])
		ms, _ := strconv.Atoi(d[2])
		if ms != (n-1)*15 || ms > 90 {
			t.Errorf("button %d delayed %dms, want %d", n, ms, (n-1)*15)
		}
	}
}

// Buttons do not move under the pointer: hover changes colour and shadow
// only; a press sinks them to 0.96.
func TestComposerButtonHoverCSS(t *testing.T) {
	css := cssText(t, "chat.css")
	for _, sel := range []string{"button.send-button:hover", ".dark button.send-button:hover",
		"button.return-latest:hover", ".dark button.return-latest:hover"} {
		body := cssRuleBody(t, css, sel)
		if strings.Contains(body, "transform") {
			t.Errorf("%s moves the button: %s", sel, body)
		}
		if !strings.Contains(body, "box-shadow") {
			t.Errorf("%s has no hover shadow: %s", sel, body)
		}
	}
	for _, sel := range []string{"button.send-button:active", "button.return-latest:active"} {
		if body := cssRuleBody(t, css, sel); !strings.Contains(body, "transform: scale(0.96)") {
			t.Errorf("%s: %s", sel, body)
		}
	}
	for _, sel := range []string{"button.send-button", "button.return-latest"} {
		body := cssRuleBody(t, css, sel)
		m := regexp.MustCompile(`transition: ([^;]*);`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("%s has no transition", sel)
		}
		for _, part := range strings.Split(m[1], ",") {
			if !strings.HasSuffix(strings.TrimSpace(part), "120ms ease-out") {
				t.Errorf("%s transition %q is not motionFast ease-out", sel, part)
			}
		}
	}
}

// Composer cards fade their content in over motionBase; the revealer
// around them (composer_card.go) does the sliding, so no translate.
func TestComposerCardFadeCSS(t *testing.T) {
	for _, name := range []string{"composer-slide-in", "composer-slide-in-again"} {
		if kf := cssKeyframes(t, cssText(t, "media-attach.css"), name); strings.Contains(kf, "transform") || !strings.Contains(kf, "opacity: 0") {
			t.Errorf("%s: %s", name, kf)
		}
	}
	for file, card := range map[string]string{"media-attach.css": ".attach-card", "message-features-quote.css": ".reply-bar"} {
		css := cssText(t, file)
		for cls, name := range map[string]string{"motion-in": "composer-slide-in", "motion-again": "composer-slide-in-again"} {
			if body := cssRuleBody(t, css, card+"."+cls); !strings.Contains(body, "animation: "+name+" 160ms ease-out") {
				t.Errorf("%s.%s: %s", card, cls, body)
			}
		}
	}
}

// The chat view's and composer's stylesheets use only the shared motion
// durations (120 / 160 / 220ms, exits 90 / 120 / 165ms). The continuous
// loops are the exceptions: the media spinner's turn and the typing pulse.
func TestChatCSSMotionDurations(t *testing.T) {
	files := []string{"chat.css", "media-attach.css", "media.css", "extensions.css"}
	entries, err := cssFS.ReadDir("css")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "message-features-") {
			files = append(files, e.Name())
		}
	}
	allowed := map[string]bool{"90ms": true, "120ms": true, "160ms": true, "165ms": true, "220ms": true}
	loops := map[string]string{"media-ring-spin": "950ms", "typing-pulse": "1.05s"}
	decl := regexp.MustCompile(`(?m)^\s*(transition|animation):\s*([^;]*);`)
	dur := regexp.MustCompile(`\b[0-9.]+m?s\b`)
	for _, f := range files {
		for _, m := range decl.FindAllStringSubmatch(cssText(t, f), -1) {
			for _, part := range strings.Split(m[2], ",") {
				d := dur.FindString(part) // the first time is the duration
				if d == "" || allowed[d] {
					continue
				}
				loop := false
				for name, want := range loops {
					loop = loop || (strings.Contains(part, name) && d == want && strings.Contains(part, "infinite"))
				}
				if !loop {
					t.Errorf("%s: %s %q uses %s", f, m[1], strings.TrimSpace(part), d)
				}
			}
		}
	}
}

// .arriving outlives message-slide-in (motionBase): the animation starts
// a frame or more after the row is marked, and removing the class cuts
// it off. The slack stays short: a few frames, not a second animation.
func TestArrivalClassOutlivesSlideIn(t *testing.T) {
	body := cssRuleBody(t, cssText(t, "chat.css"), ".message-row.arriving")
	if !strings.Contains(body, "animation: message-slide-in "+strconv.Itoa(motionBase)+"ms") {
		t.Fatalf(".message-row.arriving: %s", body)
	}
	if arrivalMillis != motionBase+arrivalSlack || arrivalSlack < 17 || arrivalSlack > 100 {
		t.Fatalf("arrival class kept %dms for a %dms animation", arrivalMillis, motionBase)
	}
}
