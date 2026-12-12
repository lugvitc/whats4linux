//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// resetScheme hands gtk-interface-color-scheme back to the session now and
// after the test, so later tests in the binary see the desktop's value.
func resetScheme(t *testing.T, st *gtk.Settings) {
	t.Helper()
	st.ResetProperty(propColorScheme)
	t.Cleanup(func() { st.ResetProperty(propColorScheme) })
}

func schemeSettings(t *testing.T) *gtk.Settings {
	t.Helper()
	testUI(t)
	st := gtk.SettingsGetDefault()
	if st == nil || st.ObjectProperty(propColorScheme) == nil {
		t.Skip("no gtk-interface-color-scheme")
	}
	resetScheme(t, st)
	return st
}

// Choosing Light/Dark writes an application-level value; System must hand
// the property back to the session (ResetProperty), not re-pin it.
func TestThemeSystemResumesAfterOverride(t *testing.T) {
	st := schemeSettings(t)
	th0 := &theme{settings: st, hasScheme: true}
	original := th0.readScheme()

	win := &classRecorder{}
	th := newTheme("system", win, nil)
	defer th.stop()
	if th.readScheme() != original || th.overridden {
		t.Fatal("system mode touched the property")
	}
	th.setMode("light")
	if th.isDark() || th.readScheme() != schemeLight || !th.overridden || win.dark {
		t.Fatalf("light: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}
	th.setMode("dark")
	if !th.isDark() || th.readScheme() != schemeDark || !win.dark {
		t.Fatalf("dark: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}
	th.setMode("light")
	th.setMode("system")
	if th.overridden || th.readScheme() != original {
		t.Fatalf("system: scheme %d, want the original %d (overridden=%v)", th.readScheme(), original, th.overridden)
	}
	if th.isDark() != (original == schemeDark) || win.dark != th.isDark() {
		t.Fatalf("system: dark=%v with desktop scheme %d", th.isDark(), original)
	}
}

// A saved Dark at startup, then System.
func TestThemeStartupDarkThenSystem(t *testing.T) {
	st := schemeSettings(t)
	th0 := &theme{settings: st, hasScheme: true}
	original := th0.readScheme()

	win := &classRecorder{}
	th := newTheme("dark", win, nil)
	defer th.stop()
	if !th.isDark() || !win.dark || th.readScheme() != schemeDark {
		t.Fatalf("startup dark: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}
	th.setMode("system")
	if th.readScheme() != original || th.isDark() != (original == schemeDark) {
		t.Fatalf("system after dark: scheme=%d dark=%v want original %d", th.readScheme(), th.isDark(), original)
	}
}
