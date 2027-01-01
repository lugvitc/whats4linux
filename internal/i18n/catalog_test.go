package i18n

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Every registered catalog is checked, so a new language needs no test of
// its own.
func TestCatalogs(t *testing.T) {
	if len(langs) < 2 {
		t.Fatal("no language besides English")
	}
	for tag, l := range langs {
		t.Run(tag, func(t *testing.T) {
			for _, p := range catalogProblems(l.catalog) {
				t.Error(p)
			}
		})
	}
}

// What a translation must share with its English text.
var catalogMarks = []struct {
	what string
	find func(text string) []string
}{
	{"format verbs", formatVerbs},
	{"markup", finder(`</?[a-z]+>`)},
	{"spaces at the ends", finder(`^\s+|\s+$`)},
}

func finder(pattern string) func(string) []string {
	re := regexp.MustCompile(pattern)
	return func(text string) []string { return re.FindAllString(text, -1) }
}

var verbRe = regexp.MustCompile(`%(?:\[([0-9]+)\])?([-+#0 .0-9]*[a-zA-Z%])`)

// formatVerbs lists the verbs of text, each with the number of the argument
// it formats, by that number: a translation may say "%[2]s %[1]d" for
// "%d %s".
func formatVerbs(text string) []string {
	var out []string
	next := 1
	for _, m := range verbRe.FindAllStringSubmatch(text, -1) {
		if m[2] == "%" {
			out = append(out, "%%")
			continue
		}
		if m[1] != "" {
			next, _ = strconv.Atoi(m[1])
		}
		out = append(out, fmt.Sprintf("%%[%d]%s", next, m[2]))
		next++
	}
	slices.Sort(out)
	return out
}

func catalogProblems(catalog map[string]string) []string {
	var out []string
	for id, text := range catalog {
		if strings.TrimSpace(text) == "" {
			out = append(out, strings.ToValidUTF8(id, "?")+": empty")
			continue
		}
		ids, texts := strings.Split(id, pluralSep), strings.Split(text, pluralSep)
		if len(texts) > len(ids) {
			out = append(out, id+": more forms than the English text")
			continue
		}
		for i, text := range texts {
			for _, m := range catalogMarks {
				if !slices.Equal(m.find(text), m.find(ids[i])) {
					out = append(out, strings.Join([]string{ids[i], ": other ", m.what, ": ", text}, ""))
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

func TestCatalogProblems(t *testing.T) {
	for _, good := range []map[string]string{
		nil,
		{"Yes": "Ja", "%d of %d": "%d von %d", "a <b>c</b>": "<b>x</b> y", "100%% sure": "100%% sicher", " x": " y"},
		{"%d chat\x00%d chats": "%d Chat\x00%d Chats", "%d row\x00%d rows": "Zeilen: %d"},
		{"%d of %s": "%[2]s: %[1]d", "%[1]d %[2]s %[3]d": "%[3]d. %[2]s %[1]d.", "%.1f of %.1f MB": "%.1f von %.1f MB"},
	} {
		if got := catalogProblems(good); len(got) != 0 {
			t.Errorf("%q: %q", good, got)
		}
	}
	for id, text := range map[string]string{
		"Yes":                   " ",
		"No":                    "",
		"%d of %s":              "%s von %d",
		"%s by %s":              "%[1]s von %[1]s",
		"%[1]d %[2]s":           "%[1]s %[2]d",
		"%.1f MB":               "%f MB",
		"%d left":               "übrig",
		"Plain":                 "50%d",
		"a <b>c</b>":            "a c",
		"end":                   "Ende ",
		"\nstart":               "Anfang",
		"one":                   "eins\x00viele",
		"%d chat\x00%d chats":   "%d Chat\x00Chats",
		"%s file\x00%s files x": "%d Datei\x00%s Dateien",
	} {
		if got := catalogProblems(map[string]string{id: text}); len(got) != 1 {
			t.Errorf("%q → %q: %q, want one problem", id, text, got)
		}
	}
}
