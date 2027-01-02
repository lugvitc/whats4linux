package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// themeKeyTest emits what GTK does in w for Ctrl+Shift+D: the theme changes
// and GTK's inspector never gets the keys. Ctrl+Shift+I still reaches it.
func themeKeyTest(u *ui, w *gtk.Window) {
	reached := false // by what comes after the app, where GTK's own handler is
	h := w.ConnectEnableDebugging(func(bool) bool {
		reached = true
		w.StopEmission("enable-debugging") // no inspector in a test
		return true
	})
	defer w.HandlerDisconnect(h)
	for range 2 { // there and back
		was := u.theme.isDark()
		w.Emit("enable-debugging", true)
		if u.theme.isDark() == was {
			failf("the theme did not change")
		}
		if reached {
			failf("the inspector gets Ctrl+Shift+D")
		}
	}
	was := u.theme.isDark()
	w.Emit("enable-debugging", false)
	if u.theme.isDark() != was || !reached {
		failf("Ctrl+Shift+I: theme changed %v, left to the inspector %v", u.theme.isDark() != was, reached)
	}
}

func TestThemeKeyIsNotTheInspector(t *testing.T) {
	b, _ := windowTestSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("main window", func(u *ui) { themeKeyTest(u, &u.window.Window) }),
		camDo("a call", func(u *ui) { b.emit(windowTestCall("a-")) }),
		windowTestOpen(),
		camDo("call window", func(u *ui) { themeKeyTest(u, &windowTestOf(u).win.Window) }),
	)...)
}
