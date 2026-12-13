// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// menuItemsOf lists the menu item widgets (GtkModelButton) under w.
func menuItemsOf(w gtk.Widgetter) []*gtk.Widget {
	var out []*gtk.Widget
	b := gtk.BaseWidget(w)
	if isMenuItemRole(b.AccessibleRole()) {
		out = append(out, b)
	}
	for c := b.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, menuItemsOf(c)...)
	}
	return out
}

// Real account with Orca (2026-12-13): the ⋮ menu's items (Starred
// messages, Settings, Log out) were menu items with empty names: GTK 4.24
// labels a GtkModelButton by its label child, which has the presentation
// role and names nothing. Every guarded popover menu names its items after their labels.
func TestMenuItemsHaveNames(t *testing.T) {
	setupStar(t)
	settingsRegisterExtensions()
	probe := newATSPIProbe(t)
	var pop *gtk.Popover
	runUISteps(t, newM3(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"open", func(u *ui) bool {
			pop = u.sidebar.headerMenu.Popover()
			pop.SetAutohide(false) // no input serial for a grab
			u.sidebar.headerMenu.Popup()
			return pop.Mapped()
		}},
		uiStep{"gtk names", func(u *ui) bool {
			items := menuItemsOf(pop)
			if len(items) != 3 {
				failf("%d menu items", len(items))
			}
			for _, it := range items {
				if !gtk.TestAccessibleHasProperty(it, gtk.AccessiblePropertyLabel) {
					failf("menu item without a name")
				}
			}
			return true
		}},
		stepATSPI(probe, "starred item", func() []string { return []string{"exact", "Starred messages", "menu item"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("no menu item named Starred messages")
			}
		}),
		stepATSPI(probe, "settings item", func() []string { return []string{"exact", "Settings", "menu item"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("no menu item named Settings")
			}
		}),
		stepATSPI(probe, "logout item", func() []string { return []string{"exact", "Log out", "menu item"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("no menu item named Log out")
			}
		}),
		uiStep{"chat menu", func(u *ui) bool {
			u.sidebar.headerMenu.Popdown()
			u.sidebar.menu.popover.SetAutohide(false)
			if !u.sidebar.OpenMenu(fake.GroupChatID) {
				failf("chat menu did not open")
			}
			return true
		}},
		uiStep{"chat menu names", func(u *ui) bool {
			if !u.sidebar.menu.popover.Mapped() {
				return false
			}
			items := menuItemsOf(u.sidebar.menu.popover)
			if len(items) < 3 {
				failf("%d chat menu items", len(items))
			}
			for _, it := range items {
				if !gtk.TestAccessibleHasProperty(it, gtk.AccessiblePropertyLabel) {
					failf("chat menu item without a name")
				}
			}
			u.sidebar.menu.popover.Popdown()
			return true
		}},
	)...)
}

// An item without a label text (icon only) gets no empty name; a widget
// tree without menu items is left alone.
func TestNameMenuItemsEdgeCases(t *testing.T) {
	testUI(t)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	plain := gtk.NewBox(gtk.OrientationHorizontal, 0)
	plain.Append(gtk.NewLabel("not an item"))
	box.Append(plain)
	item := gtk.NewBox(gtk.OrientationHorizontal, 0)
	item.SetObjectProperty("accessible-role", gtk.AccessibleRoleMenuItem)
	box.Append(item)
	nameMenuItems(box)
	if gtk.TestAccessibleHasProperty(item, gtk.AccessiblePropertyLabel) {
		t.Fatal("an item without a label was named")
	}
	item.Append(gtk.NewLabel("  "))
	nameMenuItems(box)
	if gtk.TestAccessibleHasProperty(item, gtk.AccessiblePropertyLabel) {
		t.Fatal("an item with a blank label was named")
	}
	nested := gtk.NewBox(gtk.OrientationHorizontal, 0)
	nested.Append(gtk.NewLabel("Mute"))
	item.Append(nested)
	nameMenuItems(box)
	if !gtk.TestAccessibleHasProperty(item, gtk.AccessiblePropertyLabel) {
		t.Fatal("a nested label did not name the item")
	}
	if gtk.TestAccessibleHasProperty(plain, gtk.AccessiblePropertyLabel) {
		t.Fatal("a non-item was named")
	}
	nameMenuItems(nil)
}

// Review (2026-12-13): the guards' "show" handler walked every guarded
// popover (emoji picker, reaction picker, ...). Only a popover menu (whose
// GtkModelButtons lack names) is walked.
func TestPopoverNameItemsOnlyMenus(t *testing.T) {
	testUI(t)
	item := gtk.NewBox(gtk.OrientationHorizontal, 0)
	item.SetObjectProperty("accessible-role", gtk.AccessibleRoleMenuItem)
	item.Append(gtk.NewLabel("Pick"))
	p := gtk.NewPopover()
	p.SetChild(item)
	popoverNameItems(p)
	if gtk.TestAccessibleHasProperty(item, gtk.AccessiblePropertyLabel) {
		t.Fatal("a plain popover's tree was walked")
	}
	if isPopoverMenu(nil) || isPopoverMenu(p) || !isPopoverMenu(gtk.NewPopoverMenuFromModel(nil)) {
		t.Fatal("isPopoverMenu")
	}
	popoverNameItems(nil)
}
