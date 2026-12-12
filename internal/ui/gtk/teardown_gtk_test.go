// GTK display tests for releasing display-wide state when a UI shuts down
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"math"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// probeRed shows a label with class in a window and returns a function
// reading the red channel of its color after the loop has run a little.
func probeRed(t *testing.T, class string) func() float64 {
	t.Helper()
	l := gtk.NewLabel("x")
	l.AddCSSClass(class)
	win := gtk.NewWindow()
	win.SetChild(l)
	t.Cleanup(win.Destroy)
	win.Present()
	return func() float64 {
		for i := 0; i < 20; i++ {
			glib.MainContextDefault().Iteration(false)
		}
		return float64(l.Color().Red())
	}
}

func TestCSSManagerStopRemovesProviders(t *testing.T) {
	testUI(t)
	m := newCSSManager(gdk.DisplayGetDefault(), "/tmp", "")
	t.Cleanup(m.stop)
	red := probeRed(t, "teardown-probe")
	if math.Abs(red()-1) < 0.01 {
		t.Fatal("probe red before any stylesheet")
	}
	if !m.apply(".teardown-probe { color: #ff0000; }", true) {
		t.Fatal("stylesheet rejected")
	}
	if math.Abs(red()-1) > 0.01 {
		t.Fatalf("stylesheet not applied: red=%v", red())
	}
	if err := m.setLayer("l1", ".teardown-probe { color: #ff0000; }"); err != nil {
		t.Fatal(err)
	}
	if err := m.setLayer("l2", ".teardown-probe { color: #ff0000; }"); err != nil {
		t.Fatal(err)
	}
	m.stop()
	if math.Abs(red()-1) < 0.01 {
		t.Fatal("a provider is still installed after stop")
	}
	if m.current != nil || len(m.layers) != 0 || len(m.layerOrder) != 0 {
		t.Fatalf("state kept: current %v layers %v order %v", m.current != nil, m.layers, m.layerOrder)
	}
	m.stop() // twice is harmless
	// The manager still works after stop (a new stylesheet installs).
	if !m.apply(".teardown-probe { color: #ff0000; }", true) || math.Abs(red()-1) > 0.01 {
		t.Fatal("apply after stop")
	}
}

func TestCSSManagerStopUnused(t *testing.T) {
	testUI(t)
	newCSSManager(gdk.DisplayGetDefault(), "/tmp", "").stop() // nothing installed
}

func TestCSSManagerStopEndsDevWatch(t *testing.T) {
	testUI(t)
	m := newCSSManager(gdk.DisplayGetDefault(), "/tmp", t.TempDir())
	if err := m.watch(); err != nil {
		t.Fatal(err)
	}
	m.schedule() // a pending reload
	if m.monitor == nil || m.pending == 0 {
		t.Fatal("not watching")
	}
	m.stop()
	if m.monitor != nil || m.pending != 0 {
		t.Fatal("watch or reload timer kept after stop")
	}
}

// TestUIShutdownReleasesDisplay: a UI that shut down leaves neither its
// window nor its stylesheet on the display. Both outlive the
// GtkApplication; left behind, every later window (each display test
// runs one) restyled all of them on each frame, until frames were slow
// enough to starve the idle-priority callbacks that deliver backend
// events (the "chats loaded" timeouts).
func TestUIShutdownReleasesDisplay(t *testing.T) {
	isolateExtensions(t)
	testUI(t)
	before := gtk.WindowGetToplevels().NItems()
	var got *ui
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"styled", func(u *ui) bool {
			got = u
			if u.css.current == nil {
				failf("no stylesheet installed")
			}
			if gtk.WindowGetToplevels().NItems() <= before {
				failf("window not counted")
			}
			return true
		}},
	)...)
	if got.css.current != nil || got.theme.notify != 0 {
		t.Fatal("stylesheet or settings handler kept after shutdown")
	}
	if n := gtk.WindowGetToplevels().NItems(); n != before {
		t.Fatalf("%d toplevels after shutdown, %d before", n, before)
	}
}

// gatedLoginBackend logs in only once release is closed.
type gatedLoginBackend struct {
	*extBackend
	release chan struct{}
}

func (b gatedLoginBackend) Login(ctx context.Context) error {
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.extBackend.Login(ctx)
}

// TestChatsLoadWhileHidden: the chat list loads while the window is
// hidden (closed to the tray): nothing on the way from login to the list
// waits for a frame, and a hidden window gets none.
func TestChatsLoadWhileHidden(t *testing.T) {
	isolateExtensions(t)
	b := gatedLoginBackend{newExtBackend(), make(chan struct{})}
	runUISteps(t, b, Options{}, steps(
		uiStep{"hide", func(u *ui) bool {
			u.window.SetVisible(false)
			close(b.release)
			return true
		}},
		uiStep{"chats loaded while hidden", func(u *ui) bool {
			if u.window.Visible() {
				failf("window shown")
			}
			return u.chatsLoaded && len(u.sidebar.list.chats) == 3
		}},
		uiStep{"shown", func(u *ui) bool {
			u.window.SetVisible(true)
			return u.sidebar.ids.NItems() == 3
		}},
	)...)
}
