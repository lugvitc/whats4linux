package view

import "testing"

// Golden values come from the TS implementation (frontend/src/lib/utils.ts),
// computed with: node --experimental-strip-types on a file that concatenates
// the palettes, sha1Bytes, colorIndex and getAvatarColor and prints
// getAvatarColor(jid,false) / getAvatarColor(jid,true).
func TestAvatarColor(t *testing.T) {
	cases := []struct{ id, light, dark string }{
		{"15551234567@s.whatsapp.net", "#D0E8A8", "#A0B878"},
		{"120363012345678901@g.us", "#D8B8E0", "#A888B8"},
		{"919876543210@s.whatsapp.net", "#F0B4B4", "#C47A7A"},
	}
	for _, c := range cases {
		if got := AvatarColor(c.id, false); got != c.light {
			t.Errorf("%s light: got %s want %s", c.id, got, c.light)
		}
		if got := AvatarColor(c.id, true); got != c.dark {
			t.Errorf("%s dark: got %s want %s", c.id, got, c.dark)
		}
		if c.light == c.dark {
			t.Error("palettes should differ")
		}
	}
	if AvatarColor("", false) != "#E5CDB0" || AvatarColor("", true) != "#C4A882" {
		t.Error("empty id -> index 0")
	}
	// Non-ASCII ids must not panic and must be deterministic.
	if AvatarColor("çelik😀", false) != AvatarColor("çelik😀", false) {
		t.Error("nondeterministic")
	}
}

func TestInitials(t *testing.T) {
	cases := map[string]string{
		"Alice Bob":       "AB",
		"alice":           "A",
		"  ":              "?",
		"":                "?",
		"😀 Party":         "😀P",
		"Ünal Çelik":      "ÜÇ",
		"Ⱥlpha":           "Ⱥ",
		"ünal  çelik xyz": "ÜÇ",
		"  bob   ":        "B",
		"a\tb":            "AB",
	}
	for in, want := range cases {
		if got := Initials(in); got != want {
			t.Errorf("Initials(%q)=%q want %q", in, got, want)
		}
	}
}
