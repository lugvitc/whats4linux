//go:build !race

package gtkui

import (
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// dropActiveProbe copies the stock rules for a widget a drag is over.
const dropActiveProbe = `
:not(decoration):not(window):drop(active):focus,
:not(decoration):not(window):drop(active) { border-color: ` + themeLeakColor + `; box-shadow: inset 0 0 0 1px ` + themeLeakColor + `; caret-color: ` + themeLeakColor + `; }
entry:drop(active):focus-within, entry:drop(active) { border-color: ` + themeLeakColor + `; box-shadow: inset 0 0 0 1px ` + themeLeakColor + `; }
button:drop(active) { color: ` + themeLeakColor + `; border-color: ` + themeLeakColor + `; box-shadow: inset 0 0 0 1px ` + themeLeakColor + `; }
`

// dropTargets are the widgets under root that accept drops: the ones
// GTK marks :drop(active) while a drag is over them.
func dropTargets(root gtk.Widgetter) []*gtk.Widget {
	var out []*gtk.Widget
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		cs := w.ObserveControllers()
		for i := uint(0); i < cs.NItems(); i++ {
			switch cs.Item(i).Cast().(type) {
			case *gtk.DropTarget, *gtk.DropTargetAsync:
				out = append(out, w)
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(root))
	return out
}

// TestDropTargetsShowOnlyTheAppsIndication: while something is dragged
// over the window, no drop target is framed by the theme: the chat area
// shows the app's dashed outline and nothing else changes. The drag is
// simulated by setting the state GTK sets (no real drag is performed).
func TestDropTargetsShowOnlyTheAppsIndication(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			themeLeakProbe(t, dropActiveProbe)
			dir := t.TempDir()
			var targets []*gtk.Widget
			accentBefore := 0
			same := func(a, b gtk.Widgetter) bool {
				return coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
			}
			accent := func(u *ui) (leak, accent int, err error) {
				img, err := paintedNRGBA(u.window.Child(), dir)
				if err != nil {
					return 0, 0, err
				}
				area, _ := paintRectIn(u.c.host().ChatArea(), u.window.Child())
				n, _ := img.count(area, rgbHex(themeAccent(theme)), 2)
				return img.leak(), n, nil
			}
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(
				stepLoaded,
				stepOpen(fake.M3DirectID),
				uiStep{"drag over every target", func(u *ui) bool {
					h := u.c.host()
					var err error
					if _, accentBefore, err = accent(u); err != nil {
						failf("render: %v", err)
						return true
					}
					targets = dropTargets(u.window)
					area, view := h.ChatArea(), gtk.BaseWidget(h.ComposerView())
					var hasArea, hasView bool
					for _, w := range targets {
						hasArea = hasArea || same(w, area)
						hasView = hasView || same(w, view)
						w.SetStateFlags(gtk.StateFlagDropActive, false)
					}
					if !hasArea || !hasView || len(targets) < 3 {
						failf("drop targets found: %d (chat area %v, composer %v)", len(targets), hasArea, hasView)
					}
					setDropActive(h, true)
					return true
				}},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"painted", func(u *ui) bool {
					h := u.c.host()
					leak, now, err := accent(u)
					if err != nil {
						failf("render: %v", err)
						return true
					}
					if leak > 0 {
						failf("%d pixels are painted by the theme's :drop(active) rules", leak)
					}
					if now-accentBefore < 1000 {
						failf("the chat area's dashed outline is missing (%d accent pixels more than at rest)", now-accentBefore)
					}
					for _, w := range targets {
						w.UnsetStateFlags(gtk.StateFlagDropActive)
					}
					setDropActive(h, false)
					return true
				}},
			)...)
		})
	}
}
