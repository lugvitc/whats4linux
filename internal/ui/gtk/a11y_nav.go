package gtkui

import (
	"strings"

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
// side panel, and it brings its own icons and frame.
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
// Keyboard and pointer behave as before: list items are not selectable
// (arrows only move the focus, Enter or a click activates), and a ListBox
// selection made while the row has the focus (arrows, a click) is the
// keyboard's or pointer's, which the list's own activation handles.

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

// atActivatableListBox lets assistive technologies open a row of list
// through AT-SPI Selection.SelectChild (gtk_list_box_select_row): a row
// selected on its own — not with the focus (arrow keys, a click) and not as
// part of an activation (gtk_list_box_row_activate selects, then activates)
// — is activated on the next idle, as Enter would, and unselected. Other
// selections are dropped once their activation ran, so the list looks and
// behaves as with no selection. Main thread.
func atActivatableListBox(list *gtk.ListBox) {
	list.SetSelectionMode(gtk.SelectionSingle)
	var pending *gtk.ListBoxRow // selected on its own, not activated yet
	list.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil {
			return
		}
		if focusWithin(&row.Widget) {
			list.UnselectRow(row)
			return
		}
		pending = row
		// Not now: the AT-SPI request reads the row's selected state
		// after the signal, an activation may follow at once, and
		// activating may rebuild the list.
		glib.IdleAdd(func() {
			if pending == nil || !widgetIs(&pending.Widget, &row.Widget) {
				return // activated, or another row selected, meanwhile
			}
			pending = nil
			if !row.IsSelected() || !inListBox(row, list) {
				return // unselected or removed meanwhile
			}
			// GtkListBoxRow::activate selects the row too, a no-op while
			// it is still selected (no new signal); a non-activatable row
			// is not activated.
			row.Activate()
			if row.IsSelected() && inListBox(row, list) {
				list.UnselectRow(row)
			}
		})
	})
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if pending != nil && widgetIs(&pending.Widget, &row.Widget) {
			pending = nil // the selection was this activation's
		}
		if row.IsSelected() {
			list.UnselectRow(row)
		}
	})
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

// focusWithin reports whether w or a descendant has its window's focus.
func focusWithin(w *gtk.Widget) bool {
	root := w.Root()
	if root == nil {
		return false
	}
	f := root.Focus()
	if f == nil {
		return false
	}
	fw := gtk.BaseWidget(f)
	return widgetIs(fw, w) || fw.IsAncestor(w)
}
