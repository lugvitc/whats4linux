package gtkui

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// A selector list mixing dark-theme selectors (".dark X") with others is
// either a dark-only rule missing a ".dark" prefix or a rule shared by both
// themes, which names every selector in both forms. Review (2026-12-13):
// ".dark entry.contact-share-search, text.contact-share-search" gave the
// light theme the dark theme's near-invisible white border.
func TestCSSDarkSelectorListsConsistent(t *testing.T) {
	comments := regexp.MustCompile(`(?s)/\*.*?\*/`)
	files, err := fs.Glob(cssFS, "css/*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("css files %v %v", files, err)
	}
	for _, f := range files {
		data, err := cssFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := comments.ReplaceAllString(string(data), "")
		for _, block := range strings.Split(src, "}") {
			head, _, ok := strings.Cut(block, "{")
			if !ok {
				continue
			}
			for _, bad := range inconsistentDark(head) {
				t.Errorf("%s: %q in %q", f, bad, strings.Join(strings.Fields(head), " "))
			}
		}
	}
}

// inconsistentDark returns the selectors of the selector list head that
// break the rule of TestCSSDarkSelectorListsConsistent.
func inconsistentDark(head string) []string {
	var sels []string
	set := map[string]bool{}
	dark := 0
	for _, s := range strings.Split(head, ",") {
		s = strings.Join(strings.Fields(s), " ")
		if s == "" || strings.HasPrefix(s, "@") {
			continue
		}
		sels = append(sels, s)
		set[s] = true
		if strings.HasPrefix(s, ".dark ") {
			dark++
		}
	}
	if dark == 0 || dark == len(sels) {
		return nil
	}
	var bad []string
	for _, s := range sels {
		if light, ok := strings.CutPrefix(s, ".dark "); ok {
			if !set[light] {
				bad = append(bad, s)
			}
		} else if !set[".dark "+s] {
			bad = append(bad, s)
		}
	}
	return bad
}

func TestInconsistentDark(t *testing.T) {
	for head, want := range map[string]int{
		".dark a, b":             2,
		".dark a, .dark b":       0,
		"a, b":                   0,
		"a, .dark a, b, .dark b": 0,
		"a, .dark a, b":          1,
		"":                       0,
	} {
		if got := inconsistentDark(head); len(got) != want {
			t.Errorf("%q: %v, want %d", head, got, want)
		}
	}
}
