package gtkui

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// themedRule is one rule of a stylesheet: its selectors and declarations.
type themedRule struct {
	file string
	sels []string
	decl map[string]string
}

// darkOnly reports whether the rule applies in the dark theme alone.
func (r themedRule) darkOnly() bool {
	return !slices.ContainsFunc(r.sels, func(s string) bool {
		window, _, _ := strings.Cut(s, " ") // the class is on the window
		return !slices.Contains(strings.Split(window, "."), "dark")
	})
}

func themedRules(file, src string) []themedRule {
	var out []themedRule
	for _, rule := range cssRules(stripCSSComments(src)) {
		r := themedRule{file: file, decl: map[string]string{}}
		for _, s := range splitCSSTop(rule.selector, ',') {
			r.sels = append(r.sels, strings.Join(strings.Fields(s), " "))
		}
		for _, d := range splitCSSTop(rule.body, ';') {
			if k, v, ok := strings.Cut(d, ":"); ok {
				r.decl[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		out = append(out, r)
	}
	return out
}

// Greens that a rule for both themes, or for the light one, must not name:
// they belong to the dark theme (--accent_dark, its hover and pressed shades and
// the dark text on it) or are left over from WhatsApp's old teal.
var darkThemeGreens = regexp.MustCompile(`(?i)var\(--(accent_dark|on_accent|badge_text)\)|#(21c063|28d571|35d578|38d579|1daa57|1da851|1aaa58|1ca858|071c13|071711|00a884|008f6f|008069|006f5b|005a49)\b`)

// TestCSSLightThemeGreens: controls filled in green used the dark theme's
// bright green with near-black on it in the light theme too, where
// WhatsApp has white on a deeper green. The green and what is drawn on it
// come from variables that base.css sets for each theme.
func TestCSSLightThemeGreens(t *testing.T) {
	allowed := map[string]string{
		// The status composer's backgrounds are the same in both themes.
		".story-editor.color1": "#008069",
		// On the story viewer, which is dark in both themes.
		".story-actions button.liked": "#21c063",
	}
	files, err := fs.Glob(cssFS, "css/*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("css files %v %v", files, err)
	}
	var rules []themedRule
	for _, f := range files {
		rules = append(rules, themedRules(f, readCSS(t, f))...)
	}
	fills := 0
	for _, r := range rules {
		name := strings.Join(r.sels, ", ")
		if slices.Contains(r.sels, ":root") {
			continue // checked by TestAccentVariables
		}
		bg := r.decl["background"] + r.decl["background-color"]
		if strings.HasPrefix(bg, "var(--accent") {
			fills++
		}
		if r.darkOnly() {
			continue
		}
		for prop, v := range r.decl {
			if m := darkThemeGreens.FindString(v); m != "" && allowed[name] != v {
				t.Errorf("%s: %s: %s: %s applies in the light theme", r.file, name, prop, v)
			}
		}
		// What sits on the green has the colour that goes with it.
		if c, ok := r.decl["color"]; ok && bg == "var(--accent)" && c != "var(--on-accent)" && name != ".login-logo" {
			t.Errorf("%s: %s: color %s on the accent green, want var(--on-accent)", r.file, name, c)
		}
	}
	if fills < 20 {
		t.Errorf("only %d rules fill with the accent green: is this test still reading the stylesheets?", fills)
	}
}

func TestAccentVariables(t *testing.T) {
	got := map[string]map[string]string{}
	for _, r := range themedRules("base.css", readCSS(t, "css/base.css")) {
		if len(r.sels) == 1 && (r.sels[0] == ":root" || r.sels[0] == ".dark") {
			got[r.sels[0]] = r.decl
		}
	}
	for theme, want := range map[string]map[string]string{
		":root": {
			"--accent": "var(--accent_light)", "--accent-hover": "#1a9957", "--accent-active": "#178a4e", "--on-accent": "#ffffff",
			"--audio": "var(--accent_light)", "--audio-hover": "#1a9957",
		},
		".dark": {
			"--accent": "var(--accent_dark)", "--accent-hover": "#28d571", "--accent-active": "#1aaa58", "--on-accent": "var(--on_accent)",
			"--audio": "#00a884", "--audio-hover": "#008f6f",
		},
	} {
		for k, v := range want {
			if got[theme][k] != v {
				t.Errorf("%s { %s: %q }, want %q", theme, k, got[theme][k], v)
			}
		}
		if len(got[theme]) != len(want) {
			t.Errorf("%s sets %d variables, want %d: %v", theme, len(got[theme]), len(want), got[theme])
		}
	}
}

func readCSS(t *testing.T, name string) string {
	t.Helper()
	data, err := cssFS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestThemedRules(t *testing.T) {
	rules := themedRules("x.css", `
		/* a { color: red; } */
		a,  b   c { color: var(--accent_dark); background : none; }
		@keyframes k { from { opacity: 0; } 50% { opacity: 1; } to { opacity: 0; } }
		.dark a, .dark b c { color: white }
		.dark { --accent: var(--accent_dark); }
		empty { }`)
	if len(rules) != 4 {
		t.Fatalf("%d rules: %+v", len(rules), rules)
	}
	if a := rules[0]; !slices.Equal(a.sels, []string{"a", "b c"}) || a.decl["color"] != "var(--accent_dark)" || a.decl["background"] != "none" || a.darkOnly() {
		t.Errorf("first rule %+v", a)
	}
	if !rules[1].darkOnly() || rules[1].decl["color"] != "white" || !rules[2].darkOnly() {
		t.Errorf("dark rules %+v", rules[1:3])
	}
	if len(rules[3].decl) != 0 {
		t.Errorf("empty rule %+v", rules[3])
	}
}

// darkPalette matches the colours of the dark theme's surfaces.
var darkPalette = regexp.MustCompile(`var\(--(dark_bg|dark_secondary|dark_tertiary|\w+_dark)\)`)

// TestCSSLightThemeHasNoDarkSurfaces: no rule that applies in the light
// theme takes a colour of the dark palette. The microphone picker of the
// recording bar was dark in both themes.
func TestCSSLightThemeHasNoDarkSurfaces(t *testing.T) {
	files, err := fs.Glob(cssFS, "css/*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("css files %v %v", files, err)
	}
	for _, f := range files {
		for _, r := range themedRules(f, readCSS(t, f)) {
			if r.darkOnly() || f == "css/base.css" && slices.Contains(r.sels, ":root") {
				continue
			}
			for prop, v := range r.decl {
				// As a fill the dark theme's text colour is only a light grey.
				if darkPalette.MatchString(v) || prop == "color" && v == "var(--dark_text)" {
					t.Errorf("%s: %s: %s: %s applies in the light theme", f, strings.Join(r.sels, ", "), prop, v)
				}
			}
		}
	}
}
