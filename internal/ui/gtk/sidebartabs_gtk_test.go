// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// probeTab is a SidebarTab recording its calls.
type probeTab struct {
	root    *gtk.Label
	events  []string
	filters []string
}

func (p *probeTab) Root() gtk.Widgetter { return p.root }
func (p *probeTab) Shown()              { p.events = append(p.events, "shown") }
func (p *probeTab) Hidden()             { p.events = append(p.events, "hidden") }
func (p *probeTab) Filter(term string)  { p.filters = append(p.filters, term) }

func TestSidebarTabsStrip(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	// One tab (the built-in chats): no strip, the M2 tree.
	s, _ := newTestSidebar(t, newSidebarBackend())
	if got := s.title.Text(); got != "Whats4Linux" {
		t.Fatalf("initial chat list title = %q", got)
	}
	if s.tabStrip != nil || s.TabStripVisible() || s.tabStack != nil {
		t.Fatal("strip with a single tab")
	}
	s.ShowTab("status") // ignored

	isolateExtensions(t)
	tabs := map[string]*probeTab{}
	for i, id := range []string{"status", "communities", "channels"} {
		id, order := id, []int{30, 10, 20}[i]
		ph := map[string]string{"communities": "Search communities", "channels": "Search channels"}[id]
		registerSidebarTab(SidebarTabSpec{ID: id, Label: id, Order: order, SearchPlaceholder: ph, New: func(h *Host) SidebarTab {
			p := &probeTab{root: gtk.NewLabel(id)}
			tabs[id] = p
			return p
		}})
	}
	s, _ = newTestSidebar(t, newSidebarBackend())
	if !s.TabStripVisible() || s.CurrentTab() != tabChats {
		t.Fatal("strip hidden with 4 tabs")
	}
	if s.tabStack.TransitionType() != gtk.StackTransitionTypeNone {
		t.Fatal("tab switches should be immediate")
	}
	var labels []string
	for c := s.tabStrip.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		labels = append(labels, c.(*gtk.Button).TooltipText())
	}
	if !slices.Equal(labels, []string{"Chats", "communities", "channels", "status"}) {
		t.Fatalf("pills %v", labels)
	}
	if !s.tabs[0].button.HasCSSClass("active") || s.tabs[1].button.HasCSSClass("active") {
		t.Fatal("active pill")
	}
	s.SetChats([]model.Chat{{ID: "a@s.whatsapp.net", Name: "Alice"}, {ID: "b@s.whatsapp.net", Name: "Bob"}})

	// Switch to communities: placeholder, Shown, Filter with the term.
	s.search.SetText("al")
	if s.list.query != "al" {
		t.Fatal("chats tab not filtered")
	}
	s.tabs[1].button.Emit("clicked")
	if s.CurrentTab() != "communities" || s.tabStack.VisibleChildName() != "communities" {
		t.Fatal("tab not shown")
	}
	if s.search.PlaceholderText() != "Search communities" || !s.searchBar.Visible() {
		t.Fatalf("placeholder %q", s.search.PlaceholderText())
	}
	if p := tabs["communities"]; !slices.Equal(p.events, []string{"shown"}) || !slices.Equal(p.filters, []string{"al"}) {
		t.Fatalf("communities %v %v", p.events, p.filters)
	}
	s.search.SetText("fam")
	if p := tabs["communities"]; p.filters[len(p.filters)-1] != "fam" || s.list.query != "al" {
		t.Fatal("search not routed to the tab")
	}
	// Status has no search bar.
	s.ShowTab("status")
	if s.searchBar.Visible() {
		t.Fatal("search bar on a tab without a placeholder")
	}
	if p := tabs["communities"]; p.events[len(p.events)-1] != "hidden" {
		t.Fatal("previous tab not hidden")
	}
	s.ShowTab("status") // already shown: no events
	if len(tabs["status"].events) != 1 {
		t.Fatal("re-show")
	}
	// Back to chats: the list follows the current search text.
	s.ShowTab(tabChats)
	if got := s.title.Text(); got != "Whats4Linux" {
		t.Fatalf("chat list title after switching tabs = %q", got)
	}
	if s.search.PlaceholderText() != searchPlaceholder || !s.searchBar.Visible() || s.list.query != "fam" {
		t.Fatalf("chats tab: %q %q", s.search.PlaceholderText(), s.list.query)
	}
	// Reset (logout) returns to the chats tab.
	s.ShowTab("channels")
	s.Reset()
	if s.CurrentTab() != tabChats {
		t.Fatal("reset kept the tab")
	}
}

func TestSidebarFooterAndMenu(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerSidebarFooter(SidebarFooterSpec{ID: "call", New: func(*Host) gtk.Widgetter { return gtk.NewLabel("call bar") }})
	s, _ := newTestSidebar(t, newSidebarBackend())
	// The New chat drawer covers the whole home column, including footers.
	column := s.composeStack.VisibleChild()
	for c := gtk.BaseWidget(column).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l, ok := gtk.BaseWidget(c).Cast().(*gtk.Label); ok && l.Text() == "call bar" {
			return
		}
	}
	t.Fatal("footer missing")
}

func TestSidebarRailAndDirectory(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerCallExtensions()
	s, _ := newTestSidebar(t, newSidebarBackend())
	s.SetChats([]model.Chat{{ID: "1@s.whatsapp.net", Unread: 3}, {ID: "2@s.whatsapp.net", MarkedUnread: true, Muted: true}, {ID: "3@s.whatsapp.net", Unread: 1, Archived: true}})
	if s.unreadBadge.Text() != "1" || !s.unreadBadge.Visible() {
		t.Fatal("badge should count unmuted, unread inbox chats")
	}
	s.ShowTab(callsTabID)
	if s.newChat.Visible() || s.title.Text() != "Calls" {
		t.Fatal("calls header")
	}
	s.ShowTab(tabChats)
	if !s.newChat.Visible() {
		t.Fatal("new chat missing")
	}
	d := newDirectory(s.c.host(), false)
	d.all = []model.Contact{{FullName: "Alex", JID: "4@s.whatsapp.net"}, {FullName: "Bob", JID: "5@s.whatsapp.net"}}
	d.Filter("bo")
	if d.ids.NItems() != 1 {
		t.Fatal("directory filter")
	}
	var opened model.Chat
	s.OnSelect = func(c model.Chat) { opened = c }
	d.activate(0)
	if opened.ID != "5@s.whatsapp.net" || opened.Name != "Bob" {
		t.Fatalf("new chat: %+v", opened)
	}
	d.Hidden()
	if d.ids.NItems() != 0 || d.all != nil {
		t.Fatal("retained address book")
	}
}

type folderBackend struct {
	*sidebarBackend
	lists model.ChatFolders
}

func (b *folderBackend) ChatFolders() model.ChatFolders { return b.lists }

func TestSidebarFilters(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	b := &folderBackend{newSidebarBackend(), model.ChatFolders{
		Favorites: map[string]bool{"alice": true},
		Custom:    []model.ChatFolder{{ID: "4", Name: "Family", Chats: map[string]bool{"group": true}}},
	}}
	s, _ := newTestSidebar(t, b)
	chats := []model.Chat{{ID: "alice", Name: "Alice"}, {ID: "group", Name: "Book group", Kind: model.ChatGroup, Unread: 3}, {ID: "archive", Name: "Archive", Archived: true}}
	s.SetChats(chats)
	items := s.filters.chips
	if len(items) != 5 || items[1].label.Text() != "Unread 1" || items[4].label.Text() != "Groups 1" {
		t.Fatal("missing folders or incorrect counts")
	}
	check := func(want ...string) {
		t.Helper()
		if !slices.Equal(s.list.shown, want) {
			t.Fatalf("%s: got %v want %v", s.list.filter, s.list.shown, want)
		}
	}
	items[1].button.Emit("clicked")
	check("group")
	s.Select("group")
	check()
	items[2].button.Emit("clicked")
	check("alice")
	items[3].option.Emit("clicked")
	check("group")
	s.search.SetText("alice")
	pumpUntil(t, "search filters out non-matching folder chat", func() bool {
		return len(s.list.shown) == 0
	})
	s.search.SetText("")
	pumpUntil(t, "search cleared restores folder chat", func() bool {
		return slices.Equal(s.list.shown, []string{"group"})
	})
	s.ShowArchived(true)
	check("archive")
	// The chips stay in the inbox page, which the archive drawer covers.
	if !s.filters.root.IsAncestor(s.inbox.root) || s.drawer.VisibleChildName() != sidebarArchive {
		t.Fatal("filters shown in archive")
	}
	s.ShowArchived(false)
	check("group")
	b.lists = model.ChatFolders{}
	s.SetChats(chats)
	if s.list.filter != "" || len(s.list.shown) != 2 {
		t.Fatal("removed list stayed selected")
	}
	s.Reset()
	if len(s.filters.chips) != 4 || len(s.list.folders.Favorites) != 0 {
		t.Fatal("account state retained")
	}
}
