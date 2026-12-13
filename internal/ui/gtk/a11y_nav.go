package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Accessibility of the navigation widgets: the search fields and the lists
// whose rows open something (chats, channels, communities, statuses,
// members).
//
// Search fields. A bare GtkText has the accessible role NONE (GTK expects
// a GtkEntry or GtkSearchEntry around it to present it), and AT-SPI leaves
// role-none accessibles out of the tree: screen readers saw no entry and no
// focused node while it had the keyboard focus. newSearchText gives the
// field the search-box role (AT-SPI "entry": editable, with the Text and
// EditableText interfaces) and setSearchHint its accessible name. A
// GtkSearchEntry was not used: it consumes Escape itself (stop-search), so
// Escape in the field would no longer leave the archived list or close the
// side panel, and it brings its own icons and frame. It would not read
// differently either: AT-SPI has no search box role, and GTK 4.24 maps
// the search-box role (GtkSearchEntry's too) to "entry"; the accessible
// role-description is not exported (TestSearchFieldRoleIsSearchEntryRole).
//
// Rows. A list item exposes no activation to AT-SPI: its Action interface
// lists only the enabled parameterless actions of the GtkListItemWidget
// ("listitem.scroll-to"), and Orca's click strategies only match the
// action names click/press/jump/open/activate, which no widget action
// (always "prefix.name") can be. What assistive technologies do use on a
// list is the Selection interface (Orca reads each item's selected state;
// Selection.SelectChild picks an item), so the lists get a selection model
// whose selection opens the row:
//
//   - the chat list (a GtkListView) selects the open chat, so "selected"
//     means open; selecting another item opens it (Sidebar.selectionChanged);
//   - the GtkListBox lists (atActivatableListBox) treat an AT selection as an
//     activation and clear it again.
//
// Keyboard and pointer behave as before: list items are not selectable,
// and ListBox lists turn selection off while they handle input (arrows
// only move the focus, Enter or a click activates).

// newSearchText is a gtk.Text presented to assistive technologies as a
// search box. The role must be set before the accessible is realized.
func newSearchText() *gtk.Text {
	t := gtk.NewText()
	t.SetObjectProperty("accessible-role", gtk.AccessibleRoleSearchBox)
	return t
}

// setSearchHint sets the field's placeholder and accessible name.
func setSearchHint(t *gtk.Text, hint string) {
	t.SetPlaceholderText(hint)
	settingsA11yLabelC(t, hint)
}

// atListBox makes AT-SPI Selection.SelectChild (gtk_list_box_select_row)
// open a row of a GtkListBox: a row selected on its own is activated on
// the next idle, as Enter would, and unselected. Keyboard and pointer input
// never selects: a capture-phase controller switches the list to
// SelectionNone while an input event is handled (arrows only move the
// focus, Enter and clicks activate — as before, with no selection flash)
// and back to SelectionSingle right after, at high priority so an AT-SPI
// request (default priority) never finds it off. Unlike a focus test, this
// lets a screen-reader user select the row the keyboard focus is on.
// A selection made by an activation (GtkListBoxRow::activate selects, then
// activates) is dropped, not activated again. Main thread.
type atListBox struct {
	list      *gtk.ListBox
	pending   *gtk.ListBoxRow // selected on its own, not activated yet
	restoring bool            // the switch back to SelectionSingle is queued
}

func atActivatableListBox(list *gtk.ListBox) *atListBox {
	a := &atListBox{list: list}
	list.SetSelectionMode(gtk.SelectionSingle)
	input := gtk.NewEventControllerLegacy()
	input.SetPropagationPhase(gtk.PhaseCapture)
	input.ConnectEvent(func(ev gdk.Eventer) bool {
		if selectingInput(ev) {
			a.input()
		}
		return false
	})
	list.AddController(input)
	// GTK selects the row the focus enters (Tab into the list), which is
	// no AT-SPI request either: selection is off for that move too.
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(a.focusEntered)
	list.AddController(focus)
	list.ConnectRowSelected(a.rowSelected)
	list.ConnectRowActivated(a.rowActivated)
	return a
}

// selectingInput reports whether ev (keys, buttons, touch) can select a
// row. By type: gotk4's gdk.BaseEvent(ev).EventType() reads 0 (Delete)
// for every event.
func selectingInput(ev gdk.Eventer) bool {
	switch ev.(type) {
	case *gdk.KeyEvent, *gdk.ButtonEvent, *gdk.TouchEvent:
		return true
	}
	return false
}

// input turns selection off until the event being handled is done.
func (a *atListBox) input() {
	if a.list.SelectionMode() != gtk.SelectionNone {
		a.list.SetSelectionMode(gtk.SelectionNone)
	}
	if a.restoring {
		return
	}
	a.restoring = true
	glib.IdleAddPriority(glib.PriorityHigh, func() {
		a.restoring = false
		a.list.SetSelectionMode(gtk.SelectionSingle)
	})
}

// focusEntered turns selection off for the focus move that brings the
// focus into the list (GTK selects the row it lands on after this) and
// drops a selection such a move already made.
func (a *atListBox) focusEntered() {
	if row := a.pending; row != nil && row.IsFocus() {
		a.pending = nil
		if row.IsSelected() && inListBox(row, a.list) {
			a.list.UnselectRow(row)
		}
	}
	a.input()
}

func (a *atListBox) rowSelected(row *gtk.ListBoxRow) {
	if row == nil {
		return
	}
	a.pending = row
	// Not now: the AT-SPI request reads the row's selected state after
	// the signal, an activation may follow at once, and activating may
	// rebuild the list.
	glib.IdleAdd(func() {
		if a.pending == nil || !widgetIs(&a.pending.Widget, &row.Widget) {
			return // activated, or another row selected, meanwhile
		}
		a.pending = nil
		if !row.IsSelected() || !inListBox(row, a.list) {
			return // unselected or removed meanwhile
		}
		// GtkListBoxRow::activate selects the row too, a no-op while it
		// is still selected (no new signal); a non-activatable row is
		// not activated.
		row.Activate()
		if row.IsSelected() && inListBox(row, a.list) {
			a.list.UnselectRow(row)
		}
	})
}

func (a *atListBox) rowActivated(row *gtk.ListBoxRow) {
	if a.pending != nil && widgetIs(&a.pending.Widget, &row.Widget) {
		a.pending = nil // the selection was this activation's
	}
	if row.IsSelected() {
		a.list.UnselectRow(row)
	}
}

// inListBox reports whether row is (still) a row of list.
func inListBox(row *gtk.ListBoxRow, list *gtk.ListBox) bool {
	p := row.Parent()
	return p != nil && widgetIs(gtk.BaseWidget(p), &list.Widget)
}

// atActivatableListView makes sel (list's model) the AT-SPI way to open
// a row: a selection activates the item on the next idle (list.activate-item,
// as Enter would) and is cleared. The factory must make its items
// non-selectable, so that arrows and clicks never select. Main thread.
func atActivatableListView(list *gtk.ListView, sel *gtk.SingleSelection) {
	sel.SetAutoselect(false)
	sel.SetCanUnselect(true)
	sel.UnselectAll() // what autoselect picked
	sel.ConnectSelectionChanged(func(uint, uint) {
		pos := sel.Selected()
		if pos == gtk.INVALID_LIST_POSITION {
			return
		}
		glib.IdleAdd(func() {
			if sel.Selected() != pos {
				return // changed meanwhile
			}
			sel.UnselectAll()
			list.ActivateAction("list.activate-item", glib.NewVariantUint32(uint32(pos)))
		})
	})
}

// joinNonEmpty joins the non-empty parts with sep.
func joinNonEmpty(sep string, parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
