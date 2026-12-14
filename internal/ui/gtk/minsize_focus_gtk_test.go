// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The shrinkable wrappers are no Tab stop of their own: Tab passes over a
// wrapped text, still reaches the buttons inside a wrapper (also one that
// shows later), and passes over a wrapper whose button is hidden.
func TestShrinkableNoTabStop(t *testing.T) {
	testUI(t)
	before, after := gtk.NewButtonWithLabel("before"), gtk.NewButtonWithLabel("after")
	text := vScrollable(gtk.NewLabel("welcome text"))
	retry := gtk.NewButtonWithLabel("Retry")
	status := gtk.NewBox(gtk.OrientationVertical, 0)
	status.Append(gtk.NewLabel("Could not load"))
	status.Append(retry)
	withButton := vScrollable(status)
	pills := gtk.NewBox(gtk.OrientationHorizontal, 0)
	pill := gtk.NewButtonWithLabel("pill")
	pills.Append(pill)
	strip := hScrollable(pills)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, w := range []gtk.Widgetter{before, text, withButton, strip, after} {
		box.Append(w)
	}
	win := showLaidOut(t, box)
	if text.CanFocus() || !withButton.CanFocus() || !strip.CanFocus() {
		t.Fatalf("can-focus: text %v, with a button %v, strip %v", text.CanFocus(), withButton.CanFocus(), strip.CanFocus())
	}
	walk := func(want ...gtk.Widgetter) {
		t.Helper()
		focusTo(t, win, before)
		for _, w := range want {
			win.ChildFocus(gtk.DirTabForward)
			wantFocus(t, win, w)
		}
	}
	walk(retry, pill, after)

	retry.SetVisible(false)
	pumpFor(20 * time.Millisecond)
	if withButton.CanFocus() {
		t.Fatal("a wrapper with its only button hidden takes part in the focus chain")
	}
	walk(pill, after)
	retry.SetVisible(true)
	pumpFrames(t, win, 1)
	walk(retry, pill, after)
}
