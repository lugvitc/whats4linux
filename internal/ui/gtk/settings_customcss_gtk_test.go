// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// advDiffPNG is a valid 1×1 PNG: GTK loads url() images while it parses.
const advDiffPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// advDiffMarker is the rule of the imported sheet.
const advDiffMarker = "w4ldiffmarker"

// advDiffGTK loads css into a fresh provider and reports whether GTK
// imported the marker sheet, loaded an image, or kept a file url() for
// later (a custom property or var() fallback is resolved when a widget is
// styled, not while parsing). A sheet using prefers-color-scheme is also
// loaded with the dark scheme (GTK >= 4.20 evaluates the query while
// parsing).
func advDiffGTK(css string) (imported, loaded, deferred bool) {
	providers := []*gtk.CSSProvider{gtk.NewCSSProvider()}
	if strings.Contains(css, "prefers-color-scheme") {
		dark := gtk.NewCSSProvider()
		if dark.ObjectProperty(advDiffSchemeProp) != glib.InvalidValue {
			setEnumProperty(dark, advDiffSchemeProp, schemeDark)
			providers = append(providers, dark)
		}
	}
	for _, p := range providers {
		loadCSSChecked(p, css)
		out := p.String()
		imported = imported || strings.Contains(out, advDiffMarker)
		loaded = loaded || strings.Contains(out, "/* FIXME */") || strings.Contains(out, "invalid image")
		deferred = deferred || advDiffDeferredRe.MatchString(out)
	}
	return imported, loaded, deferred
}

// advDiffSchemeProp is GtkCssProvider's colour scheme (GTK >= 4.20).
const advDiffSchemeProp = "prefers-color-scheme"

// advDiffDeferredRe finds a url() of a file kept unparsed in GTK's
// serialisation (a custom property value or a var() fallback).
var advDiffDeferredRe = regexp.MustCompile(`(?i)(^|[^a-z0-9_\-\\])url\(\s*['"]?file:`)

// advDiffNewlines are every newline form GTK knows.
var advDiffNewlines = []string{"\n", "\r\n", "\r", "\f"}

// advDiffMutate spells word with random escapes, case, comments and
// backslash+newline breaks.
func advDiffMutate(r *rand.Rand, word string) string {
	var b strings.Builder
	for _, c := range word {
		switch r.IntN(24) {
		case 0, 1, 2:
			b.WriteString("\\" + advDiffNewlines[r.IntN(len(advDiffNewlines))])
		case 3:
			b.WriteString("/**/")
		}
		switch r.IntN(5) {
		case 0, 1: // literal, random case
			if r.IntN(2) == 0 {
				c = unicode.ToUpper(c)
			}
			b.WriteRune(c)
		case 2, 3: // hex escape, 1..6 digits, trailing whitespace or not
			hex := fmt.Sprintf("%x", c)
			if r.IntN(2) == 0 {
				hex = strings.ToUpper(hex)
			}
			if w := len(hex) + r.IntN(7-len(hex)); w > len(hex) {
				hex = strings.Repeat("0", w-len(hex)) + hex
			}
			b.WriteString("\\" + hex)
			switch r.IntN(4) {
			case 0:
				b.WriteString(" ")
			case 1:
				b.WriteString("\t")
			case 2:
				b.WriteString(advDiffNewlines[r.IntN(len(advDiffNewlines))])
			default: // none: the next character may extend the escape
			}
		case 4: // \c (an identity escape, unless c is a hex digit)
			b.WriteString("\\" + string(c))
		}
	}
	return b.String()
}

// advDiffContexts wrap a statement: plain, after rules and comments,
// after strings that GTK ends (or not) at a newline, in a block.
var advDiffContexts = []struct{ pre, post string }{
	{"", ""},
	{"a {}\n", ""},
	{"/* c */", ""},
	{"a { b: \"x\n\"; }\n", ""},
	{"a { b: \"x\r; }\n", ""},
	{"a { b: \"x\\\r\n\"; }\n", ""},
	{"a { b: 'x\f'; }\n", ""},
	{"@media screen {\n", "\n}"},
	{"@media (prefers-color-scheme: dark) {\n", "\n}"},
	{"@media (prefers-color-scheme: light) { a {}\n", "\n}"},
	{"a { content: \"", "\"; }"},
	{"/* ", " */"},
}

func TestCustomCSSCheckMatchesGTK(t *testing.T) {
	testUI(t)
	dir := t.TempDir()
	png, _ := base64.StdEncoding.DecodeString(advDiffPNG)
	sheet := filepath.Join(dir, "marker.css")
	image := filepath.Join(dir, "marker.png")
	if err := os.WriteFile(sheet, []byte("."+advDiffMarker+" { color: red; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, png, 0o600); err != nil {
		t.Fatal(err)
	}
	sheetURL, imageURL := "file://"+sheet, "file://"+image

	// The detector works.
	if imp, _, _ := advDiffGTK("@import url(" + sheetURL + ");"); !imp {
		t.Skip("GTK did not import the marker sheet; cannot compare")
	}
	if _, img, _ := advDiffGTK("label { background-image: url('" + imageURL + "'); }"); !img {
		t.Skip("GTK did not load the marker image; cannot compare")
	}
	if imp, img, def := advDiffGTK("label { background-image: none; } /* " + sheetURL + " */"); imp || img || def {
		t.Fatal("detector false positive")
	}
	if _, _, def := advDiffGTK(":root { --w: url(" + imageURL + "); }"); !def {
		t.Fatal("deferred detector")
	}
	if _, _, def := advDiffGTK("label { --w: xurl(" + imageURL + "); }"); def {
		t.Fatal("deferred detector: xurl(")
	}
	if _, img, _ := advDiffGTK("@media (prefers-color-scheme: dark) { label { background-image: url('" + imageURL + "'); } }"); !img {
		t.Log("GTK did not evaluate prefers-color-scheme: dark (GTK < 4.20)")
	}

	// Pinned (T7 review): a number or "-" continued across
	// backslash+newline into "url(" is no url() for GTK — it reports "Not
	// a valid image" and loads nothing — and customCSSCheck accepts it.
	for _, pre := range []string{"1", "-", "-1", "1.5", "1e3"} {
		for _, nl := range advDiffNewlines {
			css := "label { background-image: " + pre + "\\" + nl + "url(" + imageURL + "); }"
			for _, c := range []string{css, customCSSNormalize(css)} {
				if imp, img, def := advDiffGTK(c); imp || img || def {
					t.Errorf("GTK read %q (import %v image %v deferred %v)", c, imp, img, def)
				}
			}
			if err := customCSSCheck(css); err != nil {
				t.Errorf("customCSSCheck(%q) = %v", css, err)
			}
		}
	}

	r := rand.New(rand.NewPCG(7, 2026))
	targets := func(u string) []string {
		return []string{"'" + u + "'", "\"" + u + "\"", "url(" + u + ")", "url('" + u + "')", " url( \"" + u + "\" )"}
	}
	// wrapImage wraps a url( function the ways GTK takes an image, directly
	// or through a custom property (resolved when a widget is styled).
	wrapImage := func(fn string) string {
		switch r.IntN(8) {
		case 1:
			fn = "-gtk-scaled(" + fn + ")"
		case 2:
			fn = "image(" + fn + ")"
		case 3:
			fn = "cross-fade(50% " + fn + ", " + fn + ")"
		case 4:
			return ":root { --w4l: " + fn + "; } label { background-image: var(--w4l); }"
		case 5:
			return "label { --w4l: " + fn + "; background-image: var(--w4l); }"
		case 6:
			return "label { background-image: var(--w4l-none, " + fn + "); }"
		}
		return "label { background-image: " + fn + "; }"
	}
	const n = 15000
	var imports, loads, deferrals, dataLoads int
	var failures []string
	fail := func(f string, args ...any) {
		if len(failures) < 15 {
			failures = append(failures, fmt.Sprintf(f, args...))
		}
	}
	for i := range n {
		ctx := advDiffContexts[r.IntN(len(advDiffContexts))]
		var body string
		data := false
		switch i % 3 {
		case 0:
			ts := targets(sheetURL)
			sep := []string{" ", "", "\t", "\n", "/**/"}[r.IntN(5)]
			body = advDiffMutate(r, "@import") + sep + ts[r.IntN(len(ts))] + ";"
			switch r.IntN(4) {
			case 0: // the url( of the target mutated too
				body = advDiffMutate(r, "@import") + " " + advDiffMutate(r, "url(") + sheetURL + ");"
			case 1: // a var() target (GTK cannot resolve it while parsing)
				body = ":root { --w4l: url(" + sheetURL + "); }\n" + advDiffMutate(r, "@import") + " var(--w4l, url(" + sheetURL + "));"
			}
		case 1:
			arg := []string{imageURL, "'" + imageURL + "'", "\"" + imageURL + "\"", " " + imageURL + " "}[r.IntN(4)]
			body = wrapImage(advDiffMutate(r, "url(") + arg + ")")
		default: // data: images are allowed and must stay so
			data = true
			u := "data:image/png;base64," + advDiffPNG
			arg := []string{u, "'" + u + "'", "\"" + u + "\"", " " + u + " "}[r.IntN(4)]
			body = wrapImage(advDiffMutate(r, "url(") + arg + ")")
		}
		css := ctx.pre + body + ctx.post
		// GTK gets what we would install (normalised) — and the raw text,
		// which must not behave differently.
		impRaw, imgRaw, defRaw := advDiffGTK(css)
		impNorm, imgNorm, defNorm := advDiffGTK(customCSSNormalize(css))
		err := customCSSCheck(css)
		if data {
			// A data: image GTK loads from the installed text is
			// harmless: the check must not refuse it.
			if imgNorm {
				dataLoads++
				if err != nil {
					fail("GTK loads a data: image but customCSSCheck refused %q: %v", css, err)
				}
			}
			if impRaw || impNorm {
				fail("data: corpus imported %q", css)
			}
			continue
		}
		if !(impRaw || imgRaw || defRaw || impNorm || imgNorm || defNorm) {
			continue
		}
		switch {
		case impRaw || impNorm:
			imports++
		case imgRaw || imgNorm:
			loads++
		default:
			deferrals++
		}
		if err == nil {
			fail("GTK reads a file but customCSSCheck accepted %q (import raw/norm %v/%v, image %v/%v, deferred %v/%v)", css, impRaw, impNorm, imgRaw, imgNorm, defRaw, defNorm)
		}
	}
	t.Logf("%d variants: GTK imported %d, loaded an image for %d, deferred a file url() for %d, loaded a data: image for %d", n, imports, loads, deferrals, dataLoads)
	if imports < n/100 || loads < n/100 || deferrals < n/100 || dataLoads < n/100 {
		t.Fatalf("corpus too weak: %d imports, %d image loads, %d deferred, %d data: loads", imports, loads, deferrals, dataLoads)
	}
	for _, f := range failures {
		t.Error(f)
	}
}
