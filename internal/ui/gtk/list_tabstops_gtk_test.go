// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// arrowKey is one Down (up: Up) arrow key with the focus in list: a real
// key through Hyprland (realTabKeys), else the list's own focus move for
// the key.
func arrowKey(t *testing.T, u *ui, list gtk.Widgetter, up bool) {
	if realTabKeys() {
		key := "Down"
		if up {
			key = "Up"
		}
		hyprKey(t.Context(), u.app.ApplicationID(), key)
		return
	}
	dir := gtk.DirDown
	if up {
		dir = gtk.DirUp
	}
	// A list box selects the row a focus move lands on; for a key press
	// the app turns that off (a11y_nav.go captureInput), which a move
	// made here does not go through.
	if box, ok := list.(*gtk.ListBox); ok {
		mode := box.SelectionMode()
		box.SetSelectionMode(gtk.SelectionNone)
		defer box.SetSelectionMode(mode)
	}
	gtk.BaseWidget(list).ChildFocus(dir)
}

// stepArrow presses an arrow key in list and waits until the focus has
// settled (the key arrived and a heading, if it landed on one, was left).
func stepArrow(t *testing.T, name string, list func(u *ui) gtk.Widgetter, up bool) []uiStep {
	var at time.Time
	return []uiStep{
		{"arrow " + name, func(u *ui) bool { arrowKey(t, u, list(u), up); at = time.Now(); return true }},
		{"arrow settled " + name, func(u *ui) bool { return time.Since(at) > 250*time.Millisecond }},
	}
}

// listStops are the stops of a Tab round inside list.
func listStops(w *focusWalk, list gtk.Widgetter) []int {
	var in []int
	for i, s := range w.stops {
		if within(s, list) {
			in = append(in, i)
		}
	}
	return in
}

// focusLabels are the label texts of the widget with the focus.
func focusLabels(u *ui) []string {
	f := u.window.Focus()
	if f == nil {
		return nil
	}
	return labels(f)
}

// The Settings list is one Tab stop (it was one per row: 9 stops for 9
// rows): Tab enters it on the open screen's row and leaves it again,
// the arrows move between the rows.
func TestSettingsListIsOneTabStop(t *testing.T) {
	w := &focusWalk{}
	var p *settingsPage
	list := func(u *ui) gtk.Widgetter { return p.list }
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepShow("settings-chats"),
		uiStep{"settings open", func(u *ui) bool { p = openSettingsPage(u.c.host()); return p != nil && p.list.Mapped() }},
		w.step(t, "settings"),
		uiStep{"one stop in the list", func(u *ui) bool {
			in := listStops(w, p.list)
			if len(in) != 1 || w.loop != 0 {
				failf("%d Tab stops in the Settings list, want 1 (round back at stop %d):%s", len(in), w.loop+1, w.names())
				return true
			}
			if !sameObject(w.stops[in[0]], p.rows["chats"]) {
				failf("Tab entered the list on %s, want the open screen's row:%s", w.descs[in[0]], w.names())
			}
			return true
		}},
		uiStep{"focus the open row", func(u *ui) bool { p.rows["chats"].GrabFocus(); return isFocus(&u.window.Window, p.rows["chats"]) }},
		stepArrow(t, "down", list, false),
		uiStep{"the next row", func(u *ui) bool {
			if !isFocus(&u.window.Window, p.rows["notifications"]) {
				failf("Down from Chats: focus on %s %v", focusName(&u.window.Window), focusLabels(u))
			}
			return true
		}},
		stepArrow(t, "up", list, true),
		stepArrow(t, "up again", list, true),
		uiStep{"two rows up", func(u *ui) bool {
			if !isFocus(&u.window.Window, p.rows["privacy"]) {
				failf("Up twice from Notifications: focus on %s %v", focusName(&u.window.Window), focusLabels(u))
			}
			return true
		}},
	)...)
}

// The Calls list is one Tab stop and its headings ("Favourites",
// "Recent") never take the focus: Tab lands on the first row, the arrow
// keys step over the headings, and at the top the focus stays on the
// first row. Each of the four rows was a Tab stop.
func TestCallsListIsOneTabStop(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := logTestBackend{callTestBackend: newCallTestBackend()}
	w := &focusWalk{}
	var list gtk.Widgetter
	get := func(u *ui) gtk.Widgetter { return list }
	on := func(what, want string) uiStep {
		return uiStep{what, func(u *ui) bool {
			f := u.window.Focus()
			if f == nil || !within(gtk.BaseWidget(f), list) || !slices.Contains(labels(f), want) {
				failf("%s: focus on %s %v, want the row %q", what, focusName(&u.window.Window), focusLabels(u), want)
			}
			return true
		}}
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
		w.step(t, "calls"),
		uiStep{"one stop in the list", func(u *ui) bool {
			in := listStops(w, list)
			if len(in) != 1 || w.loop != 0 {
				failf("%d Tab stops in the Calls list, want 1 (round back at stop %d):%s", len(in), w.loop+1, w.names())
				return true
			}
			if got := labels(w.stops[in[0]]); !slices.Contains(got, "Add favourite") {
				failf("Tab entered the Calls list on %v, want the first row (Add favourite), not a heading", got)
			}
			return true
		}},
		uiStep{"into the list", func(u *ui) bool {
			u.sidebar.search.GrabFocus()
			return true
		}},
		uiStep{"Tab", func(u *ui) bool { tabKey(t, u, false); return true }},
		uiStep{"Tab settled", func(u *ui) bool { f := u.window.Focus(); return f != nil && within(gtk.BaseWidget(f), list) }},
		on("Tab from the search field", "Add favourite"),
		stepArrow(t, "down over Recent", get, false),
		on("Down from Add favourite", "Jamie"),
		stepArrow(t, "down at the end", get, false),
		on("Down on the last row", "Jamie"),
		stepArrow(t, "up over Recent", get, true),
		on("Up from the call", "Add favourite"),
		stepArrow(t, "up at the top", get, true),
		on("Up on the first row", "Add favourite"),
	)...)
}

// The Status list's headings ("Recent", "Viewed") never take the focus:
// Tab lands on the first update (it landed on "Recent"), the arrows step
// over the headings, and moving the focus opens no update.
func TestStatusHeadingsTakeNoFocus(t *testing.T) {
	setupStatus(t)
	w := &focusWalk{}
	var tab *statusTab
	list := func(u *ui) gtk.Widgetter { return tab.list }
	notHeading := func(what string) uiStep {
		return uiStep{what, func(u *ui) bool {
			f := gtk.BaseWidget(u.window.Focus())
			if !within(f, tab.list) || f.HasCSSClass("status-heading") {
				failf("%s: focus on %s %v", what, stopName(f), focusLabels(u))
			}
			if storyViewerOf(u.c.Host()) != nil || tab.list.SelectedRow() != nil {
				failf("%s: an update opened or a row is selected", what)
			}
			return true
		}}
	}
	var parts []any
	parts = append(parts,
		patient(stepLoaded, 3),
		stepTab(statusTabID),
		uiStep{"statuses listed", func(u *ui) bool {
			tab = statusTabIn(u)
			return tab.loaded && len(tab.rows) == 3 && len(tab.headings) > 0 && tab.rows[0].Mapped()
		}},
		w.step(t, "status"),
		uiStep{"one stop in the list", func(u *ui) bool {
			in := listStops(w, tab.list)
			if len(in) != 1 || w.loop != 0 {
				failf("%d Tab stops in the Status list, want 1 (round back at stop %d):%s", len(in), w.loop+1, w.names())
				return true
			}
			if !sameObject(w.stops[in[0]], tab.rows[0]) {
				failf("Tab entered the Status list on %s, want the first update", w.descs[in[0]])
			}
			return true
		}},
		uiStep{"focus the first update", func(u *ui) bool { tab.rows[0].GrabFocus(); return isFocus(&u.window.Window, tab.rows[0]) }},
		stepArrow(t, "up at the top", list, true),
		notHeading("Up on the first update"),
	)
	for i := 0; i < 5; i++ {
		parts = append(parts, stepArrow(t, "down", list, false), notHeading("Down"))
	}
	parts = append(parts, uiStep{"on the last update", func(u *ui) bool {
		if !isFocus(&u.window.Window, tab.rows[2]) {
			failf("after 5 Down keys the focus is on %s %v, want the last update", focusName(&u.window.Window), focusLabels(u))
		}
		return true
	}})
	for i := 0; i < 5; i++ {
		parts = append(parts, stepArrow(t, "up", list, true), notHeading("Up"))
	}
	parts = append(parts, uiStep{"on the first update", func(u *ui) bool {
		if !isFocus(&u.window.Window, tab.rows[0]) {
			failf("after 5 Up keys the focus is on %s %v, want the first update", focusName(&u.window.Window), focusLabels(u))
		}
		return true
	}})
	runUISteps(t, newM5(t), Options{}, steps(parts...)...)
}
