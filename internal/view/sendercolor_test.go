package view

import (
	"regexp"
	"strings"
	"testing"
)

// Goldens computed by running misc.GetProfileColor from the root module
// (internal/misc/colorHash.go) on these inputs.
func TestSenderColorParity(t *testing.T) {
	for _, tc := range []struct{ jid, want string }{
		{"", "#039BE5"},
		{"alice@s.whatsapp.net", "#F4511E"},
		{"919800200000@s.whatsapp.net", "#039BE5"},
		{"919800200001@s.whatsapp.net", "#00ACC1"},
		{"919800200002@s.whatsapp.net", "#D81B60"},
		{"120363025550000001@g.us", "#D81B60"},
		{"1234567890@lid", "#FF5722"},
		{"ünïcødé@s.whatsapp.net", "#FF5722"},
		{"14155550123@s.whatsapp.net", "#9C27B0"},
		{"x", "#D81B60"},
	} {
		if got := SenderColor(tc.jid); got != tc.want {
			t.Errorf("SenderColor(%q) = %s, want %s", tc.jid, got, tc.want)
		}
	}
}

func TestSenderColorPalette(t *testing.T) {
	if len(senderColors) != 26 {
		t.Fatalf("palette has %d colors, want 26", len(senderColors))
	}
	hex := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	seen := map[string]bool{}
	for _, c := range senderColors {
		if !hex.MatchString(c) || seen[c] {
			t.Fatalf("bad or duplicate color %q", c)
		}
		seen[c] = true
	}
	// Every result is a palette color, also for huge inputs; deterministic.
	long := strings.Repeat("9", 1<<20) + "@s.whatsapp.net"
	for _, j := range []string{long, "\x00", "a"} {
		c := SenderColor(j)
		if !seen[c] || c != SenderColor(j) {
			t.Fatalf("SenderColor(%.10q) = %q", j, c)
		}
	}
}
