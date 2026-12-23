// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// menuRows are the rows of a menu popover, top to bottom: the model
// buttons of a GtkPopoverMenu, else the app's own row buttons.
func menuRows(p *gtk.Popover) []gtk.Widgetter {
	var rows []gtk.Widgetter
	popWalk(p, func(w gtk.Widgetter) bool {
		bw := gtk.BaseWidget(w)
		if bw.Mapped() && (bw.CSSName() == "modelbutton" || bw.HasCSSClass("msg-action") || bw.HasCSSClass("folder-option")) {
			rows = append(rows, w)
		}
		return false
	})
	return rows
}

// A GtkPopoverMenu marks its first row as selected when it opens, and
// the app painted a selected row like a hovered one: the sidebar's ⋮
// menu, opened with the mouse, showed "Starred messages" highlighted
// with the pointer still on the button. Only a row under the pointer or
// one reached with the keyboard is highlighted.
func TestMenuOpensWithoutHighlightedRow(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) { testMenuHighlight(t, look) })
	}
}

func testMenuHighlight(t *testing.T, look popLook) {
	dir := t.TempDir()
	bad := &popProblems{}
	defer bad.report(t)
	hover := popHex("#f3f5f5")
	if look.theme == "dark" {
		hover = popHex("#343535")
	}
	var menu *gtk.Popover
	var since time.Time
	// rowPaints sets a state on a row of the open menu and checks what
	// the row paints once the 120 ms colour transition is over. A row
	// the compositor's pointer happens to rest on is highlighted for
	// real: such a row is left out.
	rowPaints := func(name string, row int, set func(u *ui, row *gtk.Widget), want color.NRGBA) []uiStep {
		skip := false
		return []uiStep{
			{name + ": set", func(u *ui) bool {
				rows := menuRows(menu)
				if len(rows) <= row {
					bad.addf("%s: %d rows", name, len(rows))
					skip = true
					return true
				}
				w := gtk.BaseWidget(rows[row])
				if skip = w.StateFlags()&gtk.StateFlagPrelight != 0; skip {
					t.Logf("%s: the pointer is on the row, not checked", name)
					return true
				}
				set(u, w)
				since = time.Now()
				return true
			}},
			{name + ": painted", func(u *ui) bool {
				if skip {
					return true
				}
				if time.Since(since) < 300*time.Millisecond {
					return false
				}
				img, err := popRender(menu, dir)
				if err != nil {
					return false
				}
				w := menuRows(menu)[row]
				r, _ := popBoundsIn(w, menu)
				if c := popMainColor(img, r.Inset(3)); !popNear(c, want, 3) {
					bad.addf("%s: row painted %v, want %v (state %v)", name, c, want, gtk.BaseWidget(w).StateFlags())
				}
				return true
			}},
		}
	}
	open := func(name string, pop func(u *ui) *gtk.Popover) []uiStep {
		return []uiStep{
			{name + ": open", func(u *ui) bool {
				if menu = pop(u); menu == nil {
					return failNow("%s: no menu", name)
				}
				since = time.Now()
				return true
			}},
			{name + ": mapped", func(u *ui) bool { return menu.Mapped() && time.Since(since) > 400*time.Millisecond }},
		}
	}
	closeMenu := []uiStep{
		{"picture", func(u *ui) bool { return popSave(t, &u.window.Window, menu, look.theme+"-menu-highlight") }},
		{"close", func(u *ui) bool { menu.Popdown(); return true }},
		{"closed", func(u *ui) bool { return !menu.IsVisible() }},
	}
	sidebarMenu := func(u *ui) *gtk.Popover {
		u.sidebar.headerMenu.Popup()
		return u.sidebar.headerMenu.Popover()
	}
	selected := func(_ *ui, row *gtk.Widget) { row.SetStateFlags(gtk.StateFlagSelected, false) }
	none := func(*ui, *gtk.Widget) {}
	runUISteps(t, newM5(t), Options{Theme: look.theme}, steps(
		stepLoaded,
		// What GTK does to the first row when a menu opens: selected.
		open("sidebar menu", sidebarMenu),
		rowPaints("sidebar menu, selected row", 0, selected, look.sheet),
		rowPaints("sidebar menu, row under the pointer", 1, func(_ *ui, row *gtk.Widget) {
			row.SetStateFlags(gtk.StateFlagPrelight, false)
		}, hover),
		closeMenu,
		open("chat row menu", func(u *ui) *gtk.Popover {
			if !u.sidebar.OpenMenu(fake.M5GroupID) {
				return nil
			}
			return &u.sidebar.menu.popover.Popover
		}),
		rowPaints("chat row menu, selected row", 0, selected, look.sheet),
		closeMenu,
		// After typing GTK shows the keyboard focus for good, and the
		// first row has the focus. A menu opened with the keyboard keeps
		// its highlight there; one opened with the pointer has none (the
		// window forgets the focus display).
		uiStep{"a key opens the menu", func(u *ui) bool {
			u.window.SetFocusVisible(true)
			pointerInput = false
			return true
		}},
		open("menu opened with a key", sidebarMenu),
		uiStep{"focus in the menu", func(u *ui) bool {
			f := u.window.Focus()
			return f != nil && gtk.BaseWidget(f).IsAncestor(menu)
		}},
		rowPaints("menu opened with a key, focused row", 0, none, hover),
		closeMenu,
		uiStep{"typing, then the pointer opens the menu", func(u *ui) bool {
			u.window.SetFocusVisible(true)
			pointerInput = true
			return true
		}},
		open("menu opened with the pointer after typing", sidebarMenu),
		uiStep{"focus in the menu again", func(u *ui) bool {
			f := u.window.Focus()
			return f != nil && gtk.BaseWidget(f).IsAncestor(menu)
		}},
		rowPaints("menu opened with the pointer after typing, focused row", 0, none, look.sheet),
		closeMenu,
	)...)
}
