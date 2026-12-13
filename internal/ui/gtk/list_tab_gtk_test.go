// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// inWidget reports whether w is inside (or is) parent.
func inWidget(w gtk.Widgetter, parent gtk.Widgetter) bool {
	return w != nil && (widgetIs(gtk.BaseWidget(w), gtk.BaseWidget(parent)) || gtk.BaseWidget(w).IsAncestor(parent))
}

// Real account (2026-12-13): Tab from inside the chat list moved row by
// row through every chat (50+ presses to leave). Like GTK's list
// convention (GTK_LIST_TAB_ITEM), Tab now leaves the list and the arrows
// move between rows; Shift+Tab leaves it backwards.
func TestChatListTabLeavesList(t *testing.T) {
	setupCommunities(t)
	var start *chatRow
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"focus a row", func(u *ui) bool {
			if u.sidebar.view.TabBehavior() != gtk.ListTabItem {
				failf("chat list tab behaviour %v", u.sidebar.view.TabBehavior())
			}
			if len(u.sidebar.rows) < 3 {
				return false
			}
			for _, r := range u.sidebar.rows {
				if r.id != "" && r.root.Mapped() {
					start = r
					break
				}
			}
			if start == nil {
				return false
			}
			gtk.BaseWidget(start.root.Parent()).GrabFocus()
			return inWidget(u.window.Focus(), u.sidebar.view)
		}},
		uiStep{"tab", func(u *ui) bool {
			u.window.ChildFocus(gtk.DirTabForward)
			if f := u.window.Focus(); inWidget(f, u.sidebar.view) {
				failf("Tab stayed in the chat list (%s)", gtk.BaseWidget(f).CSSName())
			}
			return true
		}},
		uiStep{"shift+tab", func(u *ui) bool {
			gtk.BaseWidget(start.root.Parent()).GrabFocus()
			u.window.ChildFocus(gtk.DirTabBackward)
			if f := u.window.Focus(); inWidget(f, u.sidebar.view) {
				failf("Shift+Tab stayed in the chat list (%s)", gtk.BaseWidget(f).CSSName())
			}
			return true
		}},
	)...)
}

// The other lists of focusable rows leave on Tab too; the timeline, the
// gallery and the emoji grid (items not focusable: Tab reaches their
// controls) keep cycling.
func TestListTabBehaviours(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	var members *gtk.ListView
	var find func(w gtk.Widgetter)
	find = func(w gtk.Widgetter) {
		b := gtk.BaseWidget(w)
		if lv, ok := w.(*gtk.ListView); ok && b.HasCSSClass("members-list") {
			members = lv
		}
		for c := b.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			find(c)
		}
	}
	find(newMembersPage(h, nil, "", false))
	if members == nil || members.TabBehavior() != gtk.ListTabItem {
		t.Fatalf("members list tab behaviour")
	}
	c := &Context{Ctx: t.Context(), Backend: menuActionsBackend{}, Now: func() time.Time { return menuT0 },
		Dark: func() bool { return false }, Post: func(func()) {}}
	v := NewChatView(c)
	if v.list.TabBehavior() != gtk.ListTabAll {
		t.Fatalf("timeline tab behaviour %v: its controls are reached with Tab", v.list.TabBehavior())
	}
}
