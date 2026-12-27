package gtkui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/updater"
)

// setTestIsolateScreens swaps in a fresh settings screen registry (with
// the built-in screens when builtins) for the test.
func setTestIsolateScreens(t testing.TB, builtins bool) {
	t.Helper()
	prev := settingsScreens
	settingsScreens = &settingsScreenRegistry{}
	if builtins {
		settingsRegisterScreens()
	}
	t.Cleanup(func() { settingsScreens = prev })
}

func TestFontScaleCSS(t *testing.T) {
	css := `@define-color accent #21c063;
/* a comment { font-size: 99px; } */
window.main-window { background: red; font-size: 14px; color: black; }
.a, .b > label { font-size: 13px }
.str::after { content: "font-size: 50px; }"; font-size: 11px; }
.em { font-size: 1.2em; }
.imp { FONT-SIZE: 15PX !important; }
.none { color: red; }
.bad { font-size: abcpx; }
.url { background-image: url("x;y.png"); font-size: 10px; }
@media (min-width: 10px) { .media { font-size: 40px; } }
}
.after-stray { font-size: 20px; }
`
	got := fontScaleCSS(css, 110)
	want := []string{
		"window { font-size: 110%; }",
		"window.main-window { font-size: 15.5px; }",
		".a, .b > label { font-size: 14.5px; }",
		".str::after { font-size: 12px; }",
		".em { font-size: 1.2em; }",
		".imp { font-size: 16.5px !important; }",
		".bad { font-size: abcpx; }",
		".url { font-size: 11px; }",
		".after-stray { font-size: 22px; }",
	}
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	for _, bad := range []string{"99px", "50px", ".none", "background", "@define", "media", "url("} {
		if strings.Contains(got, bad) {
			t.Errorf("unexpected %q in\n%s", bad, got)
		}
	}
	if fontScaleCSS(css, 100) != "" || fontScaleCSS(css, 0) != "" || fontScaleCSS(css, -10) != "" {
		t.Fatal("100/0/negative must give no layer")
	}
	if got := fontScaleCSS("", 130); got != "window { font-size: 130%; }\n" {
		t.Fatalf("empty css: %q", got)
	}
	if got := fontScaleCSS(".x { font-size: 14px; }", 80); !strings.Contains(got, ".x { font-size: 11px; }") {
		t.Fatalf("80%%: %q", got)
	}
	// Unterminated pieces never panic.
	for _, s := range []string{".x { font-size: 12px", "/* open", `.x { content: "open`, ".x { a: b(", "{}", "}{", ".y { font-size: 1e999px; }"} {
		_ = fontScaleCSS(s, 120)
	}
	// Escaped quotes inside strings, and a string outside any rule.
	esc := `"stray {" .q { content: "a\"}b"; font-size: 12px; } .r { content: 'x\'y'; font-size: 10px }`
	if got := fontScaleCSS(esc, 150); !strings.Contains(got, ".q { font-size: 18px; }") || !strings.Contains(got, ".r { font-size: 15px; }") {
		t.Fatalf("escapes: %q", got)
	}
	if got := fontScaleCSS(".x { font-size: 12px", 150); !strings.Contains(got, ".x { font-size: 18px; }") {
		t.Fatalf("unterminated rule: %q", got)
	}
	// The real stylesheet: every font-size declaration is re-emitted.
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	scaled := fontScaleCSS(app, 130)
	if n, m := strings.Count(stripCSSComments(app), "font-size"), strings.Count(scaled, "font-size")-1; n != m {
		t.Fatalf("app has %d font-size declarations, layer %d", n, m)
	}
	if fontScaleSheet(130) != scaled || fontScaleSheet(130) != fontScaleCache[130] {
		t.Fatal("cache")
	}
}

func TestFontScaleCSSLayout(t *testing.T) {
	css := `
.pad { padding: 8px 12px; margin: -4px 0 6px; }
.hairline { min-width: 1px; }
.edge { border: 2px solid red; border-radius: 10px; box-shadow: 0 2px 6px #000; }
.icon { -gtk-icon-size: 16px; }
.calc { padding: calc(4px + 2px); }
.sci { margin: 1e400px; }
.imp { padding: 8px !important; }
`
	got := fontScaleCSS(css, 110)
	want := []string{
		".pad { padding: 9px 13px; margin: -4px 0 6px; }", // box metrics: whole pixels
		".edge { border-radius: 11px; }",
		".icon { -gtk-icon-size: 17px; }",
		".calc { padding: calc(4px + 2px); }",
		".imp { padding: 9px !important; }",
	}
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	// Lengths that do not scale are repeated as they are (see
	// TestFontScaleCSSKeepsCascade).
	for _, w := range []string{".hairline { min-width: 1px; }", ".sci { margin: 1e400px; }"} {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	for _, bad := range []string{"border:", "box-shadow", "solid"} {
		if strings.Contains(got, bad) {
			t.Errorf("unexpected %q in\n%s", bad, got)
		}
	}
}

// The layer sits above the app CSS, so one of its rules beats every app rule
// whatever their specificity. A length that does not scale (0, 1px, 50%) and
// a corner longhand must therefore be repeated too: left out, the scaled
// value of a weaker rule would win over them (poll bubbles got the padding of
// plain ones, tailed bubbles lost their square corner).
func TestFontScaleCSSKeepsCascade(t *testing.T) {
	css := `
.bubble { padding: 6px 9px 7px; border-radius: 8px; margin-top: 2px; min-height: 20px; }
.bubble.poll { padding: 0; }
.bubble.in.tailed { border-top-left-radius: 0; }
.bubble.out.tailed { BORDER-TOP-RIGHT-RADIUS: 0 }
.round { border-radius: 50%; border-bottom-left-radius: 4px; border-bottom-right-radius: 1px; }
.frame .bubble { margin-top: 0; min-height: 0; min-width: 1px; }
.em { padding: 0.5em; line-height: 1.4; }
.plain { color: red; border: 2px solid red; }
`
	for _, percent := range []int{80, 130} {
		got := fontScaleCSS(css, percent)
		want := []string{
			".bubble { padding: 8px 11px 9px; border-radius: 10.5px; margin-top: 2px; min-height: 26px; }",
			".bubble.poll { padding: 0; }",
			".bubble.in.tailed { border-top-left-radius: 0; }",
			".bubble.out.tailed { border-top-right-radius: 0; }",
			".round { border-radius: 50%; border-bottom-left-radius: 5px; border-bottom-right-radius: 1px; }",
			".frame .bubble { margin-top: 0; min-height: 0; min-width: 1px; }",
			".em { padding: 0.5em; line-height: 1.4; }",
		}
		if percent == 80 {
			want[0] = ".bubble { padding: 5px 7px 5px; border-radius: 6.5px; margin-top: 1px; min-height: 16px; }"
			want[4] = ".round { border-radius: 50%; border-bottom-left-radius: 3px; border-bottom-right-radius: 1px; }"
		}
		for _, w := range want {
			if !strings.Contains(got, w+"\n") {
				t.Errorf("%d%%: missing %q in\n%s", percent, w, got)
			}
		}
		if strings.Contains(got, ".plain") || strings.Contains(got, "solid") {
			t.Errorf("%d%%: a rule without scalable declarations is in\n%s", percent, got)
		}
	}
}

// cssPxToken matches a px length in a declaration value of the app CSS.
var cssPxToken = regexp.MustCompile(`[-+]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)px`)

// wantScaledValue is the reference for a scaled declaration value of prop:
// every px length above 1 px times percent, rounded to half a pixel and, for
// a box metric (everything but type metrics and corner radii), to whole
// pixels: up for a minimum size, towards zero for the rest; the rest as is.
func wantScaledValue(prop, value string, percent int) string {
	fine := prop == "font-size" || prop == "line-height" || prop == "letter-spacing" || strings.HasSuffix(prop, "radius")
	return cssPxToken.ReplaceAllStringFunc(value, func(tok string) string {
		f, err := strconv.ParseFloat(strings.TrimSuffix(tok, "px"), 64)
		if err != nil || math.Abs(f) <= 1 {
			return tok
		}
		f = math.Round(f*float64(percent)/100*2) / 2
		switch {
		case fine:
		case strings.HasPrefix(prop, "min-"):
			f = math.Ceil(f)
		default:
			f = float64(int64(f))
		}
		return strconv.FormatFloat(f, 'f', -1, 64) + "px"
	})
}

// scalableDecls lists the "selector|property|value" of every declaration of
// a scalable property in css, in order.
func scalableDecls(css string) []string {
	var out []string
	for _, r := range cssRules(stripCSSComments(css)) {
		for _, d := range splitCSSTop(r.body, ';') {
			name, value, ok := strings.Cut(d, ":")
			if prop := strings.ToLower(strings.TrimSpace(name)); ok && uiScaleProps[prop] {
				out = append(out, r.selector+"|"+prop+"|"+strings.TrimSpace(value))
			}
		}
	}
	return out
}

// The real stylesheet at every font size (and at sizes only the platform
// scale reaches): the layer holds each scalable declaration of the app CSS
// once, under the same selector and in the same order, with exactly its px
// lengths above 1 px scaled; nothing else is in it. At 100% a declaration
// comes out byte for byte as it went in, and no layer is built.
func TestFontScaleCSSRealStylesheet(t *testing.T) {
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	orig := scalableDecls(app)
	if len(orig) < 1000 {
		t.Fatalf("only %d scalable declarations in the app CSS", len(orig))
	}
	if fontScaleCSS(app, 100) != "" {
		t.Fatal("a layer at 100%")
	}
	for _, d := range orig {
		sel, rest, _ := strings.Cut(d, "|")
		prop, value, _ := strings.Cut(rest, "|")
		if got := scaleDeclValue(prop, value, 100); got != value {
			t.Errorf("100%%: %s { %s: %s } came out as %q", sel, prop, value, got)
		}
	}
	for _, percent := range append(slices.Clone(model.FontScales), 195, 225, 300) {
		if percent == 100 {
			continue
		}
		layer := fontScaleCSS(app, percent)
		root, rest, _ := strings.Cut(layer, "\n")
		if root != fmt.Sprintf("window { font-size: %d%%; }", percent) {
			t.Fatalf("%d%%: first rule %q", percent, root)
		}
		got := scalableDecls(rest)
		if len(got) != len(orig) {
			t.Fatalf("%d%%: %d scalable declarations in the layer, %d in the app CSS", percent, len(got), len(orig))
		}
		for i, d := range orig {
			sel, r, _ := strings.Cut(d, "|")
			prop, value, _ := strings.Cut(r, "|")
			if want := sel + "|" + prop + "|" + wantScaledValue(prop, value, percent); got[i] != want {
				t.Errorf("%d%%: declaration %d is %q, want %q", percent, i, got[i], want)
			}
		}
		// Nothing but scalable declarations: no colours, borders, shadows,
		// motion (durations, keyframes) or at-rules.
		for _, r := range cssRules(rest) {
			for _, d := range splitCSSTop(r.body, ';') {
				if name, _, ok := strings.Cut(d, ":"); ok && !uiScaleProps[strings.TrimSpace(name)] {
					t.Errorf("%d%%: %s { %s } in the layer", percent, r.selector, strings.TrimSpace(d))
				}
			}
		}
		for _, bad := range []string{"@", "url(", "NaN", "Inf", "transition:", "animation:", "transform:", "border:", "box-shadow:"} {
			if strings.Contains(rest, bad) {
				t.Errorf("%d%%: %q in the layer", percent, bad)
			}
		}
		if strings.Count(layer, "{") != strings.Count(layer, "}") {
			t.Errorf("%d%%: unbalanced braces", percent)
		}
	}
}

// Px lengths in places that must not scale: comments, strings, url(),
// gradients, durations, keyframes and properties outside the allowlist.
func TestFontScaleCSSLeavesOtherPx(t *testing.T) {
	css := `/* .c { padding: 10px } */
.s { padding: 4px; background-image: url("a-12px.png"); background-size: 12px 12px; }
.u::after { content: "margin: 8px"; margin: 2px; }
@keyframes k { 0% { margin: 10px } 50% { margin: 20px } }
.t { transition: margin 200ms; animation: k 2s; transform: translateX(8px); margin: 10px; }
.g { background: linear-gradient(to right, red 10px, blue 20px); min-height: 10px; }
.b { border: 1px solid red; border-width: 2px; outline: 2px solid blue; outline-offset: 2px; box-shadow: 0 2px 4px black; }
`
	got := fontScaleCSS(css, 150)
	want := "window { font-size: 150%; }\n" +
		".s { padding: 6px; }\n" +
		".u::after { margin: 3px; }\n" +
		".t { margin: 15px; }\n" +
		".g { min-height: 15px; }\n" +
		".b { outline-offset: 3px; }\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestScaleSize(t *testing.T) {
	cases := []struct{ n, percent, want int }{
		{24, 100, 24}, {24, 150, 36}, {14, 150, 21}, {20, 110, 22},
		{0, 150, 0}, {1, 150, 2}, {24, 0, 24},
	}
	for _, c := range cases {
		if got := scaleSize(c.n, c.percent); got != c.want {
			t.Errorf("scaleSize(%d, %d) = %d, want %d", c.n, c.percent, got, c.want)
		}
	}
}

func TestCombineUIScale(t *testing.T) {
	cases := []struct{ percent, system, want int }{
		{100, 100, 100}, {100, 150, 150}, {130, 150, 195}, {80, 150, 120},
		{100, 200, 200}, {150, 150, 225}, {100, 0, 100}, {0, 150, 0},
	}
	for _, c := range cases {
		if got := combineUIScale(c.percent, c.system); got != c.want {
			t.Errorf("combineUIScale(%d, %d) = %d, want %d", c.percent, c.system, got, c.want)
		}
	}
}

func TestScalePx(t *testing.T) {
	cases := map[string]string{"14px": "15.5px", "0px": "0px", "1.5px": "1.5px", "13 px": "14.5px", "14PX !important": "15.5px !important"}
	for in, w := range cases {
		if got, ok := scalePx(in, 110); !ok || got != w {
			t.Errorf("%q → %q %v, want %q", in, got, ok, w)
		}
	}
	for _, in := range []string{"14", "1em", "px", "NaNpx", "1e400px", ""} {
		if _, ok := scalePx(in, 110); ok {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestSettingsSaveError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", model.ErrInvalid), "That value isn't allowed"},
		{fmt.Errorf("x: %w", model.ErrUnsupported), "Not supported on this system"},
		{fmt.Errorf("privacy settings need a logged-in, connected account: %w", model.ErrOffline), "You're offline — try again when connected"},
		{context.DeadlineExceeded, "You're offline — try again when connected"},
		// Offline is recognised by model.ErrOffline only, never by text.
		{errors.New("Not Connected"), "Couldn't save the setting"},
		{errors.New("backend: not ready"), "Couldn't save the setting"},
		{errors.New("disk full"), "Couldn't save the setting"},
		{context.Canceled, "Couldn't save the setting"},
	}
	for _, c := range cases {
		if got := settingsSaveError(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
	if isOffline(nil) {
		t.Fatal("nil is not offline")
	}
	if got := blockUnknownSaveError(fmt.Errorf("x: %w", model.ErrUnsupported)); got != settingsErrBlockUnknwn {
		t.Fatalf("block unknown unsupported: %q", got)
	}
	if got := startAtLoginSaveError(fmt.Errorf("autostart: %w", model.ErrNotAllowed)); got != settingsErrAutostartForeign {
		t.Fatalf("start at login foreign entry: %q", got)
	}
	if got := startAtLoginSaveError(fmt.Errorf("x: %w", model.ErrUnsupported)); got != "Not supported on this system" {
		t.Fatalf("start at login unsupported: %q", got)
	}
	if got := settingsSaveError(fmt.Errorf("x: %w", model.ErrNotAllowed)); got != "Couldn't save the setting" {
		t.Fatalf("generic not allowed: %q", got)
	}
	if got := blockUnknownSaveError(errors.New("boom")); got != "Couldn't save the setting" {
		t.Fatalf("block unknown other: %q", got)
	}
}

func TestRegisterSettingsScreenPanics(t *testing.T) {
	setTestIsolateScreens(t, false)
	mk := func(gtkCtx *settingsCtx) gtk.Widgetter { return nil }
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: no panic", name)
			}
		}()
		f()
	}
	registerSettingsScreen(settingsScreenSpec{ID: "b", Order: 20, New: mk})
	registerSettingsScreen(settingsScreenSpec{ID: "a", Order: 20, New: mk})
	registerSettingsScreen(settingsScreenSpec{ID: "z", Order: 5, New: mk})
	mustPanic("empty", func() { registerSettingsScreen(settingsScreenSpec{ID: " ", New: mk}) })
	mustPanic("nil New", func() { registerSettingsScreen(settingsScreenSpec{ID: "n"}) })
	mustPanic("duplicate", func() { registerSettingsScreen(settingsScreenSpec{ID: "a", New: mk}) })
	var ids []string
	for _, s := range settingsScreens.specs {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"z", "a", "b"}) {
		t.Fatalf("order %v", ids)
	}
	if _, ok := settingsScreens.spec("a"); !ok {
		t.Fatal("spec a")
	}
	if _, ok := settingsScreens.spec("nope"); ok {
		t.Fatal("spec nope")
	}
	settingsScreens.frozen = true
	mustPanic("frozen", func() { registerSettingsScreen(settingsScreenSpec{ID: "late", New: mk}) })
}

func TestSettingsBuiltinScreens(t *testing.T) {
	setTestIsolateScreens(t, true)
	var got []string
	for _, s := range settingsScreens.specs {
		got = append(got, fmt.Sprintf("%s:%d", s.ID, s.Order))
	}
	want := []string{"general:10", "account:20", "privacy:30", "chats:40", "notifications:50", "shortcuts:60", "help:70", "logout:90"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	if s, _ := settingsScreens.spec("logout"); !s.Danger {
		t.Fatal("logout must be danger")
	}
}

func TestSettingsRegisterExtensions(t *testing.T) {
	isolateExtensions(t)
	settingsRegisterExtensions()
	r := extensions
	if len(r.menuItems) != 1 || r.menuItems[0].ID != "settings" || r.menuItems[0].Order != 90 || r.menuItems[0].Label != "Settings" {
		t.Fatalf("menu %+v", r.menuItems)
	}
	var sc []string
	for _, s := range r.shortcuts {
		sc = append(sc, s.ID+"="+s.Trigger)
	}
	want := []string{"open-settings=<Alt>s|<Control>comma", "zoom-in=<Control>plus|<Control>equal|<Control>KP_Add",
		"zoom-out=<Control>minus|<Control>KP_Subtract", "zoom-reset=<Control>0|<Control>KP_0"}
	if !slices.Equal(sc, want) {
		t.Fatalf("shortcuts %v", sc)
	}
	if len(r.startup) != 1 || r.startup[0].id != "settings-prefs" {
		t.Fatalf("startup %+v", r.startup)
	}
	if len(r.events[model.EventSettingsChanged]) != 1 {
		t.Fatal("event handler")
	}
	shots := ScreenshotActions()
	for _, n := range []string{"settings", "settings-general", "settings-account", "settings-security", "settings-privacy",
		"settings-chats", "settings-notifications", "settings-shortcuts", "settings-help", "settings-logout", "settings-zoom-130"} {
		if !slices.Contains(shots, n) {
			t.Errorf("screenshot action %q missing", n)
		}
	}
	// Nil hosts are inert.
	if settingsZoom(nil, 1) || settingsOpenShortcut(nil) {
		t.Fatal("nil host handled")
	}
}

func TestSettingsShortcutList(t *testing.T) {
	reg := []Shortcut{
		{ID: "zoom-in", Trigger: "<Control>plus|<Control>KP_Add"},
		{ID: "open-settings", Trigger: "<Alt>s|<Control>comma"},
		{ID: "call-answer", Trigger: "<Control><Shift>a"},
		{ID: "broken", Trigger: "|"},
	}
	s := model.DefaultSettings()
	label := func(l []settingsShortcut, name string) [][]string {
		for _, it := range l {
			if it.label == name {
				return it.keys
			}
		}
		return nil
	}
	l := settingsShortcutList(reg, s)
	var names []string
	for _, it := range l {
		names = append(names, it.label)
	}
	wantNames := []string{"Call answer", "Close page or panel", "New line", "Send message", "Settings", "Switch light and dark theme", "Zoom in"}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("names %v", names)
	}
	if k := label(l, "Send message"); !slices.EqualFunc(k, [][]string{{"Enter"}}, slices.Equal[[]string]) {
		t.Fatalf("send %v", k)
	}
	if k := label(l, "New line"); !slices.EqualFunc(k, [][]string{{"Shift", "Enter"}}, slices.Equal[[]string]) {
		t.Fatalf("newline %v", k)
	}
	s.EnterIsSend = false
	l = settingsShortcutList(reg, s)
	if k := label(l, "Send message"); !slices.EqualFunc(k, [][]string{{"Ctrl", "Enter"}}, slices.Equal[[]string]) {
		t.Fatalf("ctrl+enter send %v", k)
	}
	if k := label(l, "New line"); !slices.EqualFunc(k, [][]string{{"Enter"}}, slices.Equal[[]string]) {
		t.Fatalf("enter newline %v", k)
	}
	for id, w := range map[string]string{"zoom-out": "Zoom out", "zoom-reset": "Zoom reset", "x-y": "X y"} {
		if got := settingsShortcutLabel(id); got != w {
			t.Errorf("%s: %q", id, got)
		}
	}
}

func TestSettingsVersion(t *testing.T) {
	cases := []struct {
		version string
		want    string
	}{
		{"", "development build"},
		{"0.0.0", "development build"},
		{"1.2.3", "1.2.3"},
		{"2026.12.25+42", "2026.12.25+42"},
	}
	for _, c := range cases {
		h := &Host{u: &ui{opts: Options{Version: c.version}}}
		if got := settingsVersion(h); got != c.want {
			t.Errorf("%q: %q", c.version, got)
		}
	}
}

func TestInstalledUpdateChannel(t *testing.T) {
	for _, tc := range []struct {
		buildType string
		want      updater.Channel
	}{
		{"nightly", updater.ChannelNightly},
		{"release", updater.ChannelStable},
		{"snapshot", updater.ChannelStable},
	} {
		h := &Host{u: &ui{opts: Options{BuildType: tc.buildType}}}
		if got := installedUpdateChannel(h); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.buildType, got, tc.want)
		}
	}
}

// prefTestRig drives a settingsPrefs without GTK: saves are queued and
// run by the test, posts run at once.
type prefTestRig struct {
	h      *Host
	p      *settingsPrefs
	jobs   []func()
	toasts []string
	saves  []model.Settings
	errs   []error // results of the next saves, in order (nil = ok)
}

func newPrefTestRig(t *testing.T) *prefTestRig {
	t.Helper()
	r := &prefTestRig{}
	c := &Context{Ctx: context.Background(), Toast: func(s string) { r.toasts = append(r.toasts, s) }, Post: func(f func()) { f() }}
	r.h = c.Host()
	r.p = settingsPrefsOf(r.h)
	r.p.spawn = func(f func()) { r.jobs = append(r.jobs, f) }
	r.p.save = func(_ context.Context, s model.Settings) error {
		r.saves = append(r.saves, s)
		if len(r.errs) == 0 {
			return nil
		}
		err := r.errs[0]
		r.errs = r.errs[1:]
		return err
	}
	return r
}

// run runs the next queued save.
func (r *prefTestRig) run(t *testing.T) {
	t.Helper()
	if len(r.jobs) == 0 {
		t.Fatal("no save queued")
	}
	f := r.jobs[0]
	r.jobs = r.jobs[1:]
	f()
}

func setScale(p int) func(model.Settings) model.Settings {
	return func(s model.Settings) model.Settings { s.FontScale = p; return s }
}

func TestPrefsUpdateLatestWins(t *testing.T) {
	r := newPrefTestRig(t)
	var busy []string
	rec := func(name string) func(bool) {
		return func(b bool) { busy = append(busy, fmt.Sprintf("%s:%v", name, b)) }
	}
	r.p.Update(setScale(110), rec("a"))
	r.p.Update(setScale(120), rec("b"))
	r.p.Update(setScale(130), rec("c"))
	if r.h.Prefs().FontScale != 130 {
		t.Fatalf("applied %d", r.h.Prefs().FontScale)
	}
	if len(r.jobs) != 1 || !r.p.Busy() {
		t.Fatalf("%d saves started", len(r.jobs))
	}
	r.errs = []error{errors.New("boom")} // the first save fails…
	r.run(t)
	if r.h.Prefs().FontScale != 130 || !slices.Equal(r.toasts, []string{"Couldn't save the setting"}) {
		t.Fatalf("an earlier failure reverted a newer value: %d %v", r.h.Prefs().FontScale, r.toasts)
	}
	r.run(t) // …the latest one carries the change again
	if len(r.saves) != 2 || r.saves[0].FontScale != 110 || r.saves[1].FontScale != 130 {
		t.Fatalf("saves %+v", r.saves)
	}
	if r.p.Saved().FontScale != 130 || r.p.Busy() {
		t.Fatalf("saved %d busy %v", r.p.Saved().FontScale, r.p.Busy())
	}
	want := []string{"a:true", "b:true", "b:false", "c:true", "a:false", "c:false"}
	if !slices.Equal(busy, want) {
		t.Fatalf("busy %v, want %v", busy, want)
	}
	// A no-op change saves nothing.
	r.p.Update(setScale(130), nil)
	r.p.Update(nil, nil)
	if len(r.jobs) != 0 {
		t.Fatal("no-op update saved")
	}
}

func TestPrefsSaveFailureReverts(t *testing.T) {
	r := newPrefTestRig(t)
	var busy []bool
	r.errs = []error{fmt.Errorf("x: %w", model.ErrInvalid)}
	r.p.Update(func(s model.Settings) model.Settings { s.ReadReceipts = false; return s }, func(b bool) { busy = append(busy, b) })
	if r.h.Prefs().ReadReceipts {
		t.Fatal("not applied at once")
	}
	r.run(t)
	if !r.h.Prefs().ReadReceipts {
		t.Fatal("not reverted")
	}
	if !slices.Equal(r.toasts, []string{"That value isn't allowed"}) {
		t.Fatalf("toasts %v", r.toasts)
	}
	if !slices.Equal(busy, []bool{true, false}) {
		t.Fatalf("busy %v", busy)
	}
	// A custom error text.
	r.errs = []error{fmt.Errorf("x: %w", model.ErrUnsupported)}
	r.p.UpdateWith(func(s model.Settings) model.Settings { s.BlockUnknown = true; return s }, nil, blockUnknownSaveError)
	r.run(t)
	if r.h.Prefs().BlockUnknown || r.toasts[1] != settingsErrBlockUnknwn {
		t.Fatalf("block unknown: %v %v", r.h.Prefs().BlockUnknown, r.toasts)
	}
	// A stale completion is ignored.
	r.p.finished(&settingsSave{busy: func(bool) {}}, nil)
}

func TestPrefsExternalDuringSave(t *testing.T) {
	r := newPrefTestRig(t)
	r.p.Update(setScale(120), nil)
	ext := model.DefaultSettings()
	ext.MessageNotifications = false // flipped from the tray meanwhile
	r.p.external(ext)
	// Merged: our font scale stays, the tray's switch applies at once.
	if r.h.Prefs().FontScale != 120 || r.h.Prefs().MessageNotifications {
		t.Fatalf("not merged: %+v", r.h.Prefs())
	}
	r.p.loaded(ext) // a late load is ignored while busy
	if r.h.Prefs().FontScale != 120 {
		t.Fatal("load overrode")
	}
	r.errs = []error{errors.New("boom")}
	r.run(t)
	// The failure undoes only our change; the merged follow-up save has
	// nothing left to write (it equals the saved, external state).
	if r.h.Prefs().MessageNotifications || r.h.Prefs().FontScale != 100 || len(r.jobs) != 0 || r.p.Busy() {
		t.Fatalf("reverted to %+v, %d saves queued", r.h.Prefs(), len(r.jobs))
	}
	// Idle: an external change applies.
	ext2 := ext
	ext2.Theme = "dark"
	r.p.external(ext2)
	if r.h.Prefs().Theme != "dark" || r.p.Saved().Theme != "dark" {
		t.Fatal("external not applied")
	}
	r.p.external(ext2) // equal: nothing to do
	ext3 := ext2
	ext3.FontScale = 90
	r.p.loaded(ext3)
	if r.h.Prefs().FontScale != 90 {
		t.Fatal("load not applied")
	}
}

func TestPrefsExternalMergedIntoSaves(t *testing.T) {
	r := newPrefTestRig(t)
	// Only a save running: the tray's change is saved after it, so the
	// running save does not overwrite it.
	r.p.Update(setScale(120), nil)
	tray := model.DefaultSettings()
	tray.MessageNotifications = false
	r.p.external(tray)
	r.run(t)
	if len(r.jobs) != 1 {
		t.Fatalf("follow-up saves %d", len(r.jobs))
	}
	r.run(t)
	last := r.saves[len(r.saves)-1]
	if last.FontScale != 120 || last.MessageNotifications {
		t.Fatalf("last save %+v", last)
	}
	if r.p.Busy() || r.p.Saved().MessageNotifications || r.h.Prefs().MessageNotifications {
		t.Fatal("state")
	}

	// A queued change that undid the running save's value: the running
	// save's echo must not be taken as an outside change.
	r.p.Update(setScale(110), nil)
	r.p.Update(setScale(120), nil)
	r.p.external(r.p.inFlight.s)
	if r.h.Prefs().FontScale != 120 || r.p.pending.s.FontScale != 120 {
		t.Fatalf("echo merged: %d", r.h.Prefs().FontScale)
	}
	r.run(t)
	r.run(t)

	// Our own save's echo merges nothing and queues nothing.
	r.p.Update(setScale(130), nil)
	echo := r.p.inFlight.s
	r.p.external(echo)
	if r.p.pending != nil {
		t.Fatal("echo queued a save")
	}
	r.run(t)

	// A save waiting: the outside change goes into it; a field both
	// changed keeps ours.
	r.p.Update(setScale(80), nil)
	r.p.Update(func(s model.Settings) model.Settings { s.Theme = "dark"; return s }, nil)
	out := r.p.Saved()
	out.Theme = "light"      // conflicts with ours: ours wins
	out.ShowPreviews = false // untouched by us: taken
	r.p.external(out)
	if r.p.pending == nil || r.p.pending.s.Theme != "dark" || r.p.pending.s.ShowPreviews || r.h.Prefs().ShowPreviews {
		t.Fatalf("pending %+v", r.p.pending)
	}
	r.run(t)
	r.run(t)
	last = r.saves[len(r.saves)-1]
	if last.Theme != "dark" || last.ShowPreviews || last.FontScale != 80 {
		t.Fatalf("last save %+v", last)
	}
}

func TestPrefsFailureKeepsQueuedChange(t *testing.T) {
	r := newPrefTestRig(t)
	var busy []bool
	r.errs = []error{fmt.Errorf("x: %w", model.ErrUnsupported)}
	r.p.UpdateWith(func(s model.Settings) model.Settings { s.BlockUnknown = true; return s }, func(b bool) { busy = append(busy, b) }, blockUnknownSaveError)
	r.p.Update(func(s model.Settings) model.Settings { s.Theme = "dark"; return s }, nil)
	r.run(t) // the privacy save fails
	cur := r.h.Prefs()
	if cur.BlockUnknown || cur.Theme != "dark" {
		t.Fatalf("after failure: block %v theme %q", cur.BlockUnknown, cur.Theme)
	}
	if !slices.Equal(r.toasts, []string{settingsErrBlockUnknwn}) {
		t.Fatalf("toasts %v", r.toasts)
	}
	if r.p.pending != nil || r.p.inFlight == nil || r.p.inFlight.s.BlockUnknown || r.p.inFlight.s.Theme != "dark" {
		t.Fatal("the queued save must run without the failed change")
	}
	r.run(t)
	if s := r.p.Saved(); s.Theme != "dark" || s.BlockUnknown {
		t.Fatalf("saved %+v", s)
	}
	if !slices.Equal(busy, []bool{true, false}) {
		t.Fatalf("busy %v", busy)
	}
	// A queued change that re-set the failed field to another value keeps it.
	r.errs = []error{errors.New("boom")}
	r.p.Update(setScale(110), nil)
	r.p.Update(setScale(120), nil)
	r.run(t)
	if r.h.Prefs().FontScale != 120 {
		t.Fatalf("scale %d", r.h.Prefs().FontScale)
	}
	r.run(t)
}

func TestSettingsUndoAndDiff(t *testing.T) {
	base := model.DefaultSettings()
	failed := base
	failed.ReadReceipts = false
	failed.ThemeColors = model.ThemeColors{"g": {"l": "#fff"}}
	if d := settingsDiff(base, failed); len(d) != 2 {
		t.Fatalf("diff %v", d)
	}
	s := failed
	s.Theme = "dark"
	got := settingsUndo(s, base, failed, base)
	if !got.ReadReceipts || got.ThemeColors != nil || got.Theme != "dark" {
		t.Fatalf("undo %+v", got)
	}
	if settingsDiff(base, base) != nil {
		t.Fatal("equal diff")
	}
}

func TestPrefsWithoutService(t *testing.T) {
	var toasts []string
	c := &Context{Toast: func(s string) { toasts = append(toasts, s) }}
	h := c.Host()
	p := settingsPrefsOf(h)
	if p.svc != nil || p.save != nil {
		t.Fatal("service without a backend")
	}
	p.Update(setScale(120), nil)
	p.Update(setScale(130), nil)
	if h.Prefs().FontScale != 130 {
		t.Fatal("not applied")
	}
	if !slices.Equal(toasts, []string{"Settings can't be saved"}) {
		t.Fatalf("toasts %v", toasts)
	}
	p.settingsLoad() // no service: nothing
	if settingsPrefsOf(h) != p {
		t.Fatal("not one per host")
	}
}

func TestPrefsRestartNotice(t *testing.T) {
	r := newPrefTestRig(t)
	r.p.Update(func(s model.Settings) model.Settings { s.Language = "xx"; return s }, nil)
	r.p.Update(func(s model.Settings) model.Settings { s.Renderer = "gl"; return s }, nil)
	if len(r.toasts) != 0 {
		t.Fatalf("restart toast before the save: %v", r.toasts)
	}
	r.run(t)
	r.run(t)
	// A failed save shows no restart notice.
	r.errs = []error{errors.New("boom")}
	r.p.Update(func(s model.Settings) model.Settings { s.Language = "yy"; return s }, nil)
	r.run(t)
	want := []string{"Restart Whats4Linux to change the language", "Restart Whats4Linux to use the new renderer", "Couldn't save the setting"}
	if !slices.Equal(r.toasts, want) {
		t.Fatalf("toasts %v", r.toasts)
	}
}

// prefTestSvc is a model.SettingsService for the load path.
type prefTestSvc struct {
	s   model.Settings
	err error
}

func (f prefTestSvc) LoadSettings(context.Context) (model.Settings, error) { return f.s, f.err }
func (f prefTestSvc) SaveSettings(context.Context, model.Settings) error   { return nil }
func (f prefTestSvc) CustomCSS(context.Context) (string, error)            { return "", nil }
func (f prefTestSvc) SetCustomCSS(context.Context, string) error           { return nil }

func TestPrefsLoad(t *testing.T) {
	r := newPrefTestRig(t)
	s := model.DefaultSettings()
	s.Theme = "dark"
	r.p.svc = prefTestSvc{s: s}
	r.p.settingsLoad()
	r.run(t)
	if r.h.Prefs().Theme != "dark" {
		t.Fatal("loaded settings not applied")
	}
	r.p.svc = prefTestSvc{err: errors.New("io")}
	r.p.settingsLoad()
	r.run(t)
	bad := model.DefaultSettings()
	bad.FontScale = 7
	r.p.svc = prefTestSvc{s: bad}
	r.p.settingsLoad()
	r.run(t)
	if r.h.Prefs().FontScale != 100 || r.h.Prefs().Theme != "dark" {
		t.Fatal("a failed or invalid load changed the settings")
	}
}

func TestPrefsDefaultSeams(t *testing.T) {
	// The production seams: a real goroutine and the Context's Post.
	done := make(chan func(), 1)
	c := &Context{Ctx: context.Background(), Post: func(f func()) { done <- f }}
	h := c.Host()
	p := newSettingsPrefs(h)
	p.save = func(context.Context, model.Settings) error { return nil }
	p.Update(setScale(90), nil)
	(<-done)()
	if p.Saved().FontScale != 90 {
		t.Fatal("not saved")
	}
	if p.Current().FontScale != 90 || p.ctx() != c.Ctx {
		t.Fatal("seams")
	}
	// Without Post the result is dropped: GTK never runs on the save
	// goroutine.
	q := newSettingsPrefs((&Context{}).Host())
	ran := false
	q.post(func() { ran = true })
	if ran || q.ctx() == nil {
		t.Fatal("fallback seams")
	}
}
