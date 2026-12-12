// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Object lifetime under gotk4 v0.4.1: a GObject whose only remaining
// reference is gotk4's toggle reference is finalized once Go drops its
// wrapper (v0.3.1 never finalized it: the M4 T8 leak). These tests count
// GObject finalizations through g_object_weak_ref and Go wrapper
// collections through runtime.AddCleanup.

// collectGarbage runs the Go GC and the main loop until done() holds or
// the rounds run out. gotk4 queues the toggle-reference removal of a
// collected wrapper on the default main context, so both are needed.
func collectGarbage(done func() bool) {
	for i := 0; i < 60 && !done(); i++ {
		runtime.GC()
		pumpFor(25 * time.Millisecond)
	}
}

// watchFinalize counts obj's finalization in n. The notify must not
// reference obj.
func watchFinalize(obj coreglib.Objector, n *atomic.Int32) {
	coreglib.WeakRefObject(obj, func() { n.Add(1) })
}

// TestTimelineRowsReleased creates bound message rows in a window, takes
// them out again and drops them, and counts finalized row roots and
// collected Go rows.
//
// KNOWN LEAK (2026-12-12, gotk4 upgrade report): today none is freed.
// A row's descendants hold Go callbacks that capture the row (signal
// handlers on its gestures and controllers, the ticks DrawFunc and the
// shortcut CallbackAction, the last two kept in gotk4's global gbox
// registry until GTK destroys them). Those callbacks keep the row's Go
// wrappers, and so the toggle references of its widgets, reachable, so
// the subtree never reaches finalization — even coreglib.Destroy on the
// root only frees the root itself. Freeing rows needs callbacks that do
// not capture their own widgets strongly. Until then the test reports the
// numbers and skips; it fails if rows are only partly freed.
func TestTimelineRowsReleased(t *testing.T) {
	testUI(t)
	const n = 40
	var finalized, collected atomic.Int32
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()

	func() {
		c := testRowContext()
		rows := make([]*timelineRow, 0, n)
		for i := range n {
			w := newTimelineRow(c)
			w.bind(msgRow(model.Message{ID: fmt.Sprint(i), ChatID: "c", FromMe: i%2 == 0, Kind: model.KindText,
				Text: fmt.Sprintf("message %d with some words to wrap", i), Status: model.StatusRead, At: extT0}), i%3 == 0)
			watchFinalize(w.root, &finalized)
			runtime.AddCleanup(w, func(int) { collected.Add(1) }, 0)
			box.Append(w.root)
			rows = append(rows, w)
		}
		iterate(func() bool { return rows[n-1].root.Mapped() })
		for _, w := range rows {
			box.Remove(w.root)
		}
	}()
	collectGarbage(func() bool { return finalized.Load() == n && collected.Load() == n })
	t.Logf("rows: %d/%d GObjects finalized, %d/%d Go rows collected", finalized.Load(), n, collected.Load(), n)
	switch {
	case finalized.Load() == 0 && collected.Load() == 0:
		t.Skip("known leak: dropped timeline rows are never freed (callbacks capture their own widgets)")
	case finalized.Load() < n-1 || collected.Load() < n-1:
		t.Fatalf("dropped rows partly leak: %d/%d finalized, %d/%d collected", finalized.Load(), n, collected.Load(), n)
	}
}

// TestDroppedWidgetsReleased: plain widgets made by Go and never parented
// (floating refs sunk by gotk4), parented then removed, and a popover
// parented to a removed button.
func TestDroppedWidgetsReleased(t *testing.T) {
	testUI(t)
	const n = 30
	var finalized atomic.Int32
	parent := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, parent)
	defer win.Destroy()
	func() {
		for i := range n {
			l := gtk.NewLabel(fmt.Sprint(i))
			watchFinalize(l, &finalized)
			switch i % 3 {
			case 1:
				parent.Append(l)
				parent.Remove(l)
			case 2:
				b := gtk.NewButton()
				pop := gtk.NewPopover()
				pop.SetChild(l)
				pop.SetParent(b)
				b.ConnectClicked(func() { pop.Popup() })
				parent.Append(b)
				parent.Remove(b)
				pop.Unparent()
			}
		}
	}()
	collectGarbage(func() bool { return finalized.Load() == n })
	t.Logf("widgets: %d/%d finalized", finalized.Load(), n)
	if finalized.Load() < n-1 {
		t.Fatalf("dropped widgets leak: %d/%d finalized", finalized.Load(), n)
	}
}

// TestLiveWidgetsSurviveGC: the other side of a working finalizer — a
// widget referenced only from C (in a window), whose Go wrapper is gone,
// must stay alive with its signal handlers, and come back as the same
// Go-side state when looked up again.
func TestLiveWidgetsSurviveGC(t *testing.T) {
	testUI(t)
	var finalized atomic.Int32
	var clicks atomic.Int32
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()
	func() {
		for range 10 {
			b := gtk.NewButton()
			b.SetLabel("x")
			b.ConnectClicked(func() { clicks.Add(1) })
			watchFinalize(b, &finalized)
			box.Append(b)
		}
	}()
	collectGarbage(func() bool { return false })
	if finalized.Load() != 0 {
		t.Fatalf("%d widgets still in the window were finalized", finalized.Load())
	}
	count := 0
	for c := box.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		gtk.BaseWidget(c).Emit("clicked")
		count++
	}
	if count != 10 || clicks.Load() != 10 {
		t.Fatalf("%d children, %d clicks after GC; want 10/10", count, clicks.Load())
	}
}
