// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// The focus code of the lists never wraps a list view's row in Go: a
// wrapper holds a reference that delays the row's dispose (and its
// factory's unbind and teardown) until the Go GC runs (cursor.go). With
// the focus moving through the Calls list (the heading skipper follows
// every focus change) and into the chat list from a scrolled position
// (the reveal looks at the focused row), the focused rows have no Go
// wrapper. The test itself asks for the focus by address only.
func TestListFocusCodeWrapsNoRows(t *testing.T) {
	t.Run("calls list", func(t *testing.T) {
		isolateExtensions(t)
		registerCallExtensions()
		callTestInstall(t)
		b := logTestBackend{callTestBackend: newCallTestBackend()}
		var list gtk.Widgetter
		var at time.Time
		// move makes one focus move and checks, once it has settled, that
		// the focus is on a row of the list that Go has not wrapped.
		move := func(name string, do func(u *ui)) []uiStep {
			return []uiStep{
				{name, func(u *ui) bool { do(u); at = time.Now(); return true }},
				{name + ": row not wrapped", func(u *ui) bool {
					if time.Since(at) < 200*time.Millisecond {
						return false
					}
					win := &u.window.Window
					row := focusAddress(win)
					if row == 0 || row != rowAddress(list, win) {
						failf("%s: the focus is not on a row of the Calls list", name)
						return true
					}
					if hasWrapper(row) {
						failf("%s: the focused row of the Calls list has a Go wrapper", name)
					}
					return true
				}},
			}
		}
		runUISteps(t, b, Options{}, steps(
			stepLoaded, stepTab(callsTabID),
			uiStep{"calls listed", func(u *ui) bool {
				tab := visibleCalls(u.c.host())
				if tab == nil || len(tab.recent) == 0 || tab.names == nil {
					return false
				}
				list = findClass(tab.root, "calls-list")
				return list != nil && gtk.BaseWidget(list).Mapped() && len(tab.rows) == 4
			}},
			move("Tab into the list", func(u *ui) {
				u.sidebar.search.GrabFocus()
				u.window.ChildFocus(gtk.DirTabForward)
			}),
			move("Down over the heading", func(u *ui) { gtk.BaseWidget(list).ChildFocus(gtk.DirDown) }),
			move("Up over the heading", func(u *ui) { gtk.BaseWidget(list).ChildFocus(gtk.DirUp) }),
		)...)
	})
	t.Run("chat list", func(t *testing.T) {
		testUI(t)
		noAnimations(t)
		var at time.Time
		runUISteps(t, newM5(t), Options{}, steps(
			patient(stepLoaded, 3),
			stepOpen(fake.M5ContactID),
			uiStep{"the list scrolled to the open chat", func(u *ui) bool {
				return u.sidebar.inbox.view.VAdjustment().Value() > 100
			}},
			uiStep{"Tab from the Archived row", func(u *ui) bool {
				u.sidebar.archivedEntry.GrabFocus()
				u.window.ChildFocus(gtk.DirTabForward)
				at = time.Now()
				return true
			}},
			uiStep{"row revealed, not wrapped", func(u *ui) bool {
				if time.Since(at) < 300*time.Millisecond {
					return false
				}
				win := &u.window.Window
				row := focusAddress(win)
				if row == 0 || row != rowAddress(u.sidebar.inbox.view, win) {
					failf("the focus is not on a row of the chat list")
					return true
				}
				if hasWrapper(row) {
					failf("the focused chat row has a Go wrapper")
				}
				return true
			}},
		)...)
	})
}

// The rows of the Calls and Status lists are released when the lists
// drop them, also after the keyboard focus went through them (the focus
// code keeps no row): every widget of the Calls rows, and the rows of
// the Status list.
func TestCallsAndStatusRowsReleased(t *testing.T) {
	// released polls until nearly all watched widgets are finalized.
	released := func(name string, freed *atomic.Int32, total *int) uiStep {
		tries := 0
		return uiStep{name + " released", func(u *ui) bool {
			runtime.GC()
			if got := int(freed.Load()); got >= *total*9/10 && (*total > 8 || got == *total) {
				return true
			} else if tries++; tries > 300 {
				failf("%s: %d of %d dropped row widgets were finalized", name, got, *total)
			}
			return false
		}}
	}
	t.Run("calls", func(t *testing.T) {
		isolateExtensions(t)
		registerCallExtensions()
		callTestInstall(t)
		b := logTestBackend{callTestBackend: newCallTestBackend()}
		var list gtk.Widgetter
		var freed atomic.Int32
		total := 0
		runUISteps(t, b, Options{}, steps(
			stepLoaded, stepTab(callsTabID),
			uiStep{"calls listed", func(u *ui) bool {
				tab := visibleCalls(u.c.host())
				if tab == nil || len(tab.recent) == 0 || tab.names == nil {
					return false
				}
				list = findClass(tab.root, "calls-list")
				return list != nil && gtk.BaseWidget(list).Mapped() && len(tab.rows) == 4
			}},
			uiStep{"focus through the rows", func(u *ui) bool {
				u.sidebar.search.GrabFocus()
				u.window.ChildFocus(gtk.DirTabForward)
				gtk.BaseWidget(list).ChildFocus(gtk.DirDown)
				return true
			}},
			uiStep{"watch and drop the rows", func(u *ui) bool {
				for c := gtk.BaseWidget(list).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
					total += watchTree(c, &freed)
				}
				u.sidebar.search.GrabFocus()
				tab := visibleCalls(u.c.host())
				tab.list.Splice(0, tab.list.NItems(), nil)
				return total > 0
			}},
			released("the Calls rows", &freed, &total),
		)...)
	})
	t.Run("status", func(t *testing.T) {
		setupStatus(t)
		var tab *statusTab
		var freed atomic.Int32
		total := 0
		runUISteps(t, newM5(t), Options{}, steps(
			patient(stepLoaded, 3),
			stepTab(statusTabID),
			uiStep{"statuses listed", func(u *ui) bool {
				tab = statusTabIn(u)
				return tab.loaded && len(tab.rows) == 3 && tab.rows[0].Mapped()
			}},
			uiStep{"focus through the rows", func(u *ui) bool {
				tab.rows[0].GrabFocus()
				tab.list.ChildFocus(gtk.DirUp) // onto the heading and off it again
				return true
			}},
			uiStep{"watch and rebuild the rows", func(u *ui) bool {
				// The rows themselves (headings and updates), which are what
				// the focus code handles. The ring and avatar widgets inside
				// an update's row are not released by a rebuild, focus or no
				// focus (their draw functions keep them): not this test's.
				for c := tab.list.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
					watchFinalize(c, &freed)
					total++
				}
				if total < 4 {
					failf("%d rows in the Status list, want 3 updates and their headings", total)
				}
				gtk.BaseWidget(u.sidebar.search).GrabFocus()
				tab.render()
				return true
			}},
			released("the Status rows", &freed, &total),
		)...)
	})
}
