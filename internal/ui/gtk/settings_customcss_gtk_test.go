// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// advDiffPNG is a valid 1×1 PNG: GTK loads url() images while it parses.
const advDiffPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// advDiffMarker is the rule of the imported sheet.
const advDiffMarker = "w4ldiffmarker"

// advDiffGTK loads css into a fresh provider and reports whether GTK
// imported the marker sheet or loaded the marker image.
func advDiffGTK(css string) (imported, loaded bool) {
	p := gtk.NewCSSProvider()
	loadCSSChecked(p, css)
	out := p.String()
	return strings.Contains(out, advDiffMarker),
		strings.Contains(out, "/* FIXME */") || strings.Contains(out, "invalid image")
}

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
	if imp, _ := advDiffGTK("@import url(" + sheetURL + ");"); !imp {
		t.Skip("GTK did not import the marker sheet; cannot compare")
	}
	if _, img := advDiffGTK("label { background-image: url('" + imageURL + "'); }"); !img {
		t.Skip("GTK did not load the marker image; cannot compare")
	}
	if imp, img := advDiffGTK("label { background-image: none; } /* " + sheetURL + " */"); imp || img {
		t.Fatal("detector false positive")
	}

	r := rand.New(rand.NewPCG(7, 2026))
	targets := func(u string) []string {
		return []string{"'" + u + "'", "\"" + u + "\"", "url(" + u + ")", "url('" + u + "')", " url( \"" + u + "\" )"}
	}
	const n = 12000
	var imports, loads int
	var failures []string
	for i := range n {
		ctx := advDiffContexts[r.IntN(len(advDiffContexts))]
		var body string
		if i%2 == 0 {
			ts := targets(sheetURL)
			sep := []string{" ", "", "\t", "\n", "/**/"}[r.IntN(5)]
			body = advDiffMutate(r, "@import") + sep + ts[r.IntN(len(ts))] + ";"
			if r.IntN(3) == 0 { // the url( of the target mutated too
				body = advDiffMutate(r, "@import") + " " + advDiffMutate(r, "url(") + sheetURL + ");"
			}
		} else {
			arg := []string{imageURL, "'" + imageURL + "'", "\"" + imageURL + "\"", " " + imageURL + " "}[r.IntN(4)]
			fn := advDiffMutate(r, "url(") + arg + ")"
			switch r.IntN(4) {
			case 1:
				fn = "-gtk-scaled(" + fn + ")"
			case 2:
				fn = "image(" + fn + ")"
			case 3:
				fn = "cross-fade(50% " + fn + ", " + fn + ")"
			}
			body = "label { background-image: " + fn + "; }"
		}
		css := ctx.pre + body + ctx.post
		// GTK gets what we would install (normalised) — and the raw text,
		// which must not behave differently.
		impRaw, imgRaw := advDiffGTK(css)
		impNorm, imgNorm := advDiffGTK(customCSSNormalize(css))
		if !(impRaw || imgRaw || impNorm || imgNorm) {
			continue
		}
		if impRaw || impNorm {
			imports++
		} else {
			loads++
		}
		if customCSSCheck(css) == nil && len(failures) < 15 {
			failures = append(failures, fmt.Sprintf("%q (import raw/norm %v/%v, image %v/%v)", css, impRaw, impNorm, imgRaw, imgNorm))
		}
	}
	t.Logf("%d variants: GTK imported %d, loaded an image for %d", n, imports, loads)
	if imports < n/100 || loads < n/100 {
		t.Fatalf("corpus too weak: %d imports, %d image loads", imports, loads)
	}
	for _, f := range failures {
		t.Errorf("GTK reads a file but customCSSCheck accepted %s", f)
	}
}
