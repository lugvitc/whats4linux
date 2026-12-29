// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// focusedForwardRow is the row with the keyboard focus (nil = none).
func focusedForwardRow(d *forwardDialog) *forwardRow {
	for _, r := range d.rows {
		if p := gtk.BaseWidget(r.box).Parent(); p != nil && gtk.BaseWidget(p).HasFocus() {
			return r
		}
	}
	return nil
}

// Real account with Orca (2026-12-13): the forward picker's search field
// had no role or name, its rows and checkboxes no names, Space on a row did
// nothing (only Return toggled) and the focused row showed no focus ring.
func TestForwardDialogA11y(t *testing.T) {
	setupForward(t)
	probe := newATSPIProbe(t)
	var d *forwardDialog
	var first string
	runUISteps(t, newM3(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"open", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(chat.ID, fake.M3MsgQuoteTarget)
			d = forwardOpen(h, chat, m, nil)
			return d != nil
		}},
		uiStep{"loaded", func(u *ui) bool { return d.loaded && len(d.shown) >= 2 && len(d.rows) > 0 && focusedRowsBound(d) }},
		uiStep{"names", func(u *ui) bool {
			if d.search.AccessibleRole() != gtk.AccessibleRoleSearchBox ||
				!gtk.TestAccessibleHasProperty(d.search, gtk.AccessiblePropertyLabel) || d.search.PlaceholderText() != "Search name or number" {
				failf("search field role %v", d.search.AccessibleRole())
			}
			for _, r := range d.rows {
				if r.id == "" {
					continue
				}
				name := d.names[r.id]
				if r.item == nil || r.item.AccessibleLabel() != name {
					failf("row %s accessible label %q, want %q", r.id, r.item.AccessibleLabel(), name)
				}
				if !gtk.TestAccessibleHasProperty(r.check, gtk.AccessiblePropertyLabel) {
					failf("checkbox of %s has no accessible label", r.id)
				}
			}
			if d.list.TabBehavior() != gtk.ListTabItem {
				failf("tab behaviour %v: Tab should leave the list", d.list.TabBehavior())
			}
			if d.spaceKeys == nil || d.spaceKeys.PropagationPhase() != gtk.PhaseCapture {
				failf("Space controller must run in the capture phase (before the row's own Space binding)")
			}
			first = d.shown[0].ID
			d.list.ScrollTo(0, gtk.ListScrollFocus, nil)
			return true
		}},
		uiStep{"focused", func(u *ui) bool {
			r := focusedForwardRow(d)
			if r == nil || r.id != first {
				for _, r := range d.rows {
					if r.pos == 0 {
						gtk.BaseWidget(gtk.BaseWidget(r.box).Parent()).GrabFocus()
					}
				}
				return false
			}
			// Space toggles the focused row, like a check list.
			if !d.spaceKey(gdk.KEY_space, 0, 0) || !slices.Contains(d.selected, first) || !r.check.Active() {
				failf("Space did not check the focused row (%v)", d.selected)
			}
			if !d.spaceKey(gdk.KEY_space, 0, 0) || slices.Contains(d.selected, first) || r.check.Active() {
				failf("Space did not uncheck the focused row (%v)", d.selected)
			}
			if !d.spaceKey(gdk.KEY_KP_Space, 0, gdk.LockMask) || !slices.Contains(d.selected, first) {
				failf("keypad Space with Caps Lock did not toggle (%v)", d.selected)
			}
			d.toggle(r.pos)
			// Other keys and modified Space are left to GTK.
			if d.spaceKey(gdk.KEY_a, 0, 0) || d.spaceKey(gdk.KEY_space, 0, gdk.ControlMask) || len(d.selected) != 0 {
				failf("a non-Space key was taken (%v)", d.selected)
			}
			return true
		}},
		stepATSPI(probe, "search entry", func() []string { return []string{"entry", "Search name or number"} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("editable") {
				failf("forward search entry: %+v", r)
			}
		}),
		stepATSPI(probe, "row name", func() []string { return []string{"exact", d.names[first], "list item"} }, func(u *ui, r atspiReply) {
			if !r.Found || r.Name != d.names[first] {
				failf("forward row: %+v", r)
			}
		}),
		stepATSPI(probe, "checkbox name", func() []string { return []string{"exact", d.names[first], "check box"} }, func(u *ui, r atspiReply) {
			if !r.Found || r.Name != d.names[first] {
				failf("forward checkbox: %+v", r)
			}
		}),
		uiStep{"space without focus", func(u *ui) bool {
			d.search.GrabFocus()
			if d.spaceKey(gdk.KEY_space, 0, 0) || len(d.selected) != 0 {
				failf("Space in the search field was taken")
			}
			d.close()
			return true
		}},
	)...)
}

// focusedRowsBound reports whether every row widget is bound to a chat.
func focusedRowsBound(d *forwardDialog) bool {
	for _, r := range d.rows {
		if r.id == "" {
			return false
		}
	}
	return true
}
