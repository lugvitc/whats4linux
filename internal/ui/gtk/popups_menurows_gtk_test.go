// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// menuRows are the rows of a menu popover, top to bottom: the model
// buttons of a GtkPopoverMenu, else the app's own row buttons (those of
// the recording source menu included).
func menuRows(p *gtk.Popover) []gtk.Widgetter {
	var rows []gtk.Widgetter
	popWalk(p, func(w gtk.Widgetter) bool {
		bw := gtk.BaseWidget(w)
		if bw.Mapped() && (bw.CSSName() == "modelbutton" || bw.HasCSSClass("msg-action") || bw.HasCSSClass("folder-option") || bw.HasCSSClass("voice-source-row")) {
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
	t.Cleanup(func() { pointerInput = false })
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

// menuMetrics is what a menu's rows measure.
type menuMetrics struct {
	heights []int // border-box height of each row
	steps   []int // distance between neighbouring rows of one box
	icons   []int // side of each row icon
	insets  []int // x of each row's first child inside the row
	fonts   []int // Pango size of each row's label
}

func readMenuMetrics(p *gtk.Popover) menuMetrics {
	var m menuMetrics
	rows := menuRows(p)
	for i, row := range rows {
		bw := gtk.BaseWidget(row)
		r, _ := popBoundsIn(row, p)
		m.heights = append(m.heights, r.Dy())
		if i > 0 && sameObject(gtk.BaseWidget(rows[i-1]).Parent(), bw.Parent()) && sameObject(bw.PrevSibling(), rows[i-1]) {
			prev, _ := popBoundsIn(rows[i-1], p)
			m.steps = append(m.steps, r.Min.Y-prev.Min.Y)
		}
		first := true
		popWalk(row, func(w gtk.Widgetter) bool {
			c := gtk.BaseWidget(w)
			if !c.Mapped() {
				return false
			}
			switch v := w.(type) {
			case *gtk.DrawingArea, *gtk.Image:
				m.icons = append(m.icons, c.Width())
			case *gtk.Label:
				m.fonts = append(m.fonts, v.PangoContext().FontDescription().Size())
			default:
				return false
			}
			if first {
				first = false
				cr, _ := popBoundsIn(w, p)
				m.insets = append(m.insets, cr.Min.X-r.Min.X)
			}
			return false
		})
	}
	return m
}

// allEqual reports whether every value of list is want.
func allEqual(list []int, want int) bool {
	for _, v := range list {
		if v != want {
			return false
		}
	}
	return true
}

// The menus disagreed: rows 37 px apart in the sidebar and chat row
// menus, 40 px in the chat header menu (18 px icons), 42 px in the
// message, attach and folder menus (20 px icons), stock rows in the calls
// and status menus and in the context menu of a text field. They share
// one row now: 42 px high, 20 px icon, the text 15 px from the row's
// edge, 14 px font.
func TestMenusShareRowMetrics(t *testing.T) {
	const rowHeight, iconSide, inset = menuRowHeight, 20, 15
	bad := &popProblems{}
	defer bad.report(t)
	var font int // the label font size of the first menu: all share it
	check := func(name string) func(u *ui, p *gtk.Popover) {
		return func(u *ui, p *gtk.Popover) {
			m := readMenuMetrics(p)
			if len(m.heights) < 2 {
				bad.addf("%s: %d rows", name, len(m.heights))
				return
			}
			if font == 0 {
				font = m.fonts[0]
			}
			if !allEqual(m.heights, rowHeight) || !allEqual(m.steps, rowHeight) {
				bad.addf("%s: rows %v high, %v apart, want %d", name, m.heights, m.steps, rowHeight)
			}
			if !allEqual(m.icons, iconSide) {
				bad.addf("%s: icons %v, want %d", name, m.icons, iconSide)
			}
			if !allEqual(m.insets, inset) {
				bad.addf("%s: content starts %v px into the row, want %d", name, m.insets, inset)
			}
			if !allEqual(m.fonts, font) {
				bad.addf("%s: label font sizes %v (Pango units), want %d as in the first menu", name, m.fonts, font)
			}
		}
	}
	var status *gtk.MenuButton
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		popProbe(t, "rows-message", func(u *ui) *gtk.Popover {
			for _, w := range u.chatView.bound {
				if w.msg != nil && w.menu != nil && w.root.Mapped() && rowOnScreen(u.chatView, w) {
					w.menu.open(nil)
					return w.menu.popover
				}
			}
			return nil
		}, check("message menu")),
		popProbe(t, "rows-sidebar", func(u *ui) *gtk.Popover {
			u.sidebar.headerMenu.Popup()
			return u.sidebar.headerMenu.Popover()
		}, check("sidebar menu")),
		popProbe(t, "rows-chat-row", func(u *ui) *gtk.Popover {
			u.sidebar.OpenMenu(fake.M5GroupID)
			return &u.sidebar.menu.popover.Popover
		}, check("chat row menu")),
		popProbe(t, "rows-chat-header", func(u *ui) *gtk.Popover {
			c, _ := u.c.Host().OpenChat()
			toggleChatHeaderMenu(u.c.Host(), c)
			return u.chatView.headerMenu
		}, check("chat header menu")),
		popProbe(t, "rows-attach", func(u *ui) *gtk.Popover {
			u.chatView.input.attach.Popup()
			return u.chatView.input.attach.Popover()
		}, check("attach menu")),
		popProbe(t, "rows-folders", func(u *ui) *gtk.Popover {
			u.sidebar.filters.more.Popup()
			return u.sidebar.filters.more.Popover()
		}, check("folder menu")),
		uiStep{"text for the context menu", func(u *ui) bool {
			u.sidebar.search.GrabFocus()
			return sameObject(u.window.Focus(), u.sidebar.search)
		}},
		popProbe(t, "rows-text-field", func(u *ui) *gtk.Popover {
			u.sidebar.search.ActivateAction("menu.popup", nil)
			return popFind(u.sidebar.search, func(p *gtk.Popover) bool { return p.HasCSSClass("menu") })
		}, check("text field menu")),
		// The status viewer's menus, built on a button of the sidebar.
		uiStep{"a status menu", func(u *ui) bool {
			status = statusMenu(iconMenu, "Status options", "header-button")
			statusPopup(status, statusOption{"user-trash-symbolic", "Delete status", func() {}},
				statusOption{"mail-forward-symbolic", "Forward", func() {}})
			u.sidebar.header.Append(status)
			return true
		}},
		uiStep{"status menu button shown", func(u *ui) bool { return status.Mapped() && status.Width() > 0 }},
		popProbe(t, "rows-status", func(u *ui) *gtk.Popover {
			status.Popup()
			return status.Popover()
		}, check("status menu")),
		stepTab(callsTabID),
		uiStep{"calls tab", func(u *ui) bool { c := visibleCalls(u.c.Host()); return c != nil && c.menu.Mapped() }},
		popProbe(t, "rows-calls", func(u *ui) *gtk.Popover {
			c := visibleCalls(u.c.Host())
			c.menu.SetSensitive(true)
			c.menu.Popup()
			return c.menu.Popover()
		}, check("calls menu")),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"community home", func(u *ui) bool {
			tab := commTab(u)
			if len(tab.order) == 0 {
				return failNow("no community")
			}
			tab.order[0].row.Activate()
			return tab.home != nil
		}},
		popProbe(t, "rows-community", func(u *ui) *gtk.Popover {
			p := popFind(commTab(u).home.root, func(p *gtk.Popover) bool { return p.HasCSSClass("chat-menu") })
			if p == nil {
				return nil
			}
			if mb, ok := p.Parent().(*gtk.MenuButton); ok {
				mb.Popup()
			}
			return p
		}, check("community menu")),
	)...)
}

// At other UI scales the menus still share one row: the scale layer
// scales the same padding and minimum height for all of them.
func TestMenusShareRowMetricsScaled(t *testing.T) {
	for _, percent := range []int{80, 150} {
		t.Run(fmt.Sprintf("%d%%", percent), func(t *testing.T) {
			bad := &popProblems{}
			defer bad.report(t)
			var height, icon int // of the first menu's rows: all share them
			check := func(name string) func(u *ui, p *gtk.Popover) {
				return func(u *ui, p *gtk.Popover) {
					m := readMenuMetrics(p)
					if len(m.heights) < 2 {
						bad.addf("%s: %d rows", name, len(m.heights))
						return
					}
					if height == 0 {
						height, icon = m.heights[0], m.icons[0]
						if (percent > 100) != (height > menuRowHeight) {
							bad.addf("%s: rows %d px high at %d%% (%d at 100%%): the menu does not follow the UI scale", name, height, percent, menuRowHeight)
						}
					}
					if !allEqual(m.heights, height) || !allEqual(m.steps, height) || !allEqual(m.icons, icon) {
						bad.addf("%s at %d%%: rows %v high, %v apart, icons %v, want %d and %d as in the message menu",
							name, percent, m.heights, m.steps, m.icons, height, icon)
					}
				}
			}
			var since time.Time
			runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
				stepLoaded,
				stepOpenSlow(fake.M5GroupID),
				uiStep{"scale", func(u *ui) bool {
					settingsPrefsOf(u.c.Host()).Update(func(s model.Settings) model.Settings {
						s.FontScale = percent
						return s
					}, nil)
					since = time.Now()
					return true
				}},
				uiStep{"restyled", func(u *ui) bool { return uiScalePercent == percent && time.Since(since) > 500*time.Millisecond }},
				popProbe(t, fmt.Sprintf("scaled-%d-message", percent), func(u *ui) *gtk.Popover {
					for _, w := range u.chatView.bound {
						if w.msg != nil && w.menu != nil && w.root.Mapped() && rowOnScreen(u.chatView, w) {
							w.menu.open(nil)
							return w.menu.popover
						}
					}
					return nil
				}, check("message menu")),
				popProbe(t, fmt.Sprintf("scaled-%d-sidebar", percent), func(u *ui) *gtk.Popover {
					u.sidebar.headerMenu.Popup()
					return u.sidebar.headerMenu.Popover()
				}, func(u *ui, p *gtk.Popover) {
					// No icons in this menu: only the rows.
					m := readMenuMetrics(p)
					if !allEqual(m.heights, height) || !allEqual(m.steps, height) {
						bad.addf("sidebar menu at %d%%: rows %v high, %v apart, want %d", percent, m.heights, m.steps, height)
					}
				}),
				popProbe(t, fmt.Sprintf("scaled-%d-chat-header", percent), func(u *ui) *gtk.Popover {
					c, _ := u.c.Host().OpenChat()
					toggleChatHeaderMenu(u.c.Host(), c)
					return u.chatView.headerMenu
				}, check("chat header menu")),
				popProbe(t, fmt.Sprintf("scaled-%d-attach", percent), func(u *ui) *gtk.Popover {
					u.chatView.input.attach.Popup()
					return u.chatView.input.attach.Popover()
				}, check("attach menu")),
				popProbe(t, fmt.Sprintf("scaled-%d-folders", percent), func(u *ui) *gtk.Popover {
					u.sidebar.filters.more.Popup()
					return u.sidebar.filters.more.Popover()
				}, func(u *ui, p *gtk.Popover) {
					m := readMenuMetrics(p)
					if !allEqual(m.heights, height) || !allEqual(m.steps, height) {
						bad.addf("folder menu at %d%%: rows %v high, %v apart, want %d", percent, m.heights, m.steps, height)
					}
				}),
			)...)
		})
	}
}

// menuFocusRow is the row of the menu p that has the keyboard focus.
func menuFocusRow(p *gtk.Popover) *gtk.Widget {
	for _, r := range menuRows(p) {
		if bw := gtk.BaseWidget(r); bw.StateFlags()&gtk.StateFlagFocused != 0 {
			return bw
		}
	}
	return nil
}

// A popover menu that has no active row yet (its first open; every open
// of a menu rebuilt each time, as the chat row menu and the context menu
// of a text field are) moves the focus twice when it opens, and the row
// kept GTK's "focus shown" state although the window had dropped it:
// after Tab, Escape or typing, such a menu opened with the pointer still
// showed its first row highlighted.
func TestPointerOpenedMenuShowsNoFocusedRow(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) { testPointerOpenedMenus(t, look) })
	}
}

func testPointerOpenedMenus(t *testing.T, look popLook) {
	t.Cleanup(func() { pointerInput = false })
	dir := t.TempDir()
	bad := &popProblems{}
	defer bad.report(t)
	hover := popHex("#f3f5f5")
	if look.theme == "dark" {
		hover = popHex("#343535")
	}
	var menu *gtk.Popover
	var since time.Time
	// opened opens a menu after a key press (the window shows the
	// keyboard focus) followed by a press of the pointer (byPointer) or
	// of another key, and checks its focused row once it has painted.
	opened := func(name string, byPointer bool, pop func(u *ui) *gtk.Popover) []uiStep {
		return []uiStep{
			{name + ": open", func(u *ui) bool {
				u.window.SetFocusVisible(true)
				pointerInput = byPointer
				if menu = pop(u); menu == nil {
					return failNow("%s: no menu", name)
				}
				since = time.Now()
				return true
			}},
			{name + ": focus in the menu", func(u *ui) bool {
				f := u.window.Focus()
				return menu.Mapped() && f != nil && gtk.BaseWidget(f).IsAncestor(menu) && time.Since(since) > 400*time.Millisecond
			}},
			{name + ": painted", func(u *ui) bool {
				img, err := popRender(menu, dir)
				if err != nil {
					return false
				}
				// Presses inside an open popover never pass through the
				// window: the popover itself must note them.
				if !pressWatched(&menu.Widget) {
					bad.addf("%s: the open menu does not note key and pointer presses", name)
				}
				row := menuFocusRow(menu)
				if row == nil {
					bad.addf("%s: no row has the focus", name)
					return true
				}
				shown := row.StateFlags()&gtk.StateFlagFocusVisible != 0
				if shown != !byPointer || u.window.FocusVisible() != !byPointer {
					bad.addf("%s: focused row shows the focus: %v, window: %v; want %v for both", name, shown, u.window.FocusVisible(), !byPointer)
				}
				if row.StateFlags()&gtk.StateFlagPrelight != 0 {
					t.Logf("%s: the pointer is on the row, its paint is not checked", name)
					return true
				}
				want := look.sheet
				if !byPointer {
					want = hover
				}
				r, _ := popBoundsIn(row, menu)
				if c := popMainColor(img, r.Inset(3)); !popNear(c, want, 3) {
					bad.addf("%s: focused row painted %v, want %v", name, c, want)
				}
				return true
			}},
			{name + ": picture", func(u *ui) bool { return popSave(t, &u.window.Window, menu, look.theme+"-first-open") }},
			{name + ": close", func(u *ui) bool { menu.Popdown(); return true }},
			{name + ": closed", func(u *ui) bool { return !menu.IsVisible() }},
		}
	}
	sidebarMenu := func(u *ui) *gtk.Popover {
		u.sidebar.headerMenu.Popup()
		return u.sidebar.headerMenu.Popover()
	}
	chatRowMenu := func(u *ui) *gtk.Popover {
		if !u.sidebar.OpenMenu(fake.M5GroupID) {
			return nil
		}
		return &u.sidebar.menu.popover.Popover
	}
	textMenu := func(u *ui) *gtk.Popover {
		u.sidebar.search.ActivateAction("menu.popup", nil)
		return popFind(u.sidebar.search, func(p *gtk.Popover) bool { return p.HasCSSClass("menu") })
	}
	runUISteps(t, newM5(t), Options{Theme: look.theme}, steps(
		stepLoaded,
		opened("sidebar menu, first open, by pointer", true, sidebarMenu),
		opened("chat row menu, by pointer", true, chatRowMenu),
		opened("chat row menu again, by pointer", true, chatRowMenu),
		// From the keyboard (Shift+F10, the Menu key) the same menus keep
		// their highlight.
		opened("chat row menu, by key", false, chatRowMenu),
		uiStep{"a text field with text", func(u *ui) bool {
			u.sidebar.search.SetText("lunch")
			u.sidebar.search.GrabFocus()
			return sameObject(u.window.Focus(), u.sidebar.search)
		}},
		opened("text field menu, by pointer", true, textMenu),
		uiStep{"the text field again", func(u *ui) bool {
			u.sidebar.search.GrabFocus()
			return sameObject(u.window.Focus(), u.sidebar.search)
		}},
		opened("text field menu, by key", false, textMenu),
	)...)
}
