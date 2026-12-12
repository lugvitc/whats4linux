//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Choosing Light/Dark overrides gtk-interface-color-scheme; going back to
// System must resume the desktop's value, not read our own override.
func TestThemeSystemResumesAfterOverride(t *testing.T) {
	testUI(t)
	st := gtk.SettingsGetDefault()
	if st == nil || st.ObjectProperty(propColorScheme) == nil {
		t.Skip("no gtk-interface-color-scheme")
	}
	th0 := &theme{settings: st, hasScheme: true}
	prev := th0.readScheme()
	defer setEnumProperty(st, propColorScheme, prev)
	setEnumProperty(st, propColorScheme, schemeDark) // the desktop is dark

	win := &classRecorder{}
	th := newTheme("system", win, nil)
	defer th.stop()
	if !th.isDark() {
		t.Fatal("system should follow the dark desktop")
	}
	th.setMode("light")
	if th.isDark() || th.readScheme() != schemeLight {
		t.Fatalf("light: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}
	th.setMode("system")
	if !th.isDark() || th.readScheme() != schemeDark || !win.dark {
		t.Fatalf("system after light: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}

	// The desktop flips while an override is active.
	th.setMode("dark")
	setEnumProperty(st, propColorScheme, schemeLight) // desktop -> light
	if !th.isDark() || th.readScheme() != schemeDark {
		t.Fatalf("override lost: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}
	th.setMode("system")
	if th.isDark() || th.readScheme() != schemeLight {
		t.Fatalf("system after desktop change: dark=%v scheme=%d", th.isDark(), th.readScheme())
	}
	// Following live as before.
	setEnumProperty(st, propColorScheme, schemeDark)
	if !th.isDark() {
		t.Fatal("system mode stopped following the desktop")
	}
}
