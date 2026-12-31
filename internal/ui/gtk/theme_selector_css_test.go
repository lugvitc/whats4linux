package gtkui

import (
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// advTestDefineColors parses the :root color custom property values of an
// embedded CSS file.
func advTestDefineColors(t *testing.T, file string) map[string]string {
	t.Helper()
	data, err := cssFS.ReadFile("css/" + file)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`--([A-Za-z0-9_]+)\s*:\s*(#[0-9a-fA-F]+)\s*;`)
	out := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(string(data), -1) {
		out[m[1]] = strings.ToLower(m[2])
	}
	return out
}

func TestThemeSelLegacyBubblePalette(t *testing.T) {
	bubble := maps.Clone(legacyBubbleColors)
	saved := model.ThemeColors{"Chat Bubble": bubble}
	if themeSelCSS(saved) != "" || !maps.Equal(themeSelGroupValues(saved, "Chat Bubble"), themeSelDefaults()["Chat Bubble"]) {
		t.Fatal("old defaults still override chat colors")
	}
	bubble["sent bubble bg"] = "#eeeccc"
	css := themeSelCSS(saved)
	if !strings.Contains(css, "#eeeccc") || !strings.Contains(css, "#005c4b") {
		t.Fatalf("custom colors lost: %s", css)
	}
}

// The older client also saved its switch colours untouched: they must not
// hold the light theme's switches on the green they had then.
func TestThemeSelLegacySwitches(t *testing.T) {
	old := func() map[string]string {
		return map[string]string{
			"toggle bg": "#21c063", "toggle dark bg": "#21c063",
			"toggle circle": "#ffffff", "toggle dark circle": "#ffffff",
			"toggle closed": "#4a5565", "toggle dark closed": "#4a5565",
		}
	}
	saved := model.ThemeColors{"Button": old(), "Chat Bubble": maps.Clone(legacyBubbleColors)}
	if css := themeSelCSS(saved); css != "" {
		t.Errorf("old defaults still override colours: %s", css)
	}
	if got := themeSelGroupValues(saved, "Button"); !maps.Equal(got, themeSelDefaults()["Button"]) {
		t.Errorf("shown as %v", got)
	}
	if !maps.Equal(saved["Button"], old()) || len(saved) != 2 {
		t.Errorf("the saved colours were changed: %v", saved)
	}
	// One colour chosen by the user: the set is theirs.
	saved["Button"]["toggle closed"] = "#123456"
	if css := themeSelCSS(saved); !strings.Contains(css, "#123456") || !strings.Contains(css, "#21c063") {
		t.Errorf("custom colours lost: %s", css)
	}
}

func TestThemeSelDefaultsMatchCSS(t *testing.T) {
	defs := advTestDefineColors(t, "base.css")
	d := themeSelDefaults()
	bubble := d["Chat Bubble"]
	for label, token := range map[string]string{
		"sent bubble bg":          "sent_bg",
		"sent bubble dark bg":     "sent_bg_dark",
		"received bubble bg":      "recv_bg",
		"received bubble dark bg": "recv_bg_dark",
	} {
		if defs[token] == "" || bubble[label] != defs[token] {
			t.Errorf("%s = %q, base.css @%s = %q", label, bubble[label], token, defs[token])
		}
	}
	// The toggle and keycap defaults equal the T6 settings.css values.
	data, _ := cssFS.ReadFile("css/settings.css")
	css := string(data)
	for scope, token := range map[string]string{"toggle bg": "accent_light", "toggle dark bg": "accent_dark"} {
		if defs[token] == "" || d["Button"][scope] != defs[token] {
			t.Errorf("%s = %q, base.css --%s = %q", scope, d["Button"][scope], token, defs[token])
		}
	}
	for _, v := range []string{d["Button"]["toggle closed"], d["Keyboard Shortcut"]["shortcut border"], d["Keyboard Shortcut"]["shortcut dark bg"], d["DropDown"]["dropdown dark bg"]} {
		if !strings.Contains(css, v) {
			t.Errorf("default %s not in settings.css", v)
		}
	}
	// Every group of React's THEME, with React's labels.
	if got := themeSelGroups(); !slices.Equal(got, []string{"DropDown", "Button", "Keyboard Shortcut", "Chat Bubble"}) {
		t.Fatalf("groups %v", got)
	}
	n := 0
	for _, g := range themeSelGroups() {
		n += len(d[g])
	}
	if n != 14+6+5+8 {
		t.Fatalf("%d labels", n)
	}
	// A fresh deep copy each call.
	d["Button"]["toggle bg"] = "#000"
	delete(d, "DropDown")
	if e := themeSelDefaults(); e["Button"]["toggle bg"] != "#1daa61" || e["DropDown"] == nil {
		t.Fatal("defaults were shared")
	}
	if err := (model.Settings{Theme: "system", FontScale: 100, Language: "en", Renderer: "auto", ThemeColors: themeSelDefaults()}).Validate(); err != nil {
		t.Fatalf("defaults do not validate: %v", err)
	}
}

func TestThemeSelLabels(t *testing.T) {
	if got := themeSelLabels("Keyboard Shortcut", false); !slices.Equal(got, []string{"shortcut bg", "shortcut border", "shortcut text"}) {
		t.Fatalf("light %v", got)
	}
	if got := themeSelLabels("Keyboard Shortcut", true); !slices.Equal(got, []string{"shortcut dark bg", "shortcut dark text"}) {
		t.Fatalf("dark %v", got)
	}
	if got := themeSelLabels("Button", true); !slices.Equal(got, []string{"toggle dark bg", "toggle dark circle", "toggle dark closed"}) {
		t.Fatalf("button dark %v", got)
	}
	if got := themeSelLabels("Chat Bubble", false); len(got) != 4 || !slices.IsSorted(got) {
		t.Fatalf("bubble %v", got)
	}
	if themeSelLabels("Nope", false) != nil || themeSelLabels("", true) != nil {
		t.Fatal("unknown group has labels")
	}
}

func TestThemeSelRulesCoverEveryLabel(t *testing.T) {
	d := themeSelDefaults()
	seen := 0
	for _, g := range themeSelGroups() {
		for label, def := range d[g] {
			r, ok := themeSelRuleOf(g, label)
			if !ok {
				t.Errorf("%s/%s has no rule", g, label)
				continue
			}
			seen++
			if r.Selector == "" || r.Property == "" || r.Label == "" {
				t.Errorf("%s/%s: empty rule %+v", g, label, r)
			}
			if dark := strings.Contains(label, "dark"); dark != (r.Scope == themeSelScopeDark) {
				t.Errorf("%s/%s scope %v", g, label, r.Scope)
			}
			if !themeSelHex.MatchString(def) {
				t.Errorf("%s/%s default %q", g, label, def)
			}
		}
	}
	if seen != len(themeSelRules) {
		t.Fatalf("%d rules for %d labels", len(themeSelRules), seen)
	}
	if _, ok := themeSelRuleOf("Button", "dropdown text"); ok {
		t.Fatal("label found in the wrong group")
	}
}

func TestThemeSelGTKColor(t *testing.T) {
	for in, want := range map[string]string{
		"#abc":      "#aabbcc",
		"#ABCDEF":   "#abcdef",
		"#dcdcdc50": "rgba(220,220,220,0.314)",
		"#000000ff": "#000000",
		"#ffffff00": "rgba(255,255,255,0)",
		"#12345680": "rgba(18,52,86,0.502)",
		"":          "",
		"red":       "",
		"#12345":    "",
		"#ggg":      "",
		"#1234":     "",
	} {
		if got := themeSelGTKColor(in); got != want {
			t.Errorf("themeSelGTKColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestThemeSelParseFormatHex(t *testing.T) {
	r, g, b, a, ok := themeSelParseHex("#1a2B3c")
	if !ok || r != 0x1a || g != 0x2b || b != 0x3c || a != 0xff {
		t.Fatalf("parse %d %d %d %d %v", r, g, b, a, ok)
	}
	if r, g, b, a, ok = themeSelParseHex("#f0a"); !ok || r != 0xff || g != 0 || b != 0xaa || a != 0xff {
		t.Fatalf("short %d %d %d %d", r, g, b, a)
	}
	if _, _, _, a, ok = themeSelParseHex("#00000080"); !ok || a != 0x80 {
		t.Fatalf("alpha %d", a)
	}
	for _, bad := range []string{"", "#", "000000", "#00000", "#0000000", "#zzzzzz", "#ééé"} {
		if _, _, _, _, ok := themeSelParseHex(bad); ok {
			t.Errorf("parsed %q", bad)
		}
	}
	if got := themeSelFormatHex(1, 2, 255, 255); got != "#0102ff" {
		t.Fatalf("format %q", got)
	}
	if got := themeSelFormatHex(1, 2, 3, 0x80); got != "#01020380" {
		t.Fatalf("format alpha %q", got)
	}
	if got := themeSelFloatHex(1, 0.5, 0, 1); got != "#ff8000" {
		t.Fatalf("float %q", got)
	}
	if got := themeSelFloatHex(-1, 2, float32(math.NaN()), 0.5); got != "#00ff0080" {
		t.Fatalf("float clamp %q", got)
	}
	if !themeSelSame("#ABC", "#aabbccff") || themeSelSame("#abc", "#abd") || themeSelSame("bad", "bad") {
		t.Fatal("themeSelSame")
	}
}

func TestThemeSelCSS(t *testing.T) {
	if themeSelCSS(nil) != "" || themeSelCSS(model.ThemeColors{}) != "" {
		t.Fatal("empty colours emit CSS")
	}
	if got := themeSelCSS(themeSelDefaults()); got != "" {
		t.Fatalf("defaults emit CSS:\n%s", got)
	}
	tc := model.ThemeColors{
		"Chat Bubble": {
			"sent bubble bg":      "#ffd6a5",
			"sent bubble dark bg": "#12345680",
			"received bubble bg":  "#FFFFFF", // equals the default
			"sent bubble text":    "nope",    // invalid: skipped
		},
		"Keyboard Shortcut": {"shortcut border": "#f00"},
		"Button":            {"toggle closed": "#111111", "unknown": "#222222"},
		"Unknown":           {"x": "#333333"},
	}
	got := themeSelCSS(tc)
	want := []string{
		"window:not(.dark) .bubble.out { background-color: #ffd6a5; }",
		".dark .bubble.out { background-color: rgba(18,52,86,0.502); }",
		"window:not(.dark) .bubble.out + .bubble-chevron { color: #ffd6a5; }",
		".dark .bubble.out + .bubble-chevron { color: rgba(18,52,86,0.502); }",
		"window:not(.dark) .bubble.out ~ .bubble-tail { color: #ffd6a5; }",
		".dark .bubble.out ~ .bubble-tail { color: rgba(18,52,86,0.502); }",
		".shortcut-key { border-color: #ff0000; }",
		"window:not(.dark) switch.settings-switch:not(:checked) { background-color: #111111; }",
	}
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	for _, bad := range []string{"#ffffff", "nope", "#222222", "#333333", "Unknown", "unknown"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q leaked into\n%s", bad, got)
		}
	}
	if n := strings.Count(got, "{"); n != len(want) {
		t.Fatalf("%d rules:\n%s", n, got)
	}
	// Deterministic, groups in React order.
	if themeSelCSS(tc) != got {
		t.Fatal("not deterministic")
	}
	if strings.Index(got, ".bubble") < strings.Index(got, "switch") {
		t.Fatal("group order")
	}
	// A multi-selector rule is scoped selector by selector.
	dd := themeSelCSS(model.ThemeColors{"DropDown": {"dropdown element dark bg": "#010101"}})
	if !strings.Contains(dd, ".dark dropdown.settings-dropdown-button > popover > contents, .dark dropdown.settings-dropdown-button > popover > arrow, .dark dropdown.settings-dropdown-button > popover listview > row:not(:hover) {") {
		t.Fatalf("multi-selector scoping:\n%s", dd)
	}
}

func TestThemeSelMerge(t *testing.T) {
	saved := model.ThemeColors{"Button": {"toggle bg": "#123456"}, "DropDown": {"dropdown text": "#010101"}}
	got := themeSelMerge(saved, "Button", map[string]string{
		"toggle bg":     "#654321",
		"toggle closed": "#4a5565", // default: not stored
		"toggle circle": "zzz",     // invalid: dropped, saved value kept
		"nope":          "#111111", // unknown label: ignored
	})
	if got["Button"]["toggle bg"] != "#654321" || len(got["Button"]) != 1 || got["DropDown"]["dropdown text"] != "#010101" {
		t.Fatalf("merge %v", got)
	}
	if saved["Button"]["toggle bg"] != "#123456" {
		t.Fatal("saved was modified")
	}
	got["DropDown"]["dropdown text"] = "#999999"
	if saved["DropDown"]["dropdown text"] != "#010101" {
		t.Fatal("merge shares group maps")
	}
	// Resetting a group to its defaults removes it; everything default → nil.
	if r := themeSelMerge(model.ThemeColors{"Button": {"toggle bg": "#123456"}}, "Button", themeSelDefaults()["Button"]); r != nil {
		t.Fatalf("all defaults: %v", r)
	}
	// An invalid draft value keeps the saved one.
	if r := themeSelMerge(saved, "Button", map[string]string{"toggle bg": "#12"}); r["Button"]["toggle bg"] != "#123456" {
		t.Fatalf("invalid draft: %v", r)
	}
	// Unknown group: an unchanged copy.
	if r := themeSelMerge(saved, "Nope", map[string]string{"toggle bg": "#000000"}); len(r) != 2 || r["Button"]["toggle bg"] != "#123456" {
		t.Fatalf("unknown group: %v", r)
	}
	if r := themeSelMerge(nil, "Chat Bubble", map[string]string{"sent bubble bg": "#ffd6a5"}); r["Chat Bubble"]["sent bubble bg"] != "#ffd6a5" {
		t.Fatalf("from nil: %v", r)
	}
	if r := themeSelMerge(nil, "Chat Bubble", nil); r != nil {
		t.Fatalf("nil draft: %v", r)
	}
	// Unknown saved labels/groups (another version) are kept as they are.
	odd := model.ThemeColors{"Old": {"x": "#000000"}}
	if r := themeSelMerge(odd, "Button", nil); r["Old"]["x"] != "#000000" {
		t.Fatalf("unknown saved group dropped: %v", r)
	}
	if err := (model.Settings{Theme: "system", FontScale: 100, Language: "en", Renderer: "auto", ThemeColors: got}).Validate(); err != nil {
		t.Fatalf("merged colours do not validate: %v", err)
	}
}

func TestThemeSelGroupValues(t *testing.T) {
	saved := model.ThemeColors{"Button": {"toggle bg": "#123456"}}
	v := themeSelGroupValues(saved, "Button")
	if v["toggle bg"] != "#123456" || v["toggle closed"] != "#4a5565" || len(v) != 6 {
		t.Fatalf("values %v", v)
	}
	v["toggle bg"] = "#000000"
	if saved["Button"]["toggle bg"] != "#123456" {
		t.Fatal("shared")
	}
	if themeSelGroupValues(saved, "Nope") != nil {
		t.Fatal("unknown group")
	}
}

func TestThemeSelContrast(t *testing.T) {
	if c := themeSelContrast("#000000", "#ffffff", false); math.Abs(c-21) > 0.01 {
		t.Fatalf("black on white %v", c)
	}
	if c := themeSelContrast("#777777", "#777777", false); math.Abs(c-1) > 0.001 {
		t.Fatalf("same %v", c)
	}
	// A transparent foreground shows the background: contrast 1.
	if c := themeSelContrast("#00000000", "#ffffff", false); math.Abs(c-1) > 0.001 {
		t.Fatalf("transparent fg %v", c)
	}
	// A transparent background shows the page (white light, black dark).
	if c := themeSelContrast("#ffffff", "#00000000", true); math.Abs(c-21) > 0.01 {
		t.Fatalf("transparent bg dark %v", c)
	}
	if c := themeSelContrast("bad", "#fff", false); c != 0 {
		t.Fatalf("invalid %v", c)
	}
	// Defaults pass.
	for _, dark := range []bool{false, true} {
		for _, g := range themeSelGroups() {
			if w := themeSelContrastWarnings(themeSelGroupValues(nil, g), dark); len(w) != 0 {
				t.Errorf("%s dark=%v defaults warn: %v", g, dark, w)
			}
		}
	}
	vals := themeSelGroupValues(nil, "Chat Bubble")
	vals["sent bubble text"] = "#e0ffe0"
	vals["sent bubble dark bg"] = "#ffffff" // dark pair: white on white
	w := themeSelContrastWarnings(vals, false)
	if len(w) != 1 || w[0].FG != "sent bubble text" || w[0].BG != "sent bubble bg" || w[0].Ratio >= 4.5 || w[0].Need != 4.5 {
		t.Fatalf("light warnings %+v", w)
	}
	if w := themeSelContrastWarnings(vals, true); len(w) != 1 || w[0].FG != "sent bubble dark text" {
		t.Fatalf("dark warnings %+v", w)
	}
	// Only text pairs are judged (React's default white knob on the green
	// track is below 3:1 already).
	btn := themeSelGroupValues(nil, "Button")
	btn["toggle circle"] = "#eeeeee"
	btn["toggle closed"] = "#dddddd"
	if w := themeSelContrastWarnings(btn, false); len(w) != 0 {
		t.Fatalf("toggle judged %+v", w)
	}
	// Invalid values are not judged.
	kc := themeSelGroupValues(nil, "Keyboard Shortcut")
	kc["shortcut text"] = "nope"
	kc["shortcut bg"] = "#000"
	if w := themeSelContrastWarnings(kc, false); len(w) != 0 {
		t.Fatalf("invalid judged %+v", w)
	}
	if themeSelContrastWarnings(nil, false) != nil {
		t.Fatal("nil values")
	}
}

func TestThemeSelDraftCSS(t *testing.T) {
	saved := model.ThemeColors{"Chat Bubble": {"sent bubble bg": "#111111"}, "Button": {"toggle bg": "#222222"}}
	draft := themeSelGroupValues(nil, "Chat Bubble") // reset to defaults
	draft["received bubble bg"] = "#ffd6a5"
	draft["received bubble text"] = "bad"
	got := themeSelDraftCSS(saved, "Chat Bubble", draft)
	for _, w := range []string{
		// A default overrides a different saved value (the draft sits above it).
		"window:not(.dark) .bubble.out { background-color: #d9fdd3; }",
		"window:not(.dark) .bubble.in { background-color: #ffd6a5; }",
		"window:not(.dark) .bubble.out + .bubble-chevron { color: #d9fdd3; }",
		"window:not(.dark) .bubble.in + .bubble-chevron { color: #ffd6a5; }",
		"window:not(.dark) .bubble.out ~ .bubble-tail { color: #d9fdd3; }",
		"window:not(.dark) .bubble.in ~ .bubble-tail { color: #ffd6a5; }",
	} {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	if strings.Count(got, "{") != 6 || strings.Contains(got, "switch") || strings.Contains(got, "bad") {
		t.Fatalf("draft css:\n%s", got)
	}
	// Untouched defaults emit nothing; unknown group nothing.
	if themeSelDraftCSS(nil, "Button", themeSelGroupValues(nil, "Button")) != "" || themeSelDraftCSS(saved, "Nope", draft) != "" {
		t.Fatal("untouched draft emits CSS")
	}
}
