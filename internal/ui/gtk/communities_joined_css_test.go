package gtkui

import (
	"regexp"
	"strings"
	"testing"
)

// TestNotJoinedRowCSS pins N3: an unjoined community group row stays
// sensitive (keyboard reachable), so its style must not depend on
// :disabled; it is dimmed and its hover stays subdued (it never opens).
func TestNotJoinedRowCSS(t *testing.T) {
	data, err := cssFS.ReadFile("css/info-communities.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(data)
	if strings.Contains(css, "not-joined:disabled") {
		t.Fatal("not-joined rule still needs :disabled")
	}
	rule := func(selector string) string {
		t.Helper()
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
		m := re.FindStringSubmatch(css)
		if m == nil {
			t.Fatalf("no rule %q", selector)
		}
		return m[1]
	}
	if body := rule("button.community-group-row.not-joined"); !strings.Contains(body, "opacity: 0.75") {
		t.Fatalf("not dimmed: %s", body)
	}
	for _, sel := range []string{"button.community-group-row.not-joined:hover", ".dark button.community-group-row.not-joined:hover"} {
		if body := rule(sel); !strings.Contains(body, "background-color: transparent") {
			t.Fatalf("%s hover not subdued: %s", sel, body)
		}
	}
}
