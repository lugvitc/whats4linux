package i18n

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

// reset gives the test a registry with English only, whatever catalogs the
// app has, and restores the registry and the current language after it.
func reset(t *testing.T) {
	t.Helper()
	mu.Lock()
	saved, cur := langs, current.Load()
	langs = map[string]*language{english.Tag: english}
	current.Store(english)
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		langs = saved
		current.Store(cur)
	})
}

func TestTDefault(t *testing.T) {
	reset(t)
	if Current() != "en" {
		t.Fatalf("Current = %q", Current())
	}
	if got := T("Settings"); got != "Settings" {
		t.Fatalf("T = %q", got)
	}
	if got := T(""); got != "" {
		t.Fatalf("T(\"\") = %q", got)
	}
	if got := Tf("%d new messages", 3); got != "3 new messages" {
		t.Fatalf("Tf = %q", got)
	}
	if got := Tf("plain"); got != "plain" {
		t.Fatalf("Tf without args = %q", got)
	}
	if got := Languages(); len(got) == 0 || got[0] != (Language{"en", "English"}) {
		t.Fatalf("Languages = %v; want English first", got)
	}
}

func TestRegisterSetLanguage(t *testing.T) {
	reset(t)
	Register("de", "Deutsch", map[string]string{
		"Settings":        "Einstellungen",
		"%d new messages": "%d neue Nachrichten",
		"empty":           "",
	})
	Register("ar", "العربية", map[string]string{"Settings": "الإعدادات"})
	Register("de-AT", "Deutsch (Österreich)", nil)
	want := []Language{{"en", "English"}, {"ar", "العربية"}, {"de", "Deutsch"}, {"de-AT", "Deutsch (Österreich)"}}
	if got := Languages(); !slices.Equal(got, want) { // English first, then by tag
		t.Fatalf("Languages = %v", got)
	}
	if err := SetLanguage("de"); err != nil {
		t.Fatal(err)
	}
	if Current() != "de" || T("Settings") != "Einstellungen" || T("Missing") != "Missing" {
		t.Fatalf("de: %q %q %q", Current(), T("Settings"), T("Missing"))
	}
	if got := Tf("%d new messages", 2); got != "2 neue Nachrichten" {
		t.Fatalf("Tf de = %q", got)
	}
	// An empty translation falls back to the msgid.
	if got := T("empty"); got != "empty" {
		t.Fatalf("empty translation = %q", got)
	}
	// The catalog is copied at registration.
	cat := map[string]string{"x": "y"}
	Register("fr", "Français", cat)
	cat["x"] = "changed"
	_ = SetLanguage("fr")
	if T("x") != "y" {
		t.Fatal("catalog not copied")
	}
	if err := SetLanguage("en"); err != nil || T("Settings") != "Settings" {
		t.Fatalf("back to en: %v %q", err, T("Settings"))
	}
}

func TestUnknownLanguage(t *testing.T) {
	reset(t)
	Register("de", "Deutsch", map[string]string{"Yes": "Ja"})
	_ = SetLanguage("de")
	for _, tag := range []string{"xx", "", "DE", "de "} {
		if err := SetLanguage(tag); !errors.Is(err, ErrUnknownLanguage) {
			t.Fatalf("SetLanguage(%q) = %v", tag, err)
		}
		if Current() != "de" || T("Yes") != "Ja" {
			t.Fatalf("unknown language changed current to %q", Current())
		}
	}
}

func TestN(t *testing.T) {
	reset(t)
	cases := []struct {
		n    int
		want string
	}{{0, "messages"}, {1, "message"}, {2, "messages"}, {-1, "messages"}, {1000, "messages"}}
	for _, c := range cases {
		if got := N("message", "messages", c.n); got != c.want {
			t.Errorf("en N(%d) = %q", c.n, got)
		}
	}
	Register("pl", "Polski", map[string]string{
		"message\x00messages": "wiadomość\x00wiadomości",
		"bad\x00bads":         "only-one-form",
		"file\x00files":       "", // empty: falls back to English
	})
	_ = SetLanguage("pl")
	if got := N("message", "messages", 1); got != "wiadomość" {
		t.Fatalf("pl N(1) = %q", got)
	}
	if got := N("message", "messages", 5); got != "wiadomości" {
		t.Fatalf("pl N(5) = %q", got)
	}
	// A malformed entry is used for both forms.
	if got := N("bad", "bads", 3); got != "only-one-form" {
		t.Fatalf("malformed = %q", got)
	}
	if got := N("file", "files", 2); got != "files" {
		t.Fatalf("empty plural entry = %q", got)
	}
	if got := N("chat", "chats", 1); got != "chat" {
		t.Fatalf("missing plural = %q", got)
	}
}

func TestConcurrentSetLanguage(t *testing.T) {
	reset(t)
	Register("de", "Deutsch", map[string]string{"Yes": "Ja"})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := range 200 {
				tag := "en"
				if (i+j)%2 == 0 {
					tag = "de"
				}
				if err := SetLanguage(tag); err != nil {
					t.Error(err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				if got := T("Yes"); got != "Yes" && got != "Ja" {
					t.Errorf("T = %q", got)
					return
				}
				_ = N("a", "b", 2)
				_ = Current()
				_ = Languages()
			}
		}()
	}
	wg.Wait()
}

func TestRegisterPanics(t *testing.T) {
	reset(t)
	Register("de", "Deutsch", nil)
	cases := map[string]func(){
		"empty tag":    func() { Register("", "X", nil) },
		"duplicate":    func() { Register("de", "Deutsch", nil) },
		"duplicate en": func() { Register("en", "English", nil) },
		"empty name":   func() { Register("it", "", nil) },
		"invalid tag":  func() { Register("e n", "X", nil) },
		"too long tag": func() { Register("abcdefghijklmnopqrstuvwxyz0123456789", "X", nil) },
		"underscore":   func() { Register("pt_BR", "X", nil) },
	}
	for name, f := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

// The snapshot helper restores registrations made by a test.
func TestResetRestoresRegistry(t *testing.T) {
	before := Languages()
	t.Run("register", func(t *testing.T) {
		reset(t)
		Register("zz-test", "Test", nil)
		if err := SetLanguage("zz-test"); err != nil {
			t.Fatal(err)
		}
	})
	if fmt.Sprint(Languages()) != fmt.Sprint(before) || Current() != "en" {
		t.Fatalf("registry not restored: %v current %q", Languages(), Current())
	}
}

func TestNormalize(t *testing.T) {
	reset(t)
	Register("de", "Deutsch", nil)
	Register("pt-BR", "Português (Brasil)", nil)
	for in, want := range map[string]string{
		// Codes, in any case, become the registered tag.
		"en": "en", "EN": "en", " de ": "de", "pt-br": "pt-BR", "PT-BR": "pt-BR",
		// Display names (each language's own, case-insensitive).
		"English": "en", "english": "en", "ENGLISH ": "en", "Deutsch": "de", "deutsch": "de",
		"português (brasil)": "pt-BR",
		// The old React app's English names map to their codes even when
		// no catalog is registered (yet).
		"Spanish": "es", "french": "fr", "German": "de",
		// Unknown values come back trimmed and otherwise unchanged.
		"Klingon": "Klingon", " xx-YY ": "xx-YY", "en US": "en US",
		// Empty stays empty (= unset).
		"": "", "   ": "",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestResolve(t *testing.T) {
	reset(t)
	Register("de", "Deutsch", nil)
	for _, c := range []struct {
		in, tag string
		ok      bool
	}{
		{"en", "en", true},
		{"English", "en", true},
		{"ENGLISH", "en", true},
		{"", "en", true}, // unset: the default, no warning
		{"  ", "en", true},
		{"de", "de", true},
		{"Deutsch", "de", true},
		{"german", "de", true},
		{"Spanish", "en", false}, // known name, no catalog: the default
		{"Klingon", "en", false},
		{"xx", "en", false},
	} {
		tag, ok := Resolve(c.in)
		if tag != c.tag || ok != c.ok {
			t.Errorf("Resolve(%q) = %q, %v; want %q, %v", c.in, tag, ok, c.tag, c.ok)
		}
	}
	if DefaultTag != "en" {
		t.Fatalf("DefaultTag = %q", DefaultTag)
	}
}

func TestMatch(t *testing.T) {
	reset(t)
	for _, tag := range []string{"de", "de-AT", "no", "pt-BR", "sr-Latn", "zh-Hans", "zh-Hant"} {
		Register(tag, tag, nil)
	}
	for _, c := range []struct {
		locales string // as GLib lists them, best first
		want    string
	}{
		{"de_DE.UTF-8 de_DE de.UTF-8 de C", "de"},
		{"de_AT.UTF-8 de_AT de C", "de-AT"},
		{"de_CH@euro de C", "de"},
		{"DE", "de"},
		{"de-at", "de-AT"},
		{"pt_BR.UTF-8 pt_BR pt C", "pt-BR"},
		{"pt_PT.UTF-8 pt_PT pt C", "pt-BR"}, // the nearest there is
		{"nb_NO.UTF-8 nb_NO nb C", "no"},
		{"zh_TW.UTF-8 zh_TW zh C", "zh-Hant"},
		{"zh_HK zh C", "zh-Hant"},
		{"zh_CN.UTF-8 zh_CN zh C", "zh-Hans"},
		{"nl_NL nl C", "en"}, // related to German, but another language
		{"en_GB.UTF-8 en_GB en C", "en"},
		{"fr_FR fr de C", "de"}, // LANGUAGE=fr_FR:de
		{"en_US en de C", "en"}, // English before German
		{"fr_FR.UTF-8 fr_FR fr C", "en"},
		{"dev_XX d", "en"}, // only whole language codes count
		{"C", "en"},
		{"POSIX", "en"},
		{"C.UTF-8 C", "en"},
		{"", "en"},
		{". @ _ -", "en"},
	} {
		if got := Match(strings.Split(c.locales, " ")); got != c.want {
			t.Errorf("Match(%s) = %q, want %q", c.locales, got, c.want)
		}
	}
	if got := Match(nil); got != DefaultTag {
		t.Errorf("Match(nil) = %q", got)
	}
}
