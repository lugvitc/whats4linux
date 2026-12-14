package gtkui

import (
	"bytes"
	"log"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

var langTestCatalog sync.Once

// langTestLog captures the standard logger for one test.
func langTestLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

// TestLoadSavedSettingsLanguage: the saved language is a code or a
// display name (the old app saved "English"); English never logs, an
// unknown value keeps English with one warning.
func TestLoadSavedSettingsLanguage(t *testing.T) {
	langTestCatalog.Do(func() { i18n.Register("x-langtest", "Langtest Name", map[string]string{}) })
	prev := i18n.Current()
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
	b := newExtBackend()
	sb := settingsBackend{b}
	load := func(lang string) (*model.Settings, string) {
		t.Helper()
		_ = i18n.SetLanguage("en")
		buf := langTestLog(t)
		s := model.DefaultSettings()
		s.Language = lang
		b.settings = &s
		got := loadSavedSettings(sb)
		return got, buf.String()
	}
	for _, lang := range []string{"en", "English", "english", "EN"} {
		got, logged := load(lang)
		if got == nil || logged != "" || i18n.Current() != "en" {
			t.Errorf("%q: prefs %v, current %q, logged %q", lang, got != nil, i18n.Current(), logged)
		}
		if got != nil && got.Language != "en" {
			t.Errorf("%q: prefs language %q; want the code", lang, got.Language)
		}
	}
	for _, lang := range []string{"x-langtest", "X-LANGTEST", "Langtest Name", "langtest name"} {
		got, logged := load(lang)
		if got == nil || logged != "" || i18n.Current() != "x-langtest" || got.Language != "x-langtest" {
			t.Errorf("%q: current %q, logged %q", lang, i18n.Current(), logged)
		}
	}
	// Unknown: English stays, one warning, the prefs carry the default.
	got, logged := load("Klingon")
	if got == nil || i18n.Current() != "en" || got.Language != "en" {
		t.Fatalf("unknown: current %q prefs %+v", i18n.Current(), got)
	}
	if n := strings.Count(logged, "\n"); n != 1 || !strings.Contains(logged, "Klingon") || strings.Contains(logged, "unknown language: ") {
		t.Fatalf("unknown: %d lines %q", n, logged)
	}
}

// TestLanguageIndex: the settings dropdown shows the saved language
// whether it holds a code or a name; unknown values select nothing.
func TestLanguageIndex(t *testing.T) {
	langs := []i18n.Language{{Tag: "en", Name: "English"}, {Tag: "de", Name: "Deutsch"}}
	for in, want := range map[string]int{"en": 0, "English": 0, "EN": 0, "de": 1, "xx": -1, "": -1} {
		if got := languageIndex(langs, in); got != want {
			t.Errorf("languageIndex(%q) = %d; want %d", in, got, want)
		}
	}
}
