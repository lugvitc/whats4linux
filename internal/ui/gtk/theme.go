package gtkui

import (
	"log"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Values of GtkInterfaceColorScheme (GTK >= 4.20). They are plain ints
// (gotk4 v0.4.1's gtk.InterfaceColorScheme constants have the same
// values) and the property is accessed by name only after a runtime check
// that it exists.
const (
	schemeUnsupported = int(gtk.InterfaceColorSchemeUnsupported)
	schemeDefault     = int(gtk.InterfaceColorSchemeDefault)
	schemeDark        = int(gtk.InterfaceColorSchemeDark)
	schemeLight       = int(gtk.InterfaceColorSchemeLight)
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

// classTarget is the widget the dark class goes on (the window).
type classTarget interface {
	AddCSSClass(string)
	RemoveCSSClass(string)
}

// theme tracks light/dark state for a window. Main-thread only.
type theme struct {
	mode     string // "system" | "light" | "dark"
	dark     bool
	window   classTarget
	settings *gtk.Settings
	// fallbackScheme is used when GTK lacks gtk-interface-color-scheme:
	// the settings portal's color-scheme, or gtk-application-prefer-dark-theme
	// as read at startup when the portal is unavailable.
	fallbackScheme int
	hasScheme      bool // GTK >= 4.20 exposes gtk-interface-color-scheme
	// onChange runs after the light/dark state flipped (not on the first
	// apply): colors computed in Go (link spans) must be redone.
	onChange func()
	// onToggled runs after Ctrl+Shift+D chose a mode (settings saves it).
	onToggled func(mode string)
	// stopPortal ends following the settings portal (GTK < 4.20 only).
	stopPortal func()
	// notify follows gtk-interface-color-scheme on the process-wide
	// GtkSettings (GTK >= 4.20); 0 when not connected.
	notify glib.SignalHandle
	// desktop is the desktop's own scheme while an explicit Light/Dark
	// choice overrides gtk-interface-color-scheme (overridden): reading the
	// property then would return our own value, so "System" could not
	// resume following the desktop. written is the value we put there: GTK
	// may deliver the notification of our own write after the write
	// returned, so the notify handler ignores a property equal to it (a
	// desktop change to exactly that value needs no reaction either).
	desktop    int
	overridden bool
	written    int
}

// newTheme applies mode to window. On GTK < 4.20, which does not follow the
// desktop's dark-style preference itself, the XDG settings portal is read
// and followed off the main thread; post must run its callback on the main
// thread (nil: no portal, as in tests).
func newTheme(mode string, window classTarget, post func(func())) *theme {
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
		t.notify = t.settings.NotifyProperty(propColorScheme, func() {
			if t.overridden { // the desktop may have changed under our override
				if v := t.readScheme(); v != t.written {
					t.desktop = v
					t.apply() // re-assert the choice
				}
			} else if t.mode == "system" {
				t.apply()
			}
		})
	}
	t.apply()
	if t.settings != nil && !t.hasScheme && post != nil {
		t.stopPortal = followPortal(openColorSchemeSource, post, t.setSystemScheme)
	}
	return t
}

// setSystemScheme records the desktop's scheme from the settings portal
// (GTK < 4.20) and re-applies when following the system.
func (t *theme) setSystemScheme(scheme int) {
	if t.hasScheme || scheme == t.fallbackScheme {
		return
	}
	t.fallbackScheme = scheme
	if t.mode == "system" {
		t.apply()
	}
}

// stop ends following the settings portal and the GtkSettings scheme.
func (t *theme) stop() {
	if t.stopPortal != nil {
		t.stopPortal()
		t.stopPortal = nil
	}
	if t.notify != 0 {
		t.settings.HandlerDisconnect(t.notify)
		t.notify = 0
	}
}

func (t *theme) hasProperty(name string) bool {
	return t.settings.ObjectProperty(name) != glib.InvalidValue
}

// systemScheme reads the current GtkInterfaceColorScheme.
func (t *theme) systemScheme() int {
	if !t.hasScheme {
		return t.fallbackScheme
	}
	if t.overridden {
		return t.desktop
	}
	return t.readScheme()
}

// readScheme reads gtk-interface-color-scheme as it is right now.
func (t *theme) readScheme() int {
	switch v := t.settings.ObjectProperty(propColorScheme).(type) {
	case gtk.InterfaceColorScheme: // gotk4 v0.4.1 binds the enum
		return int(v)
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

// toggle flips light/dark and stops following the system; onToggled
// (optional, the settings page) is told the new mode.
func (t *theme) toggle() {
	if t.dark {
		t.mode = "light"
	} else {
		t.mode = "dark"
	}
	t.apply()
	if t.onToggled != nil {
		t.onToggled(t.mode)
	}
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
		t.override(schemeDark)
	case t.mode == "light":
		t.override(schemeLight)
	case t.overridden: // back to System: restore the desktop's value
		t.overridden = false
		t.writeScheme(t.desktop)
	}
}

// override writes an explicit scheme, remembering the desktop's first.
func (t *theme) override(scheme int) {
	if !t.overridden {
		t.desktop = t.readScheme()
		t.overridden = true
	}
	t.writeScheme(scheme)
}

func (t *theme) writeScheme(scheme int) {
	t.written = scheme
	setEnumProperty(t.settings, propColorScheme, scheme)
}

func (t *theme) isDark() bool { return t.dark }

// setMode switches to mode ("system" | "light" | "dark").
func (t *theme) setMode(mode string) {
	if !ValidTheme(mode) || mode == "" {
		mode = "system"
	}
	if mode == t.mode {
		return
	}
	t.mode = mode
	t.apply()
}
