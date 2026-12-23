// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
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

// Maximizing must not cost the size the user gave the window: GTK keeps it
// as the default size and restores to it.
func TestMaximizeKeepsWindowSize(t *testing.T) {
	isolateExtensions(t)
	const w, h = 1234, 777
	runUISteps(t, newExtBackend(), Options{Width: 1100, Height: 750, Page: PageMain}, steps(
		stepLoaded,
		uiStep{"maximize", func(u *ui) bool { u.window.Maximize(); return true }},
		uiStep{"maximized", func(u *ui) bool { return u.window.IsMaximized() && maximizePaned(u).Width() > 1100 }},
		uiStep{"maximize and restore", func(u *ui) bool {
			if gw, gh := u.window.DefaultSize(); gw != 1100 || gh != 750 {
				failf("default size of the maximized window %dx%d, want the start size", gw, gh)
			}
			// GTK switches the state of a hidden window itself; for a
			// visible one only the compositor does.
			u.window.SetVisible(false)
			u.window.Unmaximize()
			u.window.SetDefaultSize(w, h)
			for _, on := range []bool{true, false} {
				if on {
					u.window.Maximize()
				} else {
					u.window.Unmaximize()
				}
				if u.window.IsMaximized() != on {
					failf("maximized %v, want %v", !on, on)
				}
				if gw, gh := u.window.DefaultSize(); gw != w || gh != h {
					failf("maximized %v: default size %dx%d, want %dx%d", on, gw, gh, w, h)
				}
			}
			return true
		}},
	)...)
}

// keepMaximizedSize on a real window (Windows uses it, but it runs
// anywhere): the default size becomes the maximized window's once, and the
// size from before comes back with a restore.
func TestKeepMaximizedSize(t *testing.T) {
	testUI(t)
	win := gtk.NewWindow()
	t.Cleanup(win.Destroy)
	win.SetChild(gtk.NewLabel("maximized"))
	win.SetDefaultSize(701, 503)
	keepMaximizedSize(win)
	win.Present()
	pumpFrames(t, win, 2)
	win.Maximize() // once shown: some compositors ignore it before that
	surface := func() (int, int) {
		s := gdk.BaseSurface(win.Surface())
		return s.Width(), s.Height()
	}
	follows := func() bool {
		sw, sh := surface()
		dw, dh := win.DefaultSize()
		return win.IsMaximized() && sw > 701 && dw == sw && dh == sh
	}
	iterate(follows)
	if !follows() {
		sw, sh := surface()
		dw, dh := win.DefaultSize()
		t.Fatalf("maximized %v, window %dx%d, default size %dx%d", win.IsMaximized(), sw, sh, dw, dh)
	}
	sets := 0
	win.NotifyProperty("default-width", func() { sets++ })
	win.QueueResize()
	pumpFrames(t, win, 5)
	if sets != 0 || !follows() {
		t.Fatalf("a relayout changed the default size %d times", sets)
	}
	win.SetVisible(false) // GTK restores a hidden window itself
	win.Unmaximize()
	if w, h := win.DefaultSize(); win.IsMaximized() || w != 701 || h != 503 {
		t.Fatalf("restored: maximized %v, default size %dx%d, want 701x503", win.IsMaximized(), w, h)
	}
}
