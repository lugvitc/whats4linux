// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
)

// cursorName is w's own cursor name ("" without one).
func cursorName(w gtk.Widgetter) string {
	if c := gtk.BaseWidget(w).Cursor(); c != nil {
		return c.Name()
	}
	return ""
}

// stringListView is a list of n rows; bind receives each bound item.
func stringListView(n int, single bool, bind func(item *gtk.ListItem)) *gtk.ListView {
	items := make([]string, n)
	for i := range items {
		items[i] = "row"
	}
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(func(obj *coreglib.Object) { obj.Cast().(*gtk.ListItem).SetChild(gtk.NewLabel("row")) })
	if bind != nil {
		f.ConnectBind(func(obj *coreglib.Object) { bind(obj.Cast().(*gtk.ListItem)) })
	}
	lv := gtk.NewListView(gtk.NewNoSelection(gtk.NewStringList(items)), &f.ListItemFactory)
	lv.SetSingleClickActivate(single)
	lv.SetSizeRequest(-1, 60)
	return lv
}

// rowsOf are the children of a list view (its rows).
func rowsOf(w gtk.Widgetter) []gtk.Widgetter {
	var out []gtk.Widgetter
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).CSSName() == "row" || gtk.BaseWidget(c).CSSName() == "child" {
			out = append(out, c)
		}
	}
	return out
}

// shownCursor is the cursor GTK shows with the pointer in the middle of
// w (update_cursor in gtkwindow.c: the cursor of the widget picked there
// or of its nearest ancestor with one; pick skips insensitive widgets).
func shownCursor(w gtk.Widgetter) string {
	win := windowOf(w)
	if win == nil {
		return ""
	}
	bw := gtk.BaseWidget(w)
	x, y, ok := pointIn(w, win, float64(bw.Width())/2, float64(bw.Height())/2)
	if !ok {
		return ""
	}
	for p := win.Pick(x, y, gtk.PickDefault); p != nil; p = gtk.BaseWidget(p).Parent() {
		if name := cursorName(p); name != "" {
			return name
		}
	}
	return ""
}

// findCSS is the first descendant of w with CSS name css.
func findCSS(w gtk.Widgetter, css string) gtk.Widgetter {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).CSSName() == css {
			return c
		}
		if f := findCSS(c, css); f != nil {
			return f
		}
	}
	return nil
}

func TestPointerCursors(t *testing.T) {
	testUI(t)
	installPointerCursors() // newUI may have installed them already
	if installPointerCursors() || pointerCursorInstalls() != 1 {
		t.Fatalf("hooks installed %d times", pointerCursorInstalls())
	}
	pointerCursor(nil) // no-op

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	add := func(w gtk.Widgetter) gtk.Widgetter { box.Append(w); return w }

	// Widgets checked with the pointer (shownCursor) first: on screen
	// in a small window.
	btn := add(gtk.NewButtonWithLabel("button"))
	off := gtk.NewButtonWithLabel("insensitive")
	off.SetSensitive(false)
	add(off)
	inner := gtk.NewButtonWithLabel("in a disabled box")
	group := gtk.NewBox(gtk.OrientationHorizontal, 0)
	group.Append(inner)
	add(group)
	custom := gtk.NewButtonWithLabel("custom")
	custom.SetCursorFromName("crosshair")
	add(custom)
	area := gtk.NewBox(gtk.OrientationHorizontal, 0)
	area.Append(gtk.NewLabel("click area"))
	add(area)
	pointerCursor(area)
	flat := gtk.NewButtonFromIconName("open-menu-symbolic")
	flat.AddCSSClass("flat")
	add(flat)
	toggle := add(gtk.NewToggleButtonWithLabel("toggle"))
	link := add(gtk.NewLinkButton("https://example.org"))
	menu := gtk.NewMenuButton()
	menu.SetPopover(gtk.NewPopover()) // insensitive without one
	add(menu)
	check := add(gtk.NewCheckButtonWithLabel("check"))
	radio := gtk.NewCheckButtonWithLabel("radio")
	radio.SetGroup(check.(*gtk.CheckButton))
	add(radio)
	sw := add(gtk.NewSwitch())
	dd := gtk.NewDropDownFromStrings([]string{"a", "b"})
	add(dd)
	entry := gtk.NewEntry()
	add(entry)
	label := add(gtk.NewLabel("label"))

	activated := gtk.NewListBox()
	activated.ConnectRowActivated(func(*gtk.ListBoxRow) {})
	activated.Append(gtk.NewLabel("activatable"))
	fixed := gtk.NewListBoxRow()
	fixed.SetChild(gtk.NewLabel("not activatable"))
	fixed.SetActivatable(false)
	activated.Append(fixed)
	add(activated)
	inert := gtk.NewListBox() // no row-activated handler: rows do nothing
	inert.Append(gtk.NewLabel("inert"))
	add(inert)

	single := add(stringListView(2, true, nil))
	double := add(stringListView(2, false, nil))
	var items []*gtk.ListItem
	mixed := add(stringListView(2, true, func(item *gtk.ListItem) {
		items = append(items, item)
		setListItemActivatable(item, item.Position() == 0)
	}))
	grid := gtk.NewGridView(gtk.NewNoSelection(gtk.NewStringList([]string{"a", "b"})), nil)
	gf := gtk.NewSignalListItemFactory()
	gf.ConnectSetup(func(obj *coreglib.Object) { obj.Cast().(*gtk.ListItem).SetChild(gtk.NewLabel("cell")) })
	grid.SetFactory(&gf.ListItemFactory)
	grid.SetSingleClickActivate(true)
	grid.SetSizeRequest(-1, 40)
	add(grid)

	// A popover menu's items (GtkModelButton) are mapped only when it
	// opens: the rule is checked directly on them.
	group2 := gio.NewSimpleActionGroup()
	group2.AddAction(gio.NewSimpleAction("copy", nil))
	model := gio.NewMenu()
	model.Append("Copy", "t.copy")
	pm := gtk.NewPopoverMenuFromModel(model)
	pm.InsertActionGroup("t", group2)
	pm.SetParent(btn)
	t.Cleanup(pm.Unparent)

	sc := gtk.NewScrolledWindow()
	sc.SetChild(box)
	win := showInWindow(t, sc)
	win.SetDefaultSize(400, 900)
	pumpUntil(t, "rows bound", func() bool { return len(rowsOf(single)) == 2 && len(rowsOf(mixed)) == 2 && len(rowsOf(grid)) == 2 })
	pumpUntil(t, "laid out", func() bool { return gtk.BaseWidget(btn).Width() > 0 && area.Width() > 0 })

	want := func(what string, w gtk.Widgetter, name string) {
		t.Helper()
		if got := cursorName(w); got != name {
			t.Errorf("%s: cursor %q, want %q", what, got, name)
		}
	}
	want("button", btn, "pointer")
	want("flat icon button", flat, "pointer")
	want("toggle button", toggle, "pointer")
	want("link button", link, "pointer")
	want("menu button's button", menu.FirstChild(), "pointer")
	want("check button", check, "pointer")
	want("radio button", radio, "pointer")
	want("switch", sw, "pointer")
	want("drop-down's button", dd.FirstChild(), "pointer")
	want("entry", entry, "")
	want("entry text", findCSS(entry, "text"), "text")
	want("label", label, "")
	wantShown := func(what string, w gtk.Widgetter, name string) {
		t.Helper()
		if got := shownCursor(w); got != name {
			t.Errorf("%s: shown cursor %q, want %q", what, got, name)
		}
	}
	wantShown("insensitive button", off, "") // never picked: its parent's cursor
	want("custom cursor", custom, "crosshair")
	want("click area", area, "pointer")
	want("activated list row", activated.RowAtIndex(0), "pointer")
	want("row not activatable", fixed, "")
	want("row of a list without activation", inert.RowAtIndex(0), "")
	for i, r := range rowsOf(single) {
		want("single-click list row "+string(rune('0'+i)), r, "pointer")
	}
	for _, r := range rowsOf(double) {
		want("double-click list row", r, "")
	}
	for _, r := range rowsOf(grid) {
		want("single-click grid child", r, "pointer")
	}
	mixedRows := rowsOf(mixed)
	want("activatable item row", mixedRows[0], "pointer")
	want("item row not activatable", mixedRows[1], "default")
	mb := findCSS(pm, "modelbutton")
	if mb == nil {
		t.Fatal("no menu item")
	}
	applyPointerCursor(mb)
	want("popover menu item", mb, "pointer")

	// Sensitivity: GTK never picks an insensitive widget (also when a
	// parent is insensitive), so its hand never shows; it shows again
	// once sensitive. A widget's own cursor is never touched.
	wantShown("button", btn, "pointer")
	off.SetSensitive(true)
	wantShown("re-enabled button", off, "pointer")
	off.SetSensitive(false)
	wantShown("disabled button", off, "")
	group.SetSensitive(false)
	wantShown("button in a disabled box", inner, "")
	group.SetSensitive(true)
	wantShown("button in a re-enabled box", inner, "pointer")
	custom.SetSensitive(false)
	want("disabled custom cursor", custom, "crosshair")
	area.SetSensitive(false)
	wantShown("disabled click area", area, "")
	area.SetSensitive(true)
	wantShown("re-enabled click area", area, "pointer")
	pointerCursor(mixedRows[1]) // marked: the row's arrow goes
	want("marked row", mixedRows[1], "pointer")

	// setPointerCursor toggles a click area's hand (a picture whose
	// media has nothing to open); a later map keeps the choice.
	setPointerCursor(area, false)
	want("click area turned off", area, "")
	area.SetVisible(false)
	area.SetVisible(true)
	want("click area off after a remap", area, "")
	setPointerCursor(area, true)
	want("click area on", area, "pointer")
	setPointerCursor(custom, false)
	setPointerCursor(custom, true)
	want("own cursor kept by setPointerCursor", custom, "crosshair")
	setPointerCursor(nil, true) // no-op

	// A list box row that becomes (in)activatable after it was mapped
	// (rows refilled in place) follows it.
	row0 := activated.RowAtIndex(0)
	setListBoxRowActivatable(row0, false)
	want("list box row made inactive", row0, "")
	if row0.Activatable() {
		t.Fatal("row flag not cleared")
	}
	setListBoxRowActivatable(row0, true)
	want("list box row made active", row0, "pointer")
	setListBoxRowActivatable(fixed, true)
	want("fixed row made active", fixed, "pointer")
	setListBoxRowActivatable(inert.RowAtIndex(0), true)
	want("row of a list without activation made active", inert.RowAtIndex(0), "")

	// Rebinding flips a row between activatable and not.
	if len(items) < 2 {
		t.Fatalf("bound %d items", len(items))
	}
	setListItemActivatable(items[0], false)
	want("row made inactive", mixedRows[0], "default")
	setListItemActivatable(items[0], true)
	want("row made active", mixedRows[0], "pointer")
	if items[0].Activatable() != true {
		t.Fatal("item flag not set")
	}
}

// In the app (newUI installs the hooks): chat rows, sidebar tabs and
// the header title get the hand; the composer's text keeps the text
// cursor and the Send button shows the hand only while it can send (GTK
// does not pick it while it is insensitive).
func TestPointerCursorsInApp(t *testing.T) {
	b := newExtBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"cursors", func(u *ui) bool {
			rows := rowsOf(u.sidebar.view)
			if len(rows) == 0 {
				return false
			}
			for _, r := range rows {
				if cursorName(r) != "pointer" {
					failf("chat row cursor %q", cursorName(r))
				}
			}
			for _, tab := range u.sidebar.tabs {
				if cursorName(tab.button) != "pointer" {
					failf("sidebar tab cursor %q", cursorName(tab.button))
				}
			}
			k := u.chatView.input
			if cursorName(k.view) != "text" {
				failf("composer text cursor %q", cursorName(k.view))
			}
			if c := shownCursor(k.send); c == "pointer" {
				failf("disabled Send shows the hand")
			}
			k.buf.SetText("hi")
			return true
		}},
		uiStep{"send enabled", func(u *ui) bool {
			k := u.chatView.input
			if !k.send.IsSensitive() || k.send.Width() == 0 {
				return false
			}
			if c := shownCursor(k.send); c != "pointer" {
				failf("Send cursor %q", c)
			}
			k.buf.SetText("")
			return true
		}},
	)...)
}

// The emoji grid shows the hand over an emoji cell only: not over a
// category title, the side padding, empty cells or outside the rows.
func TestEmojiGridCursor(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	tray, _ := trayWindow(t, trayHost(), 420, nil)
	g := tray.grid
	// A title, then a short row (empty cells after its two emojis).
	g.setRows([]emoji.LayoutRow{
		{Kind: emoji.RowLabel, Category: emoji.SmileysPeople},
		{Kind: emoji.RowEmojis, Category: emoji.SmileysPeople, Emojis: []string{"😀", "😁"}},
	})
	laidOut := func(pos int) bool {
		r := g.bound[pos]
		return r != nil && r.pos == pos && gtk.BaseWidget(r.root).Height() > 0
	}
	if !iterate(func() bool { return laidOut(0) && laidOut(1) }) {
		t.Fatal("rows not laid out")
	}
	label, full := g.bound[0], g.bound[1]
	at := func(r *gridRow, x float64) string {
		b, ok := gtk.BaseWidget(r.root).ComputeBounds(g.list)
		if !ok {
			t.Fatal("row not in the list")
		}
		g.pointerAt(float64(b.X())+x, float64(b.Y())+float64(b.Height())/2)
		return cursorName(g.list)
	}
	if c := at(full, emojiHPad+emojiCellSize/2); c != "pointer" {
		t.Errorf("emoji cell: cursor %q", c)
	}
	if c := at(full, 1); c != "" {
		t.Errorf("side padding: cursor %q", c)
	}
	if c := at(full, emojiHPad+float64(len(full.emojis))*emojiCellSize+emojiCellSize/2); c != "" {
		t.Errorf("empty cell: cursor %q", c)
	}
	at(full, emojiHPad+emojiCellSize/2)
	if c := at(label, emojiHPad+emojiCellSize/2); c != "" {
		t.Errorf("category title: cursor %q", c)
	}
	at(full, emojiHPad+emojiCellSize/2)
	g.pointerAt(-1, -1) // the pointer left
	if c := cursorName(g.list); c != "" {
		t.Errorf("after leave: cursor %q", c)
	}
}
