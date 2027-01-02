package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFilterSettingsItems(t *testing.T) {
	items := []SettingsItem{
		{ID: "general", Label: "General"},
		{ID: "privacy", Label: "Privacy", Description: "Blocked contacts"},
		{ID: "notifications", Label: "Notifications"},
		{ID: "logout", Label: "Log out", Danger: true},
		{ID: "uni", Label: "ÜBER Größe"},
	}
	ids := func(in []SettingsItem) []string {
		var out []string
		for _, it := range in {
			out = append(out, it.ID)
		}
		return out
	}
	cases := []struct {
		q    string
		want []string
	}{
		{"", []string{"general", "privacy", "notifications", "logout", "uni"}},
		{"   ", []string{"general", "privacy", "notifications", "logout", "uni"}},
		{"GEN", []string{"general"}},
		{"o", []string{"notifications", "logout"}},
		{"blocked", nil}, // descriptions are not searched (React)
		{"über", []string{"uni"}},
		{"größe", []string{"uni"}},
		{"zzz", nil},
		{" log ", []string{"logout"}},
		{"\xff", nil}, // invalid UTF-8 never matches nor panics
	}
	for _, c := range cases {
		got := FilterSettingsItems(items, c.q)
		if !slices.Equal(ids(got), c.want) {
			t.Errorf("%q: got %v, want %v", c.q, ids(got), c.want)
		}
	}
	got := FilterSettingsItems(items, "")
	got[0].Label = "changed"
	if items[0].Label != "General" {
		t.Fatal("result aliases the input")
	}
	if FilterSettingsItems(nil, "x") == nil {
		t.Fatal("nil input should give an empty, non-nil slice")
	}
	huge := strings.Repeat("a", 1<<16)
	if len(FilterSettingsItems([]SettingsItem{{Label: huge}}, huge[:100])) != 1 {
		t.Fatal("huge label")
	}
}

func TestFilterSettingsEntries(t *testing.T) {
	entries := []SettingsEntry{
		{Screen: "notifications", ID: "mute", Label: "Mute notifications", Desc: "Silence chats", Keywords: []string{"sound"}},
		{Screen: "general", ID: "font", Label: "Font Size", Keywords: []string{"90%", "100% (Default)", "130%"}},
		{Screen: "chats", ID: "theme", Label: "Theme", Desc: "Größe & Töne"},
	}
	cases := []struct {
		q    string
		want []string
	}{
		{"", nil},
		{" \t ", nil},
		{" MUTE ", []string{"notifications:mute"}},
		{"silence", []string{"notifications:mute"}}, // description
		{"sound", []string{"notifications:mute"}},   // keyword
		{"130", []string{"general:font"}},           // one of several keywords
		{"90% 100%", nil},                           // not across two keywords
		{"size silence", nil},                       // nor across entries or texts
		{"TÖNE", []string{"chats:theme"}},           // any letter case, not only ASCII
		{"t", []string{"notifications:mute", "general:font", "chats:theme"}},
		{"zzz", nil},
	}
	for _, c := range cases {
		var got []string
		for _, e := range FilterSettingsEntries(entries, c.q) {
			got = append(got, e.Key())
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("FilterSettingsEntries(%q) = %v, want %v", c.q, got, c.want)
		}
	}
	if got := FilterSettingsEntries(nil, "a"); len(got) != 0 {
		t.Errorf("no entries: %v", got)
	}
}

func TestNextFontScale(t *testing.T) {
	cases := []struct{ cur, dir, want int }{
		{100, 1, 110}, {100, -1, 90}, {130, 1, 140}, {150, 1, 150}, {80, -1, 80},
		{80, 1, 90}, {130, -1, 120}, {120, 5, 130}, {90, -7, 80},
		{100, 0, 100}, {130, 0, 100}, {0, 0, 100},
		{105, 1, 110}, {105, -1, 100}, // unknown: nearest in the direction
		{0, 1, 80}, {0, -1, 80}, {-50, 1, 80},
		{1000, 1, 150}, {1000, -1, 150},
	}
	for _, c := range cases {
		if got := NextFontScale(c.cur, c.dir); got != c.want {
			t.Errorf("NextFontScale(%d, %d) = %d, want %d", c.cur, c.dir, got, c.want)
		}
	}
	// Five zoom-ins from 100 reach the top.
	p := 100
	for range 5 {
		p = NextFontScale(p, 1)
	}
	if p != 150 {
		t.Fatalf("got %d", p)
	}
	for _, s := range model.FontScales {
		if n := NextFontScale(s, 1); !slices.Contains(model.FontScales, n) {
			t.Fatalf("%d → %d not a valid scale", s, n)
		}
	}
}

func TestFontScaleLabel(t *testing.T) {
	want := map[int]string{100: "100% (Default)", 80: "80%", 130: "130%", 0: "0%", -5: "-5%"}
	for p, w := range want {
		if got := FontScaleLabel(p); got != w {
			t.Errorf("%d: %q, want %q", p, got, w)
		}
	}
}

func TestThemeModeLabel(t *testing.T) {
	want := map[string]string{"system": "System default", "light": "Light", "dark": "Dark", "": "System default", "bogus": "System default"}
	for m, w := range want {
		if got := ThemeModeLabel(m); got != w {
			t.Errorf("%q: %q, want %q", m, got, w)
		}
	}
	if !slices.Equal(ThemeModes, []string{"system", "light", "dark"}) {
		t.Fatal(ThemeModes)
	}
}

func TestTrayIconLabel(t *testing.T) {
	want := map[string]string{
		"auto":  "Automatic",
		"color": "Colour",
		"white": "White",
		"black": "Black",
		"":      "Automatic", // as the settings loader reads it
	}
	for style, w := range want {
		if got := TrayIconLabel(style); got != w {
			t.Errorf("%q: %q, want %q", style, got, w)
		}
	}
}

func TestRendererLabel(t *testing.T) {
	want := map[string]string{
		"auto":   "Automatic (Cairo on small screens, OpenGL on HiDPI)",
		"":       "Automatic (Cairo on small screens, OpenGL on HiDPI)",
		"ngl":    "Automatic (Cairo on small screens, OpenGL on HiDPI)",
		"cairo":  "Cairo (lowest memory)",
		"gl":     "OpenGL",
		"vulkan": "Vulkan",
	}
	for id, w := range want {
		if got := RendererLabel(id); got != w {
			t.Errorf("%q: %q, want %q", id, got, w)
		}
	}
	if !slices.Equal(Renderers, model.Renderers) {
		t.Fatalf("Renderers %v != model %v", Renderers, model.Renderers)
	}
	Renderers[0] = "x"
	defer func() { Renderers[0] = model.Renderers[0] }()
	if model.Renderers[0] == "x" {
		t.Fatal("Renderers aliases model.Renderers")
	}
}

func TestShortcutKeys(t *testing.T) {
	cases := []struct {
		in   string
		want [][]string
	}{
		{"<Control><Shift>m|<Alt>s", [][]string{{"Ctrl", "Shift", "M"}, {"Alt", "S"}}},
		{"<Shift><Control>m", [][]string{{"Ctrl", "Shift", "M"}}}, // modifier order normalised
		{"<Shift><Alt><Primary>x", [][]string{{"Ctrl", "Alt", "Shift", "X"}}},
		{"<Control>plus|<Control>equal|<Control>KP_Add", [][]string{{"Ctrl", "+"}, {"Ctrl", "="}}},
		{"<Control>minus|<Control>KP_Subtract", [][]string{{"Ctrl", "-"}}},
		{"<Control>0|<Control>KP_0", [][]string{{"Ctrl", "0"}}},
		{"<Alt>s|<Control>comma", [][]string{{"Alt", "S"}, {"Ctrl", ","}}},
		{"Return", [][]string{{"Enter"}}},
		{"<Shift>Return", [][]string{{"Shift", "Enter"}}},
		{"Escape", [][]string{{"Esc"}}},
		{"<Control>KP_Enter", [][]string{{"Ctrl", "Enter"}}},
		{"<Control>F5", [][]string{{"Ctrl", "F5"}}},
		{"<Control>Weird_Key", [][]string{{"Ctrl", "Weird_Key"}}},
		{"<Mod1>Up", [][]string{{"Alt", "↑"}}},
		{"<Super><Meta><Hyper>a", [][]string{{"Super", "Meta", "Hyper", "A"}}},
		{"<Bogus>a", [][]string{{"Bogus", "A"}}},
		{"<>a", [][]string{{"A"}}},
		{"<Control", [][]string{{"<Control"}}},
		{"<Control>", [][]string{{"Ctrl"}}},
		{"ä", [][]string{{"Ä"}}},
		{"", nil},
		{"|", nil},
		{" | <Control>a | ", [][]string{{"Ctrl", "A"}}},
		{"<Control>a|<Control>a", [][]string{{"Ctrl", "A"}}},
	}
	for _, c := range cases {
		got := ShortcutKeys(c.in)
		if !slices.EqualFunc(got, c.want, slices.Equal[[]string]) {
			t.Errorf("ShortcutKeys(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// Huge and invalid input do not panic.
	_ = ShortcutKeys(strings.Repeat("<Control>", 10000) + "\xff")
	_ = ShortcutKeys(strings.Repeat("a|", 10000))
}

func TestHumanizeID(t *testing.T) {
	want := map[string]string{
		"zoom-in": "Zoom in", "open-settings": "Open settings", "x": "X",
		"call_answer": "Call answer", "": "", "---": "", "ABC-def": "Abc def",
		"élan-vital": "Élan vital", " a  b ": "A b",
	}
	for in, w := range want {
		if got := HumanizeID(in); got != w {
			t.Errorf("%q: %q, want %q", in, got, w)
		}
	}
}

func TestPhoneLabel(t *testing.T) {
	want := map[string]string{
		"919800060100@s.whatsapp.net":     "+919800060100",
		"919800060100:12@s.whatsapp.net":  "+919800060100",
		"919800060100.0:3@s.whatsapp.net": "+919800060100",
		"1234@lid":                        "",
		"123-456@g.us":                    "",
		"abc@s.whatsapp.net":              "",
		"@s.whatsapp.net":                 "",
		"":                                "",
		"919800060100":                    "",
		strings.Repeat("9", 21) + "@s.whatsapp.net": "",
		"91\xff@s.whatsapp.net":                     "",
	}
	for in, w := range want {
		if got := PhoneLabel(in); got != w {
			t.Errorf("%q: %q, want %q", in, got, w)
		}
	}
}
