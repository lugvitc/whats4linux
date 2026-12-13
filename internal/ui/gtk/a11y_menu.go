package gtkui

import (
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Menu item names. GTK 4.24's GtkPopoverMenu builds its items as
// GtkModelButtons labelled by (relation) their label child, which has the
// presentation role, so the item (role menu item) gets an empty name: Orca read the ⋮ menu's
// "Starred messages", "Settings" and "Log out" as unnamed menu items.
// guardPopover names the items after their labels each time a popover is
// shown (a menu model change rebuilds them).

// isMenuItemRole reports whether role is a menu item role.
func isMenuItemRole(role gtk.AccessibleRole) bool {
	return role == gtk.AccessibleRoleMenuItem || role == gtk.AccessibleRoleMenuItemCheckbox ||
		role == gtk.AccessibleRoleMenuItemRadio
}

// nameMenuItems sets the accessible label of each menu item under w to the
// text of its first non-blank label (items without one are left alone).
func nameMenuItems(w gtk.Widgetter) {
	if w == nil {
		return
	}
	b := gtk.BaseWidget(w)
	if isMenuItemRole(b.AccessibleRole()) {
		if text := labelTextUnder(b); text != "" {
			// The item's labelled-by points at that presentation label,
			// which names nothing and wins over a label property.
			b.ResetRelation(gtk.AccessibleRelationLabelledBy)
			setAccessibleLabel(b, text)
		}
	}
	for c := b.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		nameMenuItems(c)
	}
}

// labelTextUnder is the text of the first non-blank GtkLabel under w.
func labelTextUnder(w *gtk.Widget) string {
	for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l, ok := c.(*gtk.Label); ok {
			if text := strings.TrimSpace(l.Text()); text != "" {
				return text
			}
			continue
		}
		if text := labelTextUnder(gtk.BaseWidget(c)); text != "" {
			return text
		}
	}
	return ""
}

// popoverNameItems is guardPopover's "show" handler (it takes the
// instance: a closure over the popover would keep it alive). Only a
// popover menu has unnamed items; other popovers (emoji and reaction
// pickers, ...) are not walked.
func popoverNameItems(w gtk.Widgetter) {
	if isPopoverMenu(w) {
		nameMenuItems(w)
	}
}

// isPopoverMenu reports whether w is a GtkPopoverMenu (by GType: the Go
// wrapper a signal hands over may be a plain *gtk.Popover).
func isPopoverMenu(w gtk.Widgetter) bool {
	if w == nil {
		return false
	}
	if _, ok := w.(*gtk.PopoverMenu); ok {
		return true
	}
	return coreglib.InternObject(w).Type().IsA(gtk.GTypePopoverMenu)
}
