package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Sidebar tabs, header menu items and footers (React ChatScreen.tsx: the
// chats/communities/channels/status pill strip, the header ⋮ menu, the
// CallOverlay at the bottom of the sidebar).

// SidebarTab is a registered tab's content.
type SidebarTab interface {
	Root() gtk.Widgetter
	Shown()             // tab selected
	Hidden()            // another tab selected
	Filter(term string) // search bar text
}

// SidebarTabSpec registers a sidebar tab (registerSidebarTab).
type SidebarTabSpec struct {
	ID, Label         string // built-in "chats" (Order 0)
	Order             int
	SearchPlaceholder string // "" hides the search bar on this tab
	New               func(h *Host) SidebarTab
}

// SidebarMenuItem is an entry of the header ⋮ menu; built-in "logout"
// Order 100.
type SidebarMenuItem struct {
	ID, Label string
	Order     int
	Activate  func(h *Host)
}

// SidebarFooterSpec is a widget at the bottom of the sidebar (React
// CallOverlay).
type SidebarFooterSpec struct {
	ID    string
	Order int
	New   func(h *Host) gtk.Widgetter
}

const (
	tabChats       = "chats"
	menuItemLogout = "logout"
	logoutOrder    = 100

	sidebarExtGroup = "sidebar-ext"
	sidebarExtRun   = "run"
)

// sidebarTab is one tab of the strip.
type sidebarTab struct {
	spec   SidebarTabSpec
	tab    SidebarTab // nil for the built-in chats tab
	button *gtk.Button
}

// tabSpecs is the built-in chats tab plus the registered ones, in order.
func tabSpecs(reg []SidebarTabSpec) []SidebarTabSpec {
	chats := SidebarTabSpec{ID: tabChats, Label: "Chats", SearchPlaceholder: searchPlaceholder} // msgids
	out := []SidebarTabSpec{chats}
	for _, s := range reg {
		out = insertOrdered(out, s, func(t SidebarTabSpec) (int, string) { return t.Order, t.ID })
	}
	return out
}

// headerMenuItems is the ⋮ menu: the registered items and Log out, by
// (Order, ID).
func headerMenuItems(reg []SidebarMenuItem) []SidebarMenuItem {
	out := []SidebarMenuItem{{ID: menuItemLogout, Label: menuLogout, Order: logoutOrder}}
	for _, it := range reg {
		out = insertOrdered(out, it, func(m SidebarMenuItem) (int, string) { return m.Order, m.ID })
	}
	return out
}

// headerMenuModelFor builds the ⋮ menu model for items.
func headerMenuModelFor(items []SidebarMenuItem) *gio.Menu {
	m := gio.NewMenu()
	for _, it := range items {
		if it.ID == menuItemLogout {
			m.Append(i18n.T(it.Label), actionLogout)
			continue
		}
		mi := gio.NewMenuItem(i18n.T(it.Label), "")
		mi.SetActionAndTargetValue(sidebarExtGroup+"."+sidebarExtRun, glib.NewVariantString(it.ID))
		m.AppendItem(mi)
	}
	return m
}

// installMenuItems makes the registered ⋮ items activatable from parent.
func (s *Sidebar) installMenuItems(parent *gtk.Box, items []SidebarMenuItem) {
	if len(items) == 0 {
		return
	}
	group := gio.NewSimpleActionGroup()
	run := gio.NewSimpleAction(sidebarExtRun, glib.NewVariantType("s"))
	run.ConnectActivate(func(p *glib.Variant) {
		if p == nil {
			return
		}
		id := p.String()
		for _, it := range items {
			if it.ID == id {
				safeCall("sidebar menu item "+it.ID, func() { it.Activate(s.c.host()) })
				return
			}
		}
	})
	group.AddAction(run)
	parent.InsertActionGroup(sidebarExtGroup, group)
}

// newTabStrip builds the vertical navigation and the tab stack; chatsPage is the
// built-in tab's content.
func (s *Sidebar) newTabStrip(specs []SidebarTabSpec, chatsPage gtk.Widgetter) (strip *gtk.Box, stack *gtk.Stack) {
	strip = gtk.NewBox(gtk.OrientationVertical, 4)
	strip.AddCSSClass("sidebar-tabs")
	stack = gtk.NewStack()
	stack.SetVExpand(true)
	stack.SetVhomogeneous(false) // hidden tabs do not set the minimum height
	for _, spec := range specs {
		t := &sidebarTab{spec: spec}
		if spec.ID == tabChats {
			stack.AddNamed(chatsPage, tabChats)
		} else {
			t.tab = spec.New(s.c.host())
			stack.AddNamed(t.tab.Root(), spec.ID)
		}
		t.button = gtk.NewButton()
		label := i18n.T(spec.Label)
		t.button.SetTooltipText(label)
		setAccessibleLabel(t.button, label)
		t.button.SetChild(s.railIcon(spec.ID))
		t.button.SetCursorFromName("pointer")
		setClass(&t.button.Widget, "active", spec.ID == tabChats)
		t.button.AddCSSClass("sidebar-tab")
		id, pill := spec.ID, t.button
		t.button.ConnectClicked(func() { s.showTab(id, pill) })
		strip.Append(t.button)
		s.tabs = append(s.tabs, t)
	}
	s.tabStack = stack
	return strip, stack
}

// ShowTab selects tab id (unknown IDs are ignored).
func (s *Sidebar) ShowTab(id string) { s.showTab(id, nil) }

// showTab selects tab id; pill is the pill that asked for it (nil: not a
// pill).
func (s *Sidebar) showTab(id string, pill *gtk.Button) {
	s.closeCompose()
	if id == s.curTab || s.tabStack == nil {
		return
	}
	var next *sidebarTab
	for _, t := range s.tabs {
		if t.spec.ID == id {
			next = t
		}
	}
	if next == nil {
		return
	}
	win := windowOf(s.Root)
	var before gtk.Widgetter // the focus before the switch
	if win != nil {
		before = win.Focus()
	}
	for _, t := range s.tabs {
		if t.spec.ID == s.curTab && t.tab != nil {
			t.tab.Hidden()
		}
		setClass(&t.button.Widget, "active", t == next)
		if t.spec.ID == channelsTabID && (t == next || s.curTab == channelsTabID) {
			glyph := railChannels
			if t == next {
				glyph = channelGlyph
			}
			t.button.SetChild(newIcon(glyph, 24, ""))
		}
	}
	s.curTab = id
	s.updateNumberAction()
	title := next.button.TooltipText()
	if id == tabChats {
		title = appName
	}
	s.title.SetText(title)
	s.newChat.SetVisible(id == tabChats)
	s.tabStack.SetVisibleChildName(id)
	setSearchHint(s.search, i18n.T(next.spec.SearchPlaceholder))
	s.searchBar.SetVisible(next.spec.SearchPlaceholder != "")
	if next.tab != nil {
		// Switching tabs leaves the chat list: a pending debounced
		// filter must not land on the other tab's rows.
		s.searchDebounce.cancel()
		next.tab.Shown()
		next.tab.Filter(s.search.Text())
	} else {
		s.list.setQuery(s.search.Text())
		s.refresh()
	}
	s.keepFocusShown(pill, stackMovedFocus(win, before))
}

// stackMovedFocus is the native pointer of the widget a GtkStack page
// switch moved win's focus to (0 = none): when the old page held the
// focus, GtkStack gives it to the new page's first focusable widget —
// possibly a scrolled window around a welcome text, or a row of the new
// tab rather than its pill or search field.
func stackMovedFocus(win *gtk.Window, before gtk.Widgetter) uintptr {
	if win == nil || before == nil || gtk.BaseWidget(before).Mapped() {
		return 0
	}
	if f := win.Focus(); f != nil && !sameObject(f, before) {
		return nativeOf(f)
	}
	return 0
}

// keepFocusShown moves the keyboard focus off a widget the tab switch
// hid. A GtkStack hides its old page by making it child-invisible, which
// GTK does not treat as hiding the focus: the window kept the focus on
// the hidden widget (the composer of the chat the Communities page
// replaced, a row of the chat list), assistive technologies saw no
// focused node and Tab did nothing. The fix runs at high priority after
// the switch, so that what the caller does next (SelectOrAdd opens the
// chat, which focuses its composer) is done first. When the switch
// itself moved the focus (moved, see stackMovedFocus) and it is still
// there, it is placed the same way; a focus the caller chose, or none, is
// left alone.
func (s *Sidebar) keepFocusShown(pill *gtk.Button, moved uintptr) {
	s.focusPill, s.focusMoved = pill, moved
	if s.focusFix {
		return
	}
	s.focusFix = true
	glib.IdleAddPriority(glib.PriorityHigh, func() {
		pill, moved := s.focusPill, s.focusMoved
		s.focusFix, s.focusPill, s.focusMoved = false, nil, 0
		s.refocus(pill, moved)
	})
}

// refocus gives a hidden focus (or one the switch moved) to, in order: the pill that switched the
// tab, the tab's search field, the tab's first focusable widget (its
// list), the tab's pill. (A chat opened from a tab's row takes the focus
// itself: ChatView.Open focuses the composer.)
func (s *Sidebar) refocus(pill *gtk.Button, moved uintptr) {
	win := windowOf(s.Root)
	if win == nil || !win.Mapped() || !gtk.BaseWidget(s.Root).Mapped() {
		return
	}
	if !focusHidden(win) && (moved == 0 || nativeOf(win.Focus()) != moved) {
		return
	}
	if pill != nil && pill.Mapped() && pill.GrabFocus() {
		return
	}
	if s.searchBar.Visible() && s.search.Mapped() && s.search.GrabFocusWithoutSelecting() {
		return
	}
	if page := s.tabStack.VisibleChild(); page != nil && gtk.BaseWidget(page).ChildFocus(gtk.DirTabForward) {
		return
	}
	for _, t := range s.tabs {
		if t.spec.ID == s.curTab && t.button.Mapped() && t.button.GrabFocus() {
			return
		}
	}
}

// focusHidden reports whether win's focus is on a widget not on screen
// (no focus is not hidden: Tab starts from the top then).
func focusHidden(win *gtk.Window) bool {
	f := win.Focus()
	return f != nil && !gtk.BaseWidget(f).Mapped()
}

// CurrentTab is the selected tab's ID.
func (s *Sidebar) CurrentTab() string { return s.curTab }

// TabStripVisible reports whether the pill strip is shown (≥ 2 tabs).
func (s *Sidebar) TabStripVisible() bool { return s.tabStrip != nil && s.tabStrip.Visible() }

// searchChanged routes the search text to the selected tab.
func (s *Sidebar) searchChanged() {
	text := s.search.Text()
	s.updateNumberAction()
	for _, t := range s.tabs {
		if t.spec.ID == s.curTab && t.tab != nil {
			s.searchDebounce.cancel()
			t.tab.Filter(text)
			return
		}
	}
	s.list.setQuery(text)
	s.scheduleFilter()
}
