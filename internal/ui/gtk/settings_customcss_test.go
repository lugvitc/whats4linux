package gtkui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// advTestCSSErr asserts err is a *customCSSError at line:col whose
// message contains msg.
func advTestCSSErr(t *testing.T, css string, err error, line, col int, msg string) {
	t.Helper()
	var ce *customCSSError
	if !errors.As(err, &ce) {
		t.Fatalf("%q: err %v (%T), want a customCSSError", css, err, err)
	}
	if ce.Line != line || ce.Col != col || !strings.Contains(ce.Msg, msg) {
		t.Fatalf("%q: %d:%d %q, want %d:%d %q", css, ce.Line, ce.Col, ce.Msg, line, col, msg)
	}
}

func TestCustomCSSCheck(t *testing.T) {
	ok := []string{
		"",
		".bubble { color: red; }",
		"/* url (x) */ .a { color: red; }",
		`.a::after { content: "imports"; }`,
		".a { background-image: url(data:image/png;base64,iVBOR); }",
		`.a { background-image: url( "DATA:image/svg+xml,<svg/>" ); }`,
		`.a { background-image: url('data:,x'); }`,
		".a { -gtk-icon-source: -gtk-icontheme('edit'); }",
		".curl(x) { }", // an ident ending in url is not url(
		"@media (min-width: 1px) { .a { color: red; } }",
		"url (x)", // not a function token
		`.a { content: "unterminated`,
		"/* unterminated comment",
		"a {\r\n color: red;\r\n}\f\r",
		".a\\\n{}", // backslash-newline is not an escape
		"héllo { color: red; }",
	}
	for _, css := range ok {
		if err := customCSSCheck(css); err != nil {
			t.Errorf("customCSSCheck(%q) = %v", css, err)
		}
	}
	advTestCSSErr(t, "@import url(x.css);", customCSSCheck("@import url(x.css);"), 1, 1, "@import")
	advTestCSSErr(t, "", customCSSCheck(".a{}\n  @IMPORT \"x.css\";"), 2, 3, "@import")
	advTestCSSErr(t, "", customCSSCheck(`@\69mport "x.css";`), 1, 1, "@import")
	advTestCSSErr(t, "", customCSSCheck(`@\000069 mport "x";`), 1, 1, "@import") // escape + one whitespace
	advTestCSSErr(t, "", customCSSCheck(".a { background: url(file:///dev/zero); }"), 1, 18, "data:")
	advTestCSSErr(t, "", customCSSCheck(".a {\n\tbackground: URL(\"/home/u/x.png\");\n}"), 2, 14, "data:")
	advTestCSSErr(t, "", customCSSCheck(`.a { background: u\72l(x.png); }`), 1, 18, "data:")
	advTestCSSErr(t, "", customCSSCheck(`.a { background: u\rl(x.png); }`), 1, 18, "data:")
	advTestCSSErr(t, "", customCSSCheck(`.a { background: url(d\61ta:x); }`), 1, 18, "data:")
	advTestCSSErr(t, "", customCSSCheck(".a { background: image(url(x.png)); }"), 1, 24, "data:")
	advTestCSSErr(t, "", customCSSCheck(".a { background: -gtk-scaled(url(data:,a), url(b.png)); }"), 1, 44, "data:")
	advTestCSSErr(t, "", customCSSCheck("é.a { background: url(http://x/y.png); }"), 1, 19, "data:")
	advTestCSSErr(t, "", customCSSCheck(".a { background: url("), 1, 18, "data:")
	advTestCSSErr(t, "", customCSSCheck("\"a\\\"b\" .a { background: url(x); }"), 1, 25, "data:")
	advTestCSSErr(t, "", customCSSCheck("url(\"x\\\"y\")"), 1, 1, "data:")

	// GTK reads @import targets while it parses, before errors are
	// reported: the scanner must see the same newlines GTK does (CSS
	// Syntax §3.3: CR, FF and CRLF are newlines), or a string it thinks
	// is open hides an @import GTK reads.
	for name, c := range map[string]struct {
		css       string
		line, col int
	}{
		"cr ends a string":          {"a { color: \"x\r; } @import \"file:///dev/zero\"; /*\" */", 2, 5},
		"ff ends a string":          {"a { color: \"x\f; } @import \"file:///dev/zero\"; /*\" */", 2, 5},
		"backslash crlf":            {"a { b: \"x\\\r\n\" } @import \"file:///dev/zero\"; /*\" */", 2, 5},
		"backslash cr":              {"a { b: \"x\\\r\" } @import \"file:///dev/zero\"; /*\" */", 2, 5},
		"backslash ff":              {"a { b: \"x\\\f\" } @import \"file:///dev/zero\"; /*\" */", 2, 5},
		"single quote cr":           {"a { color: 'x\r; } @import 'file:///dev/zero'; /*' */", 2, 5},
		"crlf line count":           {"a {}\r\n\r\n@import 'x';", 3, 1},
		"mixed newlines":            {"a{}\r\nb{}\rc{}\fd{}\n@import 'x';", 5, 1},
		"cr inside a comment":       {"/* a\r b */ @import 'x';", 2, 7},
		"unterminated comment cr":   {"a { content: \"/*\r\"; } @import 'x';", 2, 6}, // guard: inside a string
		"escaped newline in string": {"a { b: \"\\\r\n\\\f\"; } .c { background: url(file:///dev/zero); }", 3, 23},
		"escaped newline in url":    {"a { background: url(\"data:,x\\\r\n\") url(\"x\\\f\"); }", 2, 4},
	} {
		advTestCSSErr(t, name, customCSSCheck(c.css), c.line, c.col, "")
	}
	// GTK (unlike the CSS spec) continues a name across backslash+newline
	// (reviewer probe zz_rv2_test.go, verified against GTK 4.24).
	for _, css := range []string{
		"@imp\\\nort 'file:///dev/zero';",
		"@imp\\\r\nort 'file:///dev/zero';",
		"@imp\\\rort 'file:///dev/zero';",
		"@imp\\\fort 'file:///dev/zero';",
		"@i\\\nmport 'file:///dev/zero';",
		"@\\\nimport 'file:///dev/zero';",
		"@i\\\nm\\\np\\\no\\\nr\\\nt 'file:///dev/zero';",
		"a { background-image: ur\\\nl(file:///dev/zero); }",
		"a { background-image: u\\\nrl(\"file:///dev/zero\"); }",
		"a { background-image: \\75\\\nrl(x); }",
		"a { background-image: \\u\\072 \\\n\\06C\t(x); }",
	} {
		if err := customCSSCheck(css); err == nil {
			t.Errorf("%q passed", css)
		}
		// Both checks refuse it on their own.
		norm := customCSSNormalize(css)
		if customCSSScan(norm) == nil || customCSSGuard(norm) == nil {
			t.Errorf("%q: scan %v guard %v", css, customCSSScan(norm), customCSSGuard(norm))
		}
	}

	// Second line of defence (independent of the tokenizer): @import or a
	// non-data url( anywhere, comments and strings included, after escape
	// decoding — fail closed.
	for name, css := range map[string]string{
		"import in a comment":        "/* @import url(x.css); */ .a { color: red; }",
		"import in a string":         `.a::after { content: "@import url(x)"; }`,
		"escaped import in a string": `.a::after { content: "@\69mport"; }`,
		"url in a string":            `.a { content: 'url(file:///x)'; }`,
		"url in a comment":           "/* url(file:///etc/passwd) */",
		"unterminated comment":       "/* unterminated comment @import",
		"escaped url in a string":    `.a { content: "\75 rl(x)"; }`,
	} {
		if err := customCSSCheck(css); err == nil {
			t.Errorf("%s: %q passed", name, css)
		}
	}
	// The guard alone, so it is tested independently of the scanner.
	for css, ok := range map[string]bool{
		"":                    true,
		"a { color: red }":    true,
		".curl(x) {}":         true, // ident "curl"
		"-url(x)":             true, // ident "-url"
		"url (x)":             true,
		"url(data:,x)":        true,
		"URL(  'DATA:,x')":    true,
		"url(\"d\\61ta:,x\")": true, // decoded "data:" (the scanner still refuses it)
		"imports":             true,
		"@IMPORT":             false,
		"@\\69mport":          false,
		"@\\000069 mport":     false,
		"@\\import":           false,
		"/* @import */":       false,
		"url(x)":              false,
		"a url(x)":            false,
		"/**/url(x)":          false,
		"u\\72l(x)":           false,
		"\\55RL(x)":           false,
		"url(":                false,
		"url(\"":              false,
		"x\\\nurl(x)":         true, // GTK joins the name: "xurl("
		"x \\\nurl(x)":        false,
		"@imp\\\nort":         false,
		"u\\\nrl(x)":          false,
		"\\\\\\\n\nurl(x)":    false, // cascading drops
		"url(\"\"data:x)":     false, // one quote only
		"da\\\nta":            true,
		"\\61url(x)":          true, // ident "aurl"
		"url(\"\\64 ata:x\")": true,
		"url(\"\\64ata:x\")":  false, // one escape: \64a (U+064A)
	} {
		e := customCSSGuard(customCSSNormalize(css))
		if (e == nil) != ok {
			t.Errorf("customCSSGuard(%q) = %v, want ok=%v", css, e, ok)
		}
	}
	if e := customCSSGuard("a {}\n  /* @import */"); e == nil || e.Line != 2 || e.Col != 6 || !strings.Contains(e.Msg, "comment") {
		t.Fatalf("guard position %+v", e)
	}
	if e := customCSSGuard("a\n\\75 rl(x)"); e == nil || e.Line != 2 || e.Col != 1 || !strings.Contains(e.Msg, "data:") {
		t.Fatalf("guard url position %+v", e)
	}

	// Not text.
	for _, bad := range []string{"\xff\xfe", "a\x00b", ".a{}\x00"} {
		advTestCSSErr(t, bad, customCSSCheck(bad), 0, 0, "plain text")
	}
	// Size: exactly the limit is fine, one byte more is not.
	at := strings.Repeat("a", model.MaxCustomCSS)
	if err := customCSSCheck(at); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	advTestCSSErr(t, "huge", customCSSCheck(at+"a"), 0, 0, "too large")
	if got := customCSSErrorText(customCSSCheck(at + "a")); !strings.Contains(got, "1025 KiB") || !strings.Contains(got, "1024 KiB") {
		t.Fatalf("size text %q", got)
	}
}

func TestCustomCSSNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"":              "",
		"a\r\nb":        "a\nb",
		"a\rb":          "a\nb",
		"a\fb":          "a\nb",
		"a\r\r\nb\n\fc": "a\n\nb\n\nc",
		"a\x00b":        "a\uFFFDb",
		"\r":            "\n",
		"é\r\n":         "é\n",
	} {
		if got := customCSSNormalize(in); got != want {
			t.Errorf("customCSSNormalize(%q) = %q, want %q", in, got, want)
		}
	}
	// Idempotent; GTK and the scanner get the same text.
	s := "a\r\nb\rc\fd\x00"
	if customCSSNormalize(customCSSNormalize(s)) != customCSSNormalize(s) {
		t.Fatal("not idempotent")
	}
	l := advTestSeamLayers(t)
	if err := customCSSApply(nil, "a {\r\n color: red;\f}"); err != nil {
		t.Fatal(err)
	}
	if l.set[customCSSLayer] != "a {\n color: red;\n}" {
		t.Fatalf("layer got %q", l.set[customCSSLayer])
	}
}

func TestCustomCSSDecodeEscape(t *testing.T) {
	for in, want := range map[string]rune{
		`\41`:      'A',
		`\000041x`: 'A',
		`\41 x`:    'A',
		`\0`:       0xfffd,
		`\110000`:  0xfffd,
		`\d800`:    0xfffd,
		`\z`:       'z',
	} {
		rs := []rune(in)
		r, n := customCSSDecodeEscape(rs, 0)
		if r != want || n <= 1 {
			t.Errorf("%q: %U (%d)", in, r, n)
		}
	}
	if r, n := customCSSDecodeEscape([]rune(`\41 x`), 0); r != 'A' || n != 4 {
		t.Fatalf("trailing space consumed: %U %d", r, n)
	}
	if r, n := customCSSDecodeEscape([]rune(`\`), 0); r != 0xfffd || n != 1 {
		t.Fatalf("lone backslash: %U %d", r, n)
	}
}

func TestCustomCSSParseError(t *testing.T) {
	err := customCSSParseError(errors.New(`css layer "custom": 3:5: No property named "colr"; 4:1: Expected a valid selector`))
	advTestCSSErr(t, "parse", err, 3, 5, `No property named "colr"`)
	var ce *customCSSError
	errors.As(err, &ce)
	if ce.More != 1 {
		t.Fatalf("more %d", ce.More)
	}
	if got := customCSSErrorText(err); got != `Line 3, column 5: No property named "colr" (1 more error)` {
		t.Fatalf("text %q", got)
	}
	err = customCSSParseError(errors.New(`css layer "custom": 1:2: a; b; 2:2: c; 3:3: d`))
	advTestCSSErr(t, "semicolons", err, 1, 2, "a; b")
	if got := customCSSErrorText(err); !strings.HasSuffix(got, "(2 more errors)") {
		t.Fatalf("text %q", got)
	}
	err = customCSSParseError(errors.New("weird"))
	advTestCSSErr(t, "no position", err, 0, 0, "weird")
	if got := customCSSErrorText(err); got != "weird" {
		t.Fatalf("text %q", got)
	}
	if customCSSParseError(nil) != nil {
		t.Fatal("nil error")
	}
	if got := customCSSErrorText(errors.New("plain")); got != "plain" {
		t.Fatalf("plain %q", got)
	}
	if customCSSErrorText(nil) != "" {
		t.Fatal("nil text")
	}
	if (&customCSSError{Line: 2, Col: 3, Msg: "m"}).Error() != "custom CSS 2:3: m" || (&customCSSError{Msg: "m"}).Error() != "custom CSS: m" {
		t.Fatal("Error()")
	}
}

// advTestLayers records customCSSSetLayer calls; fail makes a layer
// refuse (as a GTK parse error would).
type advTestLayers struct {
	set  map[string]string
	log  []string
	fail error
}

func advTestSeamLayers(t *testing.T) *advTestLayers {
	t.Helper()
	l := &advTestLayers{set: map[string]string{}}
	prev := customCSSSetLayer
	customCSSSetLayer = func(_ *Host, name, css string) error {
		l.log = append(l.log, name)
		if l.fail != nil && css != "" {
			return l.fail
		}
		if css == "" {
			delete(l.set, name)
		} else {
			l.set[name] = css
		}
		return nil
	}
	t.Cleanup(func() { customCSSSetLayer = prev })
	return l
}

func TestCustomCSSParseErrorKeepsLayer(t *testing.T) {
	l := advTestSeamLayers(t)
	if err := customCSSApply(nil, ".a { color: red; }"); err != nil {
		t.Fatal(err)
	}
	l.fail = fmt.Errorf(`css layer "custom": 1:6: No property named "colr"`)
	err := customCSSApply(nil, ".a { colr: red; }")
	advTestCSSErr(t, "bad", err, 1, 6, "colr")
	if l.set[customCSSLayer] != ".a { color: red; }" {
		t.Fatalf("layer %q", l.set[customCSSLayer])
	}
	// Blocked CSS never reaches GTK.
	n := len(l.log)
	advTestCSSErr(t, "import", customCSSApply(nil, "@import 'x';"), 1, 1, "@import")
	advTestCSSErr(t, "nul", customCSSApply(nil, "a\x00"), 0, 0, "plain text")
	if len(l.log) != n || l.set[customCSSLayer] != ".a { color: red; }" {
		t.Fatalf("blocked CSS reached the layer: %v", l.log)
	}
	// Blank CSS removes the layer.
	l.fail = nil
	if err := customCSSApply(nil, " \n\t"); err != nil || l.set[customCSSLayer] != "" {
		t.Fatalf("blank: %v %q", err, l.set[customCSSLayer])
	}
}

func TestSafeCSSEnv(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, " YES ": true, "on": true, "0": false, "": false, "no": false, "2": false} {
		got := customCSSSafe(func(k string) (string, bool) {
			if k != envSafeCSS {
				t.Fatalf("looked up %q", k)
			}
			return v, true
		})
		if got != want {
			t.Errorf("%s=%q: %v", envSafeCSS, v, got)
		}
	}
	if customCSSSafe(func(string) (string, bool) { return "", false }) {
		t.Fatal("unset is safe")
	}
	if customCSSSafe(nil) {
		t.Fatal("nil lookup")
	}
	if envSafeCSS != "WHATS4LINUX_SAFE_CSS" {
		t.Fatal(envSafeCSS)
	}
}

// advTestClock is a fake one-shot timer source.
type advTestClock struct {
	now    time.Duration
	timers []*advTestTimer
}

type advTestTimer struct {
	at        time.Duration
	f         func()
	cancelled bool
	fired     bool
}

func (c *advTestClock) after(d time.Duration, f func()) func() {
	tm := &advTestTimer{at: c.now + d, f: f}
	c.timers = append(c.timers, tm)
	return func() { tm.cancelled = true }
}

func (c *advTestClock) advance(d time.Duration) {
	c.now += d
	for _, tm := range c.timers {
		if !tm.cancelled && !tm.fired && tm.at <= c.now {
			tm.fired = true
			tm.f()
		}
	}
}

func (c *advTestClock) live() int {
	n := 0
	for _, tm := range c.timers {
		if !tm.cancelled && !tm.fired {
			n++
		}
	}
	return n
}

func TestCustomCSSDebounce(t *testing.T) {
	clk := &advTestClock{}
	d := &customCSSDebouncer{delay: customCSSDebounceDelay, after: clk.after}
	if customCSSDebounceDelay != 300*time.Millisecond {
		t.Fatal(customCSSDebounceDelay)
	}
	runs := 0
	f := func() { runs++ }
	d.Trigger(f)
	clk.advance(200 * time.Millisecond)
	d.Trigger(f) // a keystroke restarts the wait
	clk.advance(200 * time.Millisecond)
	if runs != 0 || !d.Pending() || clk.live() != 1 {
		t.Fatalf("early: runs %d pending %v live %d", runs, d.Pending(), clk.live())
	}
	clk.advance(100 * time.Millisecond)
	if runs != 1 || d.Pending() || clk.live() != 0 {
		t.Fatalf("after 300 ms: runs %d pending %v", runs, d.Pending())
	}
	// Stop cancels a pending run (Revert while a preview is pending).
	d.Trigger(f)
	d.Stop()
	d.Stop()
	clk.advance(time.Second)
	if runs != 1 || d.Pending() {
		t.Fatalf("stopped: runs %d", runs)
	}
	// A run may re-trigger itself.
	again := true
	var g func()
	g = func() {
		runs++
		if again {
			again = false
			d.Trigger(g)
		}
	}
	d.Trigger(g)
	clk.advance(300 * time.Millisecond)
	clk.advance(300 * time.Millisecond)
	if runs != 3 || d.Pending() {
		t.Fatalf("re-trigger: runs %d", runs)
	}
	// No timer source: runs at once.
	var z customCSSDebouncer
	z.Trigger(f)
	if runs != 4 || z.Pending() {
		t.Fatalf("no clock: %d", runs)
	}
	z.Trigger(nil)
}

func TestCustomCSSSizeText(t *testing.T) {
	if customCSSSizeText(0) != "" || customCSSSizeText(model.MaxCustomCSS*9/10) != "" {
		t.Fatal("counter below 90 %")
	}
	if got := customCSSSizeText(model.MaxCustomCSS*9/10 + 1); got != "922 KiB of 1024 KiB" {
		t.Fatalf("at 90 %%: %q", got)
	}
	if got := customCSSSizeText(model.MaxCustomCSS + 1); got != "1025 KiB of 1024 KiB" {
		t.Fatalf("over: %q", got)
	}
}

func TestCustomCSSLayerOrder(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"font-scale", "custom", "theme-colors"}, []string{"font-scale", "theme-colors", "custom"}},
		{[]string{"custom", "theme-colors-draft", "theme-colors", "x"}, []string{"x", "theme-colors", "theme-colors-draft", "custom"}},
		{[]string{"font-scale", "theme-colors", "custom"}, []string{"font-scale", "theme-colors", "custom"}},
		{nil, nil},
		{[]string{"a"}, []string{"a"}},
	} {
		got, moved := customCSSOrdered(c.in)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%v → %v, want %v", c.in, got, c.want)
		}
		if moved != (fmt.Sprint(c.in) != fmt.Sprint(c.want)) {
			t.Errorf("%v: moved %v", c.in, moved)
		}
	}
}

func TestCustomCSSStateOutlivesExt(t *testing.T) {
	h := &Host{}
	st := customCSSStateOf(h)
	st.committed = "x"
	h.resetExt() // logout
	if customCSSStateOf(h) != st || customCSSStateOf(h).committed != "x" {
		t.Fatal("state dropped with Host.Ext")
	}
	if customCSSStateOf(&Host{}) == st {
		t.Fatal("hosts share state")
	}
	if customCSSStateOf(nil) == nil {
		t.Fatal("nil host")
	}
	t.Cleanup(func() { delete(customCSSStates, h) })
}

func TestCustomCSSDisplayAndHex(t *testing.T) {
	if got := customCSSDisplay("a\x00b\xffc"); got != "a�b�c" {
		t.Fatalf("display %q", got)
	}
	if customCSSDisplay(".a{}") != ".a{}" {
		t.Fatal("valid text changed")
	}
	if customCSSHex('F') != 15 || customCSSHex('a') != 10 || customCSSHex('9') != 9 || customCSSHex('g') != -1 {
		t.Fatal("hex")
	}
	// An escape at the very end of a string, and an uppercase hex escape.
	if err := customCSSCheck(`.a { content: "x\`); err != nil {
		t.Fatal(err)
	}
	advTestCSSErr(t, "", customCSSCheck(`.a { background: \55RL(x); }`), 1, 18, "data:")
}

func TestCustomCSSIdleStatus(t *testing.T) {
	st := &customCSSState{}
	e := &customCSSEditor{st: st}
	if e.idleStatus("") != "" || e.idleStatus("  \n") != "" {
		t.Fatal("blank")
	}
	st.committed = ".a{}"
	if e.idleStatus(".a{}") != customCSSApplied {
		t.Fatal("applied")
	}
	// Refused at startup: the GTK error is shown for the saved text.
	st.saved = ".a{colr:red}"
	st.err = &customCSSError{Line: 1, Col: 4, Msg: "No property"}
	if got := e.idleStatus(".a{colr:red}"); got != "Line 1, column 4: No property" {
		t.Fatalf("startup error %q", got)
	}
	if got := e.idleStatus("@import 'x';"); !strings.Contains(got, "@import") {
		t.Fatalf("blocked %q", got)
	}
	if got := e.idleStatus(".b{}"); got != customCSSToastStartErr {
		t.Fatalf("not committed %q", got)
	}
	st.safe = true
	if got := e.idleStatus(".a{colr:red}"); got != customCSSSafeStatus {
		t.Fatalf("safe %q", got)
	}
}

func TestCustomCSSEditable(t *testing.T) {
	for s, want := range map[string]int{
		"":             0,
		"abc":          3,
		"a\nbcd\r\nef": 3,
		"a\fbcdef":     5,
		"ab\n":         2,
		"é\n":          2,
	} {
		if got := customCSSLongestLine(s); got != want {
			t.Errorf("customCSSLongestLine(%q) = %d, want %d", s, got, want)
		}
	}
	if !customCSSEditable("") || !customCSSEditable(strings.Repeat("a", customCSSMaxEditLine)) {
		t.Fatal("editable at the limits")
	}
	if customCSSEditable(strings.Repeat("a", customCSSMaxEditLine+1)) {
		t.Fatal("long line editable")
	}
	line := strings.Repeat("a", 1000) + "\n"
	if customCSSEditable(strings.Repeat(line, model.MaxCustomCSS/len(line)+1)) {
		t.Fatal("over the size limit editable")
	}
}

// TestCustomCSSCheckLinear: the checks run at every startup and preview
// on the main thread; adversarial 1 MiB inputs must stay fast.
func TestCustomCSSCheckLinear(t *testing.T) {
	limit := time.Duration(csTestSlowdown) * 200 * time.Millisecond
	fill := func(unit string) string {
		return strings.Repeat(unit, model.MaxCustomCSS/len(unit))
	}
	for name, css := range map[string]string{
		"url(data)":         fill("url(data:,)"),
		"curl(":             fill("curl("),
		"backslash newline": fill("\\\n"),
		"backslash pairs":   fill("\\\\\n"),
		"at signs":          fill("@"),
		"u":                 fill("u"),
		"escapes":           fill("\\75 "),
		"comments":          fill("/**/"),
		"strings":           fill("\"a\""),
		"open string":       "\"" + fill("a"),
		"multibyte":         fill("é😀"),
	} {
		start := time.Now()
		customCSSCheck(css)
		if d := time.Since(start); d > limit {
			t.Errorf("%s: %v (limit %v)", name, d, limit)
		}
	}
}

func BenchmarkCustomCSSGuard(b *testing.B) {
	css := strings.Repeat("curl(url(data:,)", model.MaxCustomCSS/16)
	for b.Loop() {
		customCSSGuard(css)
	}
}
