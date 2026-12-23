// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// maximizePaned is the main page's split.
func maximizePaned(u *ui) *gtk.Paned {
	for w := gtk.BaseWidget(u.sidebar.Root); w != nil; w = gtk.BaseWidget(w.Parent()) {
		if p, ok := w.Cast().(*gtk.Paned); ok {
			return p
		}
	}
	return nil
}

// The chat list takes its share of a maximized window too, and follows the
// UI scale there. (Hyprland reports every window as maximized, so a window
// that starts maximized is the normal case, not a rare one.)
func TestMaximizedWindowSplit(t *testing.T) {
	isolateExtensions(t)
	t.Cleanup(func() { uiScalePercent = 100 })
	split := func(name string) uiStep {
		return uiStep{name, func(u *ui) bool {
			p := maximizePaned(u)
			return u.window.IsMaximized() && p.Width() > 0 && p.Position() == clampSidebarWidth(p.Width()) &&
				gtk.BaseWidget(u.sidebar.Root).Width() == p.Position()
		}}
	}
	scale := func(percent int) uiStep {
		return uiStep{"scale", func(u *ui) bool {
			uiScalePercent = percent
			u.chatRelayout()
			return true
		}}
	}
	runUISteps(t, newExtBackend(), Options{Width: 1280, Height: 800, Page: PageMain}, steps(
		stepLoaded,
		uiStep{"maximize", func(u *ui) bool { u.window.Maximize(); return true }},
		split("a third of the maximized window"),
		// Wider than a third of any test screen, so that it shows.
		scale(200), split("the scaled default"),
		scale(100), split("back to a third"),
	)...)
}
