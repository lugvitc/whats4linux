package gtkui

import (
	"log"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Values of GtkInterfaceColorScheme (GTK >= 4.20). gotk4 v0.3.1 predates
// the enum, so the values are spelled out and the property is accessed by
// name only after a runtime check that it exists.
const (
	schemeUnsupported = 0
	schemeDefault     = 1
	schemeDark        = 2
	schemeLight       = 3
)

const (
	propColorScheme = "gtk-interface-color-scheme"
	propPreferDark  = "gtk-application-prefer-dark-theme"
	darkClass       = "dark"
)

// ValidTheme reports whether s is an accepted Options.Theme value.
func ValidTheme(s string) bool {
	switch s {
	case "", "system", "light", "dark":
		return true
	}
	return false
}

// resolveDark decides the effective theme. Any mode other than an explicit
// "light"/"dark" follows the system color scheme.
func resolveDark(mode string, scheme int) bool {
	switch mode {
	case "light":
		return false
	case "dark":
		return true
	}
	return scheme == schemeDark
}

// theme tracks light/dark state for a window. Main-thread only.
type theme struct {
	mode     string // "system" | "light" | "dark"
	dark     bool
	window   *gtk.ApplicationWindow
	settings *gtk.Settings
	// fallbackScheme is used when GTK lacks gtk-interface-color-scheme.
	fallbackScheme int
	hasScheme      bool // GTK >= 4.20 exposes gtk-interface-color-scheme
	// onChange runs after the light/dark state flipped (not on the first
	// apply): colors computed in Go (link spans) must be redone.
	onChange func()
}

func newTheme(mode string, window *gtk.ApplicationWindow) *theme {
	if mode == "" {
		mode = "system"
	}
	t := &theme{mode: mode, window: window, settings: gtk.SettingsGetDefault()}
	t.hasScheme = t.settings != nil && t.hasProperty(propColorScheme)
	if t.settings != nil && !t.hasScheme {
		// Older GTK: honour the user's prefer-dark setting as read at startup
		// (before we start writing that property ourselves).
		if v, ok := t.settings.ObjectProperty(propPreferDark).(bool); ok && v {
			t.fallbackScheme = schemeDark
		}
	}
	if t.hasScheme {
		t.settings.NotifyProperty(propColorScheme, func() {
			if t.mode == "system" {
				t.apply()
			}
		})
	}
	t.apply()
	return t
}

func (t *theme) hasProperty(name string) bool {
	return t.settings.ObjectProperty(name) != glib.InvalidValue
}

// systemScheme reads the current GtkInterfaceColorScheme.
func (t *theme) systemScheme() int {
	if !t.hasScheme {
		return t.fallbackScheme
	}
	switch v := t.settings.ObjectProperty(propColorScheme).(type) {
	case int:
		return v
	case int32:
		return int(v)
	case uint:
		return int(v)
	case uint32:
		return int(v)
	case int64:
		return int(v)
	default:
		log.Printf("theme: unexpected %s value %T", propColorScheme, v)
		return schemeUnsupported
	}
}

// toggle flips light/dark and stops following the system.
func (t *theme) toggle() {
	if t.dark {
		t.mode = "light"
	} else {
		t.mode = "dark"
	}
	t.apply()
}

func (t *theme) apply() {
	was := t.dark
	t.dark = resolveDark(t.mode, t.systemScheme())
	if t.dark != was && t.onChange != nil {
		defer t.onChange()
	}
	if t.dark {
		t.window.AddCSSClass(darkClass)
	} else {
		t.window.RemoveCSSClass(darkClass)
	}
	// Make stock widgets (scrollbars, entries) match. On GTK >= 4.20 the
	// prefer-dark property is deprecated; an explicit choice is written to
	// gtk-interface-color-scheme instead (system mode leaves it untouched).
	switch {
	case t.settings == nil:
	case !t.hasScheme:
		t.settings.SetObjectProperty(propPreferDark, t.dark)
	case t.mode == "dark":
		setEnumProperty(t.settings, propColorScheme, schemeDark)
	case t.mode == "light":
		setEnumProperty(t.settings, propColorScheme, schemeLight)
	}
}

func (t *theme) isDark() bool { return t.dark }
