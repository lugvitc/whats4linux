// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

func TestWindowTabKeepsFocus(t *testing.T) {
	withCacheDir(t)
	runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{SelectChat: fake.GroupChatID}, steps(
		stepLoaded,
		uiStep{"message field", func(u *ui) bool {
			k := u.chatView.input
			if !u.chatView.Loaded() || k.chat.ID != fake.GroupChatID || !k.members.loaded {
				return false
			}
			k.focus()
			k.setText("hello ")
			for _, key := range []uint{gdk.KEY_Tab, gdk.KEY_ISO_Left_Tab, gdk.KEY_KP_Tab} {
				for _, mods := range []gdk.ModifierType{0, gdk.ShiftMask, gdk.ControlMask, gdk.ControlMask | gdk.ShiftMask} {
					if !u.handleTab(key, 0, mods) || !k.view.IsFocus() || k.text() != "hello " {
						failf("Tab %#x with %v moved focus or changed the draft", key, mods)
					}
				}
			}
			if u.handleTab(gdk.KEY_Tab, 0, gdk.AltMask) || u.handleTab(gdk.KEY_a, 0, 0) {
				failf("unrelated key intercepted")
			}
			k.buf.InsertAtCursor("@me")
			return true
		}},
		uiStep{"mention", func(u *ui) bool {
			k := u.chatView.input
			if !k.popup.visible() {
				return false
			}
			if !u.handleTab(gdk.KEY_Tab, 0, 0) || k.displayText() != "hello @Meera Aunty " || !k.view.IsFocus() {
				failf("Tab did not pick the mention: %q", k.displayText())
			}
			return true
		}},
		uiStep{"search and indentation", func(u *ui) bool {
			u.sidebar.search.GrabFocus()
			f := u.window.Focus()
			if f == nil || !u.handleTab(gdk.KEY_ISO_Left_Tab, 0, gdk.ShiftMask) || !sameObject(f, u.window.Focus()) {
				failf("Shift+Tab moved focus from search")
			}
			editor := gtk.NewTextView()
			editor.SetAcceptsTab(true)
			u.surface.AddOverlay(editor)
			editor.GrabFocus()
			if u.handleTab(gdk.KEY_Tab, 0, 0) || !u.handleTab(gdk.KEY_Tab, 0, gdk.ControlMask) {
				failf("expected only indentation to reach the editor")
			}
			u.surface.RemoveOverlay(editor)
			return true
		}},
	)...)
}

// pressTab is a Tab (shift: Shift+Tab) key press on win: the tab stops'
// capture handler, else the window's own move-focus (its Tab binding).
func pressTab(win *gtk.Window, shift bool) {
	keyval, state, dir := uint(gdk.KEY_Tab), gdk.ModifierType(0), gtk.DirTabForward
	if shift {
		keyval, state, dir = gdk.KEY_ISO_Left_Tab, gdk.ShiftMask, gtk.DirTabBackward
	}
	if t := windowTabStops[nativeOf(win)]; t != nil && t.key(win, keyval, state) {
		return
	}
	win.ChildFocus(dir)
}

// tabStopFixture is a window with a button, a scrolled list box of n
// rows registered as one tab stop, and another button.
type tabStopFixture struct {
	win           *gtk.Window
	before, after *gtk.Button
	scroll        *gtk.ScrolledWindow
	list          *gtk.ListBox
	rows          []*gtk.ListBoxRow
}

func newTabStopFixture(t *testing.T, n int) *tabStopFixture {
	t.Helper()
	f := &tabStopFixture{before: gtk.NewButtonWithLabel("before"), after: gtk.NewButtonWithLabel("after")}
	f.list = gtk.NewListBox()
	f.list.SetSelectionMode(gtk.SelectionNone) // the app's lists never select on input
	for i := range n {
		r := gtk.NewListBoxRow()
		r.SetChild(gtk.NewLabel(fmt.Sprintf("row %d", i)))
		f.list.Append(r)
		f.rows = append(f.rows, r)
	}
	singleTabStop(f.list)
	f.scroll = gtk.NewScrolledWindow()
	f.scroll.SetVExpand(true)
	f.scroll.SetChild(f.list)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(f.before)
	box.Append(f.scroll)
	box.Append(f.after)
	f.win = showLaidOut(t, box)
	return f
}

// showLaidOut is showInWindow once a frame was painted (GTK's focus
// moves skip widgets not laid out yet).
func showLaidOut(t *testing.T, w gtk.Widgetter) *gtk.Window {
	t.Helper()
	win := showInWindow(t, w)
	pumpFrames(t, win, 1)
	return win
}

// focusTo grabs w's focus (a click or a program, not a Tab).
func focusTo(t *testing.T, win *gtk.Window, w gtk.Widgetter) {
	t.Helper()
	if !gtk.BaseWidget(w).GrabFocus() {
		t.Fatal("grab focus failed")
	}
	pumpFor(20 * time.Millisecond)
	wantFocus(t, win, w)
}

// tabTo presses Tab and waits until the focus settles on want.
func tabTo(t *testing.T, win *gtk.Window, shift bool, want gtk.Widgetter) {
	t.Helper()
	pressTab(win, shift)
	pumpFor(20 * time.Millisecond)
	wantFocus(t, win, want)
}

func wantFocus(t *testing.T, win *gtk.Window, want gtk.Widgetter) {
	t.Helper()
	if want == nil {
		if win.Focus() != nil {
			t.Fatalf("focus on %s, want none", focusName(win))
		}
		return
	}
	if !isFocus(win, want) {
		t.Fatalf("focus on %s, want %s", focusName(win), gtk.BaseWidget(want).Type().Name())
	}
}

// Tab leaves the list from any row, Tab back in returns to that row
// (either way round), the arrows move the row to return to, and a click
// or a program focusing a row is never redirected.
func TestSingleTabStopListBox(t *testing.T) {
	testUI(t)
	f := newTabStopFixture(t, 25)
	focusTo(t, f.win, f.rows[3])
	tabTo(t, f.win, false, f.after)
	tabTo(t, f.win, true, f.rows[3])
	tabTo(t, f.win, true, f.before)
	tabTo(t, f.win, false, f.rows[3])

	// Down (GtkListBox's cursor binding) moves the focus to row 4.
	f.list.Emit("move-cursor", gtk.MovementDisplayLines, 1, false, false)
	pumpFor(20 * time.Millisecond)
	wantFocus(t, f.win, f.rows[4])
	tabTo(t, f.win, true, f.before)
	tabTo(t, f.win, false, f.rows[4])

	// A grab from outside (a click) stays where it went.
	focusTo(t, f.win, f.after)
	focusTo(t, f.win, f.rows[10])
	tabTo(t, f.win, false, f.after)

	// The row to return to is gone: GTK's own entry row, which is then
	// the one to return to.
	f.list.Remove(f.rows[10])
	tabTo(t, f.win, true, f.rows[24])
	tabTo(t, f.win, true, f.before)
	tabTo(t, f.win, false, f.rows[24])

	// Hidden (filtered out): GTK's entry row too.
	f.rows[24].SetVisible(false)
	pumpFor(20 * time.Millisecond)
	focusTo(t, f.win, f.before)
	tabTo(t, f.win, false, f.rows[0])
}

// The row to return to survives an unmap (a tab switch); a destroyed
// window holds no tab stops.
func TestSingleTabStopUnmap(t *testing.T) {
	testUI(t)
	f := newTabStopFixture(t, 5)
	focusTo(t, f.win, f.rows[2])
	tabTo(t, f.win, false, f.after)
	ts := windowTabStops[nativeOf(f.win)]
	if ts == nil || len(ts.stops) != 1 {
		t.Fatalf("tab stops %+v", ts)
	}
	f.scroll.SetVisible(false)
	pumpUntil(t, "unmapped", func() bool { return !f.list.Mapped() })
	if len(ts.stops) != 0 {
		t.Fatal("an unmapped list is still a tab stop")
	}
	f.scroll.SetVisible(true)
	pumpUntil(t, "mapped", f.list.Mapped)
	pumpFrames(t, f.win, 2) // laid out: GTK's focus move skips unallocated widgets
	if len(ts.stops) != 1 {
		t.Fatal("a mapped list is not a tab stop again")
	}
	tabTo(t, f.win, true, f.rows[2])
	// Destroying the window unmaps the list (the entry itself goes with
	// the window's dispose).
	f.win.Destroy()
	pumpFor(20 * time.Millisecond)
	if len(ts.stops) != 0 {
		t.Fatal("a destroyed window keeps its tab stops")
	}
}

// With nothing else to focus: Tab out of a lone box of buttons leaves no
// focus (as GTK's Tab does at the end of the chain) and the next Tab
// returns to its button; GTK wraps a lone list box back to its row.
// Ctrl+Tab and other keys are not taken.
func TestSingleTabStopAlone(t *testing.T) {
	testUI(t)
	list := gtk.NewListBox()
	var rows []*gtk.ListBoxRow
	for i := range 4 {
		r := gtk.NewListBoxRow()
		r.SetChild(gtk.NewLabel(fmt.Sprint(i)))
		list.Append(r)
		rows = append(rows, r)
	}
	singleTabStop(list)
	if got := list.ObjectProperty("tab-behavior"); got != gtk.ListTabItem {
		t.Fatalf("list box tab-behavior %v", got)
	}
	win := showLaidOut(t, list)
	focusTo(t, win, rows[1])
	ts := windowTabStops[nativeOf(win)]
	if ts.key(win, gdk.KEY_Tab, gdk.ControlMask) || ts.key(win, gdk.KEY_Down, 0) || ts.key(nil, gdk.KEY_Tab, 0) {
		t.Fatal("not a Tab, taken")
	}
	if ts.key(win, gdk.KEY_Tab, 0) {
		t.Fatal("a list box's Tab taken: GTK leaves it")
	}
	tabTo(t, win, false, rows[1])

	buttons := gtk.NewBox(gtk.OrientationVertical, 0)
	var bs []*gtk.Button
	for i := range 4 {
		b := gtk.NewButtonWithLabel(fmt.Sprint(i))
		buttons.Append(b)
		bs = append(bs, b)
	}
	singleTabStop(buttons)
	win2 := showLaidOut(t, buttons)
	focusTo(t, win2, bs[2])
	tabTo(t, win2, false, nil)
	tabTo(t, win2, false, bs[2])
	// Exercise the standalone window's handler directly. gotk4's generic
	// Emit does not initialize the boolean result of key-pressed.
	if !windowTabStops[nativeOf(win2)].key(win2, gdk.KEY_Tab, 0) || win2.Focus() != nil {
		t.Fatalf("standalone focus move: focus on %s", focusName(win2))
	}
}

// A box of row buttons (a community's groups) is one tab stop too.
func TestSingleTabStopButtons(t *testing.T) {
	testUI(t)
	before, after := gtk.NewButtonWithLabel("before"), gtk.NewButtonWithLabel("after")
	sections := gtk.NewBox(gtk.OrientationVertical, 0)
	var buttons []*gtk.Button
	for s := range 2 {
		sec := gtk.NewBox(gtk.OrientationVertical, 0)
		sec.Append(gtk.NewLabel(fmt.Sprintf("section %d", s)))
		for i := range 5 {
			b := gtk.NewButtonWithLabel(fmt.Sprintf("group %d.%d", s, i))
			sec.Append(b)
			buttons = append(buttons, b)
		}
		sections.Append(sec)
	}
	singleTabStop(sections)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(before)
	box.Append(sections)
	box.Append(after)
	win := showLaidOut(t, box)
	focusTo(t, win, buttons[7])
	tabTo(t, win, false, after)
	tabTo(t, win, true, buttons[7])
	tabTo(t, win, true, before)
	tabTo(t, win, false, buttons[7])
}

// A list moved to another window registers there.
func TestSingleTabStopMoves(t *testing.T) {
	testUI(t)
	f := newTabStopFixture(t, 3)
	other := gtk.NewBox(gtk.OrientationVertical, 0)
	win2 := showLaidOut(t, other)
	first := windowTabStops[nativeOf(f.win)]
	s := first.stops[0]
	// Not unmapped in between: add moves it.
	tabStopsFor(win2).add(s)
	if len(first.stops) != 0 || s.t != windowTabStops[nativeOf(win2)] {
		t.Fatal("not moved")
	}
	tabStopsFor(win2).add(s) // again: no duplicate
	if len(windowTabStops[nativeOf(win2)].stops) != 1 {
		t.Fatal("added twice")
	}
	// A stale entry (a destroyed window at the same address whose destroy
	// handler did not run): its controller is on no window.
	stale := &tabStops{keys: gtk.NewEventControllerKey(), stops: []*tabStop{{w: &f.list.Widget}}}
	stale.stops[0].t = stale
	windowTabStops[nativeOf(win2)] = stale
	if fresh := tabStopsFor(win2); fresh == stale || len(stale.stops) != 0 || !sameObject(fresh.keys.Widget(), win2) {
		t.Fatal("stale entry kept")
	}
	if tabStopsFor(nil) != nil || nativeOf(nil) != 0 || nativeOf((*gtk.Window)(nil)) != 0 {
		t.Fatal("nil window")
	}
	var none *lastFocus
	if none.is(f.list) || none.alive() || none.focusIn(f.list) {
		t.Fatal("no last widget, yet one")
	}
}

func TestTabDirection(t *testing.T) {
	for _, c := range []struct {
		keyval uint
		state  gdk.ModifierType
		dir    gtk.DirectionType
		ok     bool
	}{
		{gdk.KEY_Tab, 0, gtk.DirTabForward, true},
		{gdk.KEY_KP_Tab, 0, gtk.DirTabForward, true},
		{gdk.KEY_Tab, gdk.ShiftMask, gtk.DirTabBackward, true},
		{gdk.KEY_ISO_Left_Tab, gdk.ShiftMask, gtk.DirTabBackward, true},
		{gdk.KEY_ISO_Left_Tab, 0, gtk.DirTabBackward, true},
		{gdk.KEY_Tab, gdk.ControlMask, 0, false},
		{gdk.KEY_Tab, gdk.AltMask, 0, false},
		{gdk.KEY_Tab, gdk.SuperMask, 0, false},
		{gdk.KEY_ISO_Left_Tab, gdk.ShiftMask | gdk.ControlMask, 0, false},
		{gdk.KEY_Down, 0, 0, false},
		{gdk.KEY_Return, gdk.ShiftMask, 0, false},
	} {
		dir, ok := tabDirection(c.keyval, c.state)
		if dir != c.dir || ok != c.ok {
			t.Errorf("tabDirection(%#x, %v) = %v %v, want %v %v", c.keyval, c.state, dir, ok, c.dir, c.ok)
		}
	}
}

// Tab into an AT-activatable list (a11y_nav.go) lands on a row without
// opening it: GTK selects the row the focus enters in SelectionSingle
// mode, which the list took for an AT-SPI selection and activated (Tab
// from the search field opened the first community).
func TestTabIntoATListBoxDoesNotActivate(t *testing.T) {
	testUI(t)
	before, after := gtk.NewButtonWithLabel("before"), gtk.NewButtonWithLabel("after")
	list := gtk.NewListBox()
	var rows []*gtk.ListBoxRow
	for i := range 4 {
		r := gtk.NewListBoxRow()
		r.SetChild(gtk.NewLabel(fmt.Sprint(i)))
		list.Append(r)
		rows = append(rows, r)
	}
	atActivatableListBox(list)
	activated := 0
	list.ConnectRowActivated(func(*gtk.ListBoxRow) { activated++ })
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(before)
	box.Append(list)
	box.Append(after)
	win := showLaidOut(t, box)
	focusTo(t, win, after)
	win.ChildFocus(gtk.DirTabBackward) // GTK's Shift+Tab
	pumpFor(100 * time.Millisecond)
	wantFocus(t, win, rows[3])
	focusTo(t, win, before)
	win.ChildFocus(gtk.DirTabForward)
	pumpFor(100 * time.Millisecond)
	wantFocus(t, win, rows[0])
	if activated != 0 || list.SelectedRow() != nil {
		t.Fatalf("Tab into the list activated %d rows, selected %v", activated, list.SelectedRow() != nil)
	}
	// An AT-SPI selection (gtk_list_box_select_row) still opens the row,
	// also the focused one.
	list.SelectRow(rows[0])
	pumpUntil(t, "activated", func() bool { return activated == 1 })
	list.SelectRow(rows[2])
	pumpUntil(t, "activated", func() bool { return activated == 2 })
	focusTo(t, win, before) // and with the focus outside the list
	list.SelectRow(rows[1])
	pumpUntil(t, "activated", func() bool { return activated == 3 })
	if list.SelectedRow() != nil {
		t.Fatal("selection left")
	}
}

// Edge cases: a container registered while mapped; a focus change with
// the stops' window gone; a return whose focus left the stop meanwhile.
func TestSingleTabStopEdges(t *testing.T) {
	testUI(t)
	f := newTabStopFixture(t, 3)
	late := gtk.NewListBox()
	late.Append(gtk.NewLabel("late"))
	f.scroll.SetChild(late) // the list is replaced by one mapped at once
	pumpUntil(t, "mapped", late.Mapped)
	singleTabStop(late)
	ts := windowTabStops[nativeOf(f.win)]
	if len(ts.stops) != 1 || nativeOf(ts.stops[0].w) != nativeOf(late) {
		t.Fatalf("stops %d", len(ts.stops))
	}
	s := ts.stops[0]

	// Focus outside: a queued return does nothing.
	focusTo(t, f.win, f.after)
	s.remember(late.RowAtIndex(0))
	s.returnFocus()
	pumpFor(20 * time.Millisecond)
	wantFocus(t, f.win, f.after)

	// A stop whose widget left the window: no window, nothing happens.
	gone := &tabStop{w: &gtk.NewListBox().Widget}
	orphan := &tabStops{stops: []*tabStop{gone}}
	orphan.focusChanged()
	// The window's destroy forgets its stops (not another window's entry).
	key := nativeOf(f.win)
	orphan.windowGone(key)
	if windowTabStops[key] != ts {
		t.Fatal("another window's entry dropped")
	}
	ts.windowGone(key)
	if _, ok := windowTabStops[key]; ok || len(ts.stops) != 0 || s.t != nil {
		t.Fatal("entry kept")
	}
	gone.returnFocus()
	pumpFor(20 * time.Millisecond)
	(&tabStops{}).focusChanged()
}

// A selection pending when the focus enters the list on that row (GTK
// selecting before the focus moved) is dropped, not activated.
func TestATListBoxFocusEntryDropsPending(t *testing.T) {
	testUI(t)
	list := gtk.NewListBox()
	row := gtk.NewListBoxRow()
	row.SetChild(gtk.NewLabel("row"))
	list.Append(row)
	a := atActivatableListBox(list)
	activated := 0
	list.ConnectRowActivated(func(*gtk.ListBoxRow) { activated++ })
	win := showLaidOut(t, list)
	focusTo(t, win, row)
	list.SelectRow(row) // pending, not yet activated
	if a.pending == nil {
		t.Fatal("no pending selection")
	}
	a.focusEntered()
	pumpFor(50 * time.Millisecond)
	if activated != 0 || list.SelectedRow() != nil || a.pending != nil {
		t.Fatalf("activated %d, selected %v", activated, list.SelectedRow() != nil)
	}
}

// The row to return to is held weakly: a removed row is freed, and the
// reference then matches nothing, not a new row that may get the freed
// address (rebuilt search results, a refilled community home). Tab in
// lands where GTK puts it.
func TestSingleTabStopForgetsFreedRow(t *testing.T) {
	testUI(t)
	f := newTabStopFixture(t, 3)
	focusTo(t, f.win, f.rows[1])
	tabTo(t, f.win, false, f.after)
	s := windowTabStops[nativeOf(f.win)].stops[0]
	if !s.last.is(f.rows[1]) || !s.last.alive() {
		t.Fatal("row 1 not remembered")
	}
	// Rebuild the list: every row removed and dropped, new ones added.
	for _, r := range f.rows {
		f.list.Remove(r)
	}
	f.rows = nil
	for i := range 3 {
		r := gtk.NewListBoxRow()
		r.SetChild(gtk.NewLabel(fmt.Sprintf("new %d", i)))
		f.list.Append(r)
	}
	for i := 0; i < 250 && s.last.alive(); i++ {
		runtime.GC()
		pumpFor(20 * time.Millisecond)
	}
	if s.last.alive() {
		t.Fatal("the removed row was not freed")
	}
	for i := range 3 {
		if s.last.is(f.list.RowAtIndex(i)) {
			t.Fatalf("new row %d taken for the freed one", i)
		}
	}
	tabTo(t, f.win, true, f.list.RowAtIndex(2)) // GTK's entry row, kept
	if !s.last.is(f.list.RowAtIndex(2)) {
		t.Fatal("the entry row not remembered")
	}
}

// A Tab is not the tab stop's when the focus is in a popover or dialog
// parented inside it (another native: its own Tab chain), or when an
// ancestor is shut out of the focus chain (a full page's focus trap,
// the story viewer's: its own Tab handler must win).
func TestSingleTabStopYields(t *testing.T) {
	testUI(t)
	f := newTabStopFixture(t, 3)
	s := windowTabStops[nativeOf(f.win)].stops[0]
	pop := gtk.NewPopover()
	inPop := gtk.NewButtonWithLabel("in a popover")
	pop.SetChild(inPop)
	pop.SetParent(f.rows[1])
	t.Cleanup(pop.Unparent)
	if !s.contains(inPop) || s.owns(f.win, inPop) {
		t.Fatal("a popover parented to a row is the stop's")
	}
	if !s.owns(f.win, f.rows[1]) {
		t.Fatal("a row is not the stop's")
	}
	if s.owns(f.win, gtk.NewButton()) { // in no native at all
		t.Fatal("a widget out of any window is the stop's")
	}
	// A stop detached from the window has no ancestor to trap it.
	if !(&tabStop{w: &gtk.NewListBox().Widget}).owns(f.win, f.rows[1]) {
		t.Fatal("a detached stop yields")
	}

	// A trap: an ancestor cannot take the focus.
	focusTo(t, f.win, f.rows[1])
	f.scroll.SetCanFocus(false)
	ts := windowTabStops[nativeOf(f.win)]
	if s.owns(f.win, f.rows[1]) || ts.key(f.win, gdk.KEY_Tab, 0) {
		t.Fatal("Tab taken behind a focus trap")
	}
	wantFocus(t, f.win, f.rows[1])
	f.scroll.SetCanFocus(true)
	tabTo(t, f.win, false, f.after)
}
