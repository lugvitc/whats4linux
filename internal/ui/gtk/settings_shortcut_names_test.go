package gtkui

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestEveryShortcutHasAName: every shortcut the app registers is listed
// in Settings > Keyboard shortcuts under a name written for people, not
// one put together from its ID ("Communities escape", "Edit cancel").
func TestEveryShortcutHasAName(t *testing.T) {
	if len(extensions.shortcuts) < 9 {
		t.Fatalf("%d shortcuts registered, want the app's", len(extensions.shortcuts))
	}
	names := map[string]string{}
	for _, s := range extensions.shortcuts {
		name, ok := settingsShortcutName(s.ID)
		if !ok {
			t.Errorf("shortcut %q (%s) has no name: add one to settingsShortcutName", s.ID, s.Trigger)
			continue
		}
		switch {
		case strings.TrimSpace(name) == "" || name != strings.TrimSpace(name):
			t.Errorf("shortcut %q: name %q", s.ID, name)
		case strings.Contains(strings.ToLower(name), "escape"):
			t.Errorf("shortcut %q: name %q says which key, not what it does", s.ID, name)
		case settingsShortcutLabel(s.ID) != name:
			t.Errorf("shortcut %q is listed as %q, not as %q", s.ID, settingsShortcutLabel(s.ID), name)
		}
		if r, _ := utf8.DecodeRuneInString(name); !unicode.IsUpper(r) {
			t.Errorf("shortcut %q: name %q does not start with a capital", s.ID, name)
		}
		if other, dup := names[name]; dup {
			t.Errorf("shortcuts %q and %q share the name %q", other, s.ID, name)
		}
		names[name] = s.ID
	}
	// The list shows each of them under that name.
	listed := map[string]bool{}
	for _, it := range settingsShortcutList(extensions.shortcuts, model.DefaultSettings()) {
		if listed[it.label] {
			t.Errorf("%q is listed twice", it.label)
		}
		listed[it.label] = true
	}
	for name, id := range names {
		if !listed[name] {
			t.Errorf("shortcut %q (%q) is not in the list", id, name)
		}
	}
	for _, old := range []string{"Communities escape", "Starred escape", "Edit cancel", "Reply cancel", "Message search"} {
		if listed[old] {
			t.Errorf("the list still shows %q", old)
		}
	}
}

func TestSettingsShortcutName(t *testing.T) {
	for id, want := range map[string]string{
		"open-settings":      "Settings",
		"zoom-in":            "Zoom in",
		"zoom-out":           "Zoom out",
		"zoom-reset":         "Zoom reset",
		"message-search":     "Search messages",
		"reply-cancel":       "Cancel reply",
		"edit-cancel":        "Cancel editing",
		"starred-escape":     "Close starred messages",
		"communities-escape": "Go back in communities",
	} {
		if got, ok := settingsShortcutName(id); !ok || got != want {
			t.Errorf("settingsShortcutName(%q) = %q, %v, want %q", id, got, ok, want)
		}
	}
	// An ID without a name (an extension's) still reads as words.
	for id, want := range map[string]string{
		"my-new-shortcut":                    "My new shortcut",
		"":                                   "",
		"---":                                "",
		"UPPER_case id":                      "Upper case id",
		strings.Repeat("long-", 2000) + "id": "Long " + strings.Repeat("long ", 1999) + "id",
	} {
		if _, ok := settingsShortcutName(id); ok {
			t.Errorf("settingsShortcutName(%q) claims a name", id)
		}
		if got := settingsShortcutLabel(id); got != want {
			t.Errorf("settingsShortcutLabel(%.40q) = %.40q, want %.40q", id, got, want)
		}
	}
}
