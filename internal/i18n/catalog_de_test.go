package i18n

import (
	"fmt"
	"regexp"
	"testing"
)

func TestGermanCatalog(t *testing.T) {
	reset(t)
	if err := SetLanguage("de"); err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]string{
		"Settings": "Einstellungen",
		"Done":     "Fertig",
		"Close":    "Schließen",
	} {
		if got := T(source); got != want {
			t.Errorf("T(%q) = %q, want %q", source, got, want)
		}
	}
	for n, want := range map[int]string{1: "1 neue Nachricht", 2: "2 neue Nachrichten"} {
		if got := fmt.Sprintf(N("%d new message", "%d new messages", n), n); got != want {
			t.Errorf("plural %d: %q, want %q", n, got, want)
		}
	}
}

func TestGermanFormatVerbs(t *testing.T) {
	mu.Lock()
	cat := langs["de"].catalog
	mu.Unlock()
	verb := regexp.MustCompile(`%(?:\[[0-9]+\])?[-+#0 .0-9]*[a-zA-Z%]`)
	for source, translated := range cat {
		a, b := verb.FindAllString(source, -1), verb.FindAllString(translated, -1)
		if fmt.Sprint(a) != fmt.Sprint(b) {
			t.Errorf("format verbs differ for %q: %v vs %v", source, a, b)
		}
	}
}
