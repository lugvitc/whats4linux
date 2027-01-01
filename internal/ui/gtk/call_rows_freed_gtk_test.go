// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Whoever leaves the card's lists is freed: those who asked to be let in, the
// people of the open list and the pictures.
func TestCallRowsFreed(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	for _, id := range []string{"a", "b"} {
		b.show(id, callSheetFrame(64, 48))
	}
	const rounds = 5
	type count struct{ made, goes, widgets atomic.Int32 }
	counts := map[string]*count{"guests": {}, "people": {}, "pictures": {}}
	watch := func(kind string, root gtk.Widgetter, cleanup func(gone func(int))) {
		c := counts[kind]
		c.made.Add(1)
		watchFinalize(gtk.BaseWidget(root), &c.widgets)
		cleanup(func(int) { c.goes.Add(1) })
	}
	var all []uiStep
	for i := range rounds {
		all = append(all, steps(
			camDo("somebody asks", func(u *ui) { b.emit(guestsTestCall(fmt.Sprintf("guest%d", i))) }),
			uiStep{"asked", func(u *ui) bool {
				g := callTestOverlay(u).guests
				return len(g.rows) == 1 && g.rows[0].id == fmt.Sprintf("id-guest%d", i)
			}},
			camDo("watch", func(u *ui) {
				o := callTestOverlay(u)
				r := o.guests.rows[0]
				watch("guests", r.root, func(gone func(int)) { runtime.AddCleanup(r, gone, 0) })
				o.people.setOpen(true)
				for _, r := range o.people.rows {
					watch("people", r.root, func(gone func(int)) { runtime.AddCleanup(r, gone, 0) })
				}
				o.people.setOpen(false)
				b.emit(windowTestCall("a", "b"))
			}),
			uiStep{"pictures", func(u *ui) bool { return len(callTestOverlay(u).people.tiles) == 2 }},
			camDo("watch", func(u *ui) {
				for _, t := range callTestOverlay(u).people.tiles {
					watch("pictures", t.root, func(gone func(int)) { runtime.AddCleanup(t, gone, 0) })
				}
				b.emit(windowTestCall("a-", "b-"))
			}),
			uiStep{"none", func(u *ui) bool { return len(callTestOverlay(u).people.tiles) == 0 }},
		)...)
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded, all,
		camDo("nobody asks", func(u *ui) { b.emit(guestsTestCall()) }), guestsTestWait("-"),
		camWaitFor("freed", func(u *ui) string {
			runtime.GC()
			out := ""
			for _, kind := range []string{"guests", "people", "pictures"} {
				c := counts[kind]
				made, left := c.made.Load(), max(c.made.Load()-c.goes.Load(), c.made.Load()-c.widgets.Load())
				if made < rounds {
					failf("%s: %d made", kind, made)
				}
				if left > made/rounds { // the last may still be on a stack
					out += fmt.Sprintf("%s: %d of %d left; ", kind, left, made)
				}
			}
			return out
		}, ""),
	)...)
}
