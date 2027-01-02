package gtkui

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Header geometry copied from ChatScreen.tsx Header.
const (
	headerAvatarSize = 28
	headerIconSize   = 24
	searchIconSize   = 20
	archiveIconSize  = 24 // ChatScreen.tsx archived entry svg
	backIconSize     = 24 // header_icons.tsx GoBackIcon
)

// Icons of the archived entry and header (copied from the React frontend).
var (
	// ChatScreen.tsx archived entry button.
	iconArchive = iconDef{24, "M20.54 5.23 19.15 3.55A1.5 1.5 0 0 0 18 3H6a1.5 1.5 0 0 0-1.16.55L3.46 5.23A2 2 0 0 0 3 6.5V19a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6.5a2 2 0 0 0-.46-1.27ZM6.24 5h11.52l.81.97H5.44ZM5 19V8h14v11Zm8-5.5V11h-2v2.5H8.5L12 17l3.5-3.5Z"}
	// header_icons.tsx GoBackIcon.
	iconGoBack = iconDef{24, "M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20v-2z"}
)

// Placeholder copy for the search field and empty states.
const (
	searchPlaceholder = "Search or start a new chat" // ChatScreen.tsx SearchBar
	emptyNoChats      = "No chats available. Start a conversation!"
	emptyUnreadable   = "Couldn’t load chats"
	emptyNoMatches    = "No chats match your search."
	archivedTitle     = "Archived"
	archivedBack      = "Back to chats"
	menuLogout        = "Log out"
	actionLogout      = "app.logout" // installed by the shell (ui.installActions)
)

// Sidebar is the chat list (ChatScreen.tsx: Header, SearchBar, ChatListItem).
// Rows live in a gtk.ListView over a gtk.StringList of chat IDs; the chat
// data stays in Go (chatList) and rows rebind when it changes. Main-thread only.
type Sidebar struct {
	Root            gtk.Widgetter
	OnSelect        func(chat model.Chat)
	communityPhotos *avatarPool

	c              *Context
	*sidebarPage   // active page, also used for keyboard navigation and menus
	inbox, archive *sidebarPage
	drawer         *gtk.Stack // the inbox and, slid over it, the archive
	beside         bool       // a call card shares the sidebar's height (makeRoom)
	tabsArea       *gtk.Box   // the tab shown, between the header and the footers
	search         *gtk.Text
	self           *Avatar
	menu           *chatMenu

	header             *gtk.Box
	headerMenu         *gtk.MenuButton
	newChat            *gtk.Button
	composeStack       *gtk.Stack
	compose            *composeDrawer
	numberAction       *gtk.Button
	title, unreadBadge *gtk.Label
	statusDot          *gtk.Box
	filters            *folderStrip
	profile            *gtk.Button

	selfJID, selfLID, selfName string
	selfGen                    int // bumps on Reset: a profile of the previous account is dropped

	typing      map[string]*view.TypingState
	typingTimer coreglib.SourceHandle

	muteTimer coreglib.SourceHandle // fires when the soonest timed mute ends
	muteAt    time.Time             // what muteTimer is armed for

	arrivalTimer coreglib.SourceHandle // redraws for the events held back (refreshSoon)
	arrivalAt    time.Time             // when an event last redrew the list
	drawnOn      string                // the day the rows' times were written for

	archivedEntry  *gtk.Button // main list: opens the archived list
	archivedCount  *gtk.Label
	archivedHeader *gtk.Button // archived list: the whole row returns to chats

	selectedUnread int           // unread count of the last selected chat before it was cleared (chat view receipts)
	unread         *unreadMemory // what each chat's badge last showed, in either page (chatrow_unread.go)

	// Extensions (sidebartabs.go): the tab strip exists only with ≥ 2 tabs.
	searchBar *gtk.Box
	tabs      []*sidebarTab
	curTab    string
	tabStack  *gtk.Stack
	tabStrip  *gtk.Box
	// focusFix is queued after a tab switch (keepFocusShown); focusPill
	// is the pill that made the last switch (nil: ShowTab).
	focusFix   bool
	focusPill  *gtk.Button
	focusMoved uintptr // where the last switch moved the focus (stackMovedFocus)
	// OnRename receives a newer value of a transient chat or a channel
	// (its name arrived after it was opened).
	OnRename func(chat model.Chat)
}

// Each page owns its scroller and row factory. GTK can bind or tear down
// items on a hidden page, so those callbacks must use the owning page.
type sidebarPage struct {
	owner      *Sidebar
	name       string
	list       *chatList
	ids        *gtk.StringList
	sel        *gtk.SingleSelection // over ids: the open chat (a11y_nav.go)
	view       *gtk.ListView
	rows       map[uintptr]*chatRow // keyed by GtkListItem pointer
	syncingSel bool
	opening    string // the chat being scrolled to, until GTK has done it (scrollToChat)
	// root is the page's drawer page: its header rows and body, which
	// shows the list (named name) or empty.
	root  *gtk.Box
	body  *gtk.Stack
	empty *gtk.Label
}

// Drawer pages (the inbox and the archive) and the empty page of a body.
const (
	sidebarList    = "list"
	sidebarArchive = "archive"
	sidebarEmpty   = "empty"
)

// NewSidebar creates the chat list.
func NewSidebar(c *Context) *Sidebar {
	s := &Sidebar{c: c, curTab: tabChats, unread: newUnreadMemory()}
	if h := c.host(); h != nil && h.sidebar == nil {
		h.sidebar = s
	}

	// Archived opens as a drawer over the inbox (sidebar_drawer.go). The
	// folder chips and the archived entry belong to the inbox page, so
	// they stay put under the sliding archive instead of popping.
	s.drawer = gtk.NewStack()
	s.drawer.SetVExpand(true)
	s.inbox = s.newPage(sidebarList, newChatList())
	s.sidebarPage = s.inbox

	root := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.SetHExpand(true)
	box.AddCSSClass("sidebar")
	box.Append(s.newHeader())
	box.Append(s.newSearchBar())
	if _, ok := c.Backend.(model.PhoneLookup); ok {
		s.numberAction = communityShortcut(i18n.T("Chat with this number"), iconCallPad, false, func() { s.openCompose(); s.compose.phone(s.search.Text()) })
		s.numberAction.SetVisible(false)
		box.Append(s.numberAction)
	}
	chats := gtk.NewBox(gtk.OrientationVertical, 0)
	chats.AddCSSClass("sidebar-chats")
	s.filters = newFolderStrip(s)
	s.inbox.root.Prepend(s.newArchivedEntry())
	s.inbox.root.Prepend(s.filters.root)
	s.newArchivedHeader() // the archive page takes it when first shown
	chats.Append(s.drawer)
	if specs := tabSpecs(extensions.tabs); len(specs) >= 2 {
		strip, stack := s.newTabStrip(specs, chats)
		s.tabStrip = strip
		root.Append(s.newRail(strip))
		s.tabsArea = newGiveWay(stack)
		box.Append(s.tabsArea)
	} else {
		root.Append(s.newRail(nil))
		s.tabsArea = newGiveWay(chats)
		box.Append(s.tabsArea)
	}
	s.composeStack = gtk.NewStack()
	s.composeStack.SetHhomogeneous(false)
	s.composeStack.SetVhomogeneous(false)
	s.composeStack.AddNamed(box, "home")
	root.Append(s.composeStack)
	for _, f := range extensions.footers {
		box.Append(f.New(c.host()))
	}
	s.installMenuItems(root, extensions.menuItems)
	// Escape leaves the archived list (React ChatScreen.tsx); it only
	// reaches the sidebar while focus is inside it.
	root.AddController(newShortcuts("Escape", s.escape))
	s.Root = root
	s.menu = newChatMenu(s, root)
	s.updateArchived()
	s.updateFilters()
	return s
}

// makeRoom lets the chat list get lower than the hidden note about an
// empty one while a call card shares the sidebar's height: 35 px for the
// video in a low window. What the card cannot do without comes first.
func (s *Sidebar) makeRoom(on bool) {
	s.beside = on
	setGivesWay(s.tabsArea, on)
	for _, p := range []*sidebarPage{s.inbox, s.archive} {
		if p != nil {
			p.body.SetVhomogeneous(!on)
		}
	}
}

func (s *Sidebar) newPage(name string, list *chatList) *sidebarPage {
	p := &sidebarPage{owner: s, name: name, list: list, rows: make(map[uintptr]*chatRow)}
	p.ids = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(p.setupRow)
	factory.ConnectBind(p.bindRow)
	factory.ConnectTeardown(p.teardownRow)

	// The selection is the open chat, for assistive technologies: its
	// items are not selectable (the keyboard and pointer activate), an
	// AT-SPI selection opens the chat (a11y_nav.go).
	p.sel = gtk.NewSingleSelection(p.ids)
	p.sel.SetAutoselect(false)
	p.sel.SetCanUnselect(true)
	p.sel.ConnectSelectionChanged(func(uint, uint) { p.selectionChanged() })
	p.view = gtk.NewListView(p.sel, &factory.ListItemFactory)
	p.view.AddCSSClass("chat-list")
	p.view.SetSingleClickActivate(true)
	// Tab leaves the list, the arrows move between chats (GTK's list
	// convention; ListTabAll took 50+ Tabs to get past the chats).
	p.view.SetTabBehavior(gtk.ListTabItem)
	p.view.ConnectActivate(func(pos uint) {
		if id := p.ids.String(pos); s.sidebarPage == p && id != "" {
			s.Select(id)
		}
	})
	p.view.AddController(newShortcuts("<Shift>F10|Menu", s.openMenuForFocused))
	p.view.ConnectMap(p.awaitScroll)
	p.revealFocusOnEntry() // Tab into the list never rests on a row out of view

	scroll := gtk.NewScrolledWindow()
	scroll.AddCSSClass("chat-list-scroll")
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(p.view)

	p.empty = gtk.NewLabel("") // refresh says what is missing
	p.empty.AddCSSClass("chat-list-empty")
	p.empty.SetWrap(true)
	p.empty.SetJustify(gtk.JustifyCenter)
	p.empty.SetVAlign(gtk.AlignCenter)

	p.body = gtk.NewStack()
	p.body.SetVExpand(true)
	p.body.SetVhomogeneous(!s.beside)
	p.body.AddNamed(scroll, name)
	p.body.AddNamed(p.empty, sidebarEmpty)
	p.body.SetVisibleChildName(sidebarEmpty)
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.Append(p.body)
	s.drawer.AddNamed(p.root, name)
	return p
}

// newArchivePage builds the archived list, with its back row on top. The
// page is opaque (drawerPageClass): it slides over the inbox.
func (s *Sidebar) newArchivePage() *sidebarPage {
	p := s.newPage(sidebarArchive, &chatList{chatListData: s.list.chatListData, archived: true})
	p.root.AddCSSClass(drawerPageClass)
	p.root.Prepend(s.archivedHeader)
	return p
}

// newShortcuts is a bubble-phase shortcut controller running f for trigger
// (gtk_shortcut_trigger_parse_string syntax); f reports whether it handled
// the key.
func newShortcuts(trigger string, f func() bool) *gtk.ShortcutController {
	ctrl := gtk.NewShortcutController()
	ctrl.AddShortcut(gtk.NewShortcut(
		gtk.NewShortcutTriggerParseString(trigger),
		gtk.NewCallbackAction(func(gtk.Widgetter, *glib.Variant) bool { return f() }),
	))
	return ctrl
}

// newArchivedEntry copies the ChatScreen.tsx "Archived" button shown above
// the main list while archived chats exist.
func (s *Sidebar) newArchivedEntry() gtk.Widgetter {
	icon := newIcon(iconArchive, archiveIconSize, "archived-icon")
	// As wide as a chat row's avatar at every UI scale: the title lines up
	// with the chat names below.
	followUIScale(icon, func(percent int) { icon.SetSizeRequest(scaleSize(rowAvatarSize, percent), -1) })

	title := gtk.NewLabel(i18n.T(archivedTitle))
	title.AddCSSClass("archived-title")
	title.SetXAlign(0)
	title.SetHExpand(true)

	s.archivedCount = gtk.NewLabel("")
	s.archivedCount.AddCSSClass("archived-count")

	row := gtk.NewBox(gtk.OrientationHorizontal, 16)
	row.Append(icon)
	row.Append(title)
	row.Append(s.archivedCount)

	s.archivedEntry = gtk.NewButton()
	s.archivedEntry.AddCSSClass("archived-entry")
	s.archivedEntry.SetChild(row)
	s.archivedEntry.ConnectClicked(func() { s.ShowArchived(true) })
	return s.archivedEntry
}

// newArchivedHeader keeps the arrow, title and trailing space in one button.
func (s *Sidebar) newArchivedHeader() gtk.Widgetter {
	title := gtk.NewLabel(i18n.T(archivedTitle))
	title.AddCSSClass("archived-title")
	title.SetXAlign(0)
	title.SetHExpand(true)

	row := gtk.NewBox(gtk.OrientationHorizontal, 16)
	row.Append(newIcon(iconGoBack, backIconSize, ""))
	row.Append(title)

	s.archivedHeader = gtk.NewButton()
	s.archivedHeader.AddCSSClass("archived-header")
	s.archivedHeader.SetChild(row)
	s.archivedHeader.SetTooltipText(i18n.T(archivedBack))
	setAccessibleLabel(s.archivedHeader, i18n.T(archivedBack))
	s.archivedHeader.ConnectClicked(func() { s.ShowArchived(false) })
	return s.archivedHeader
}

// escape leaves the archived list; it reports whether it did.
func (s *Sidebar) escape() bool {
	if s.curTab == channelsTabID {
		if t := channelTabs[s.c.host()]; t != nil && t.browse.finding {
			t.browse.goBack()
			return true
		}
	}
	if s.compose != nil {
		s.compose.back()
		return true
	}
	if !s.list.archived {
		return false
	}
	s.ShowArchived(false)
	return true
}

// ShowArchived switches between the main and the archived chat list.
// Opening an empty archive is ignored.
func (s *Sidebar) ShowArchived(on bool) {
	if on && s.list.archivedCount() == 0 {
		return
	}
	if s.list.archived == on {
		return
	}
	s.menu.popover.Popdown()
	if on {
		if s.archive == nil {
			s.archive = s.newArchivePage()
		}
		s.sidebarPage = s.archive
	} else {
		s.sidebarPage = s.inbox
	}
	s.refresh()
}

// Archived reports whether the archived list is shown.
func (s *Sidebar) Archived() bool { return s.list.archived }

// updateArchived syncs the archived entry/header with the list state. The
// archived list closes itself once its last chat is unarchived (React).
func (s *Sidebar) updateArchived() {
	n := s.list.archivedCount()
	if n == 0 && s.archive != nil {
		s.sidebarPage = s.inbox
		// Drop the archived IDs and rows after logout or the last unarchive.
		if len(s.archive.list.shown) > 0 {
			s.archive.syncRows()
		}
	}
	unread := s.list.archivedUnreadChatCount()
	s.archivedCount.SetText(strconv.Itoa(unread))
	s.archivedCount.SetVisible(unread > 0)
	// The entry stays in the inbox under the archive drawer (hiding it
	// would shift the covered rows up while the drawer slides).
	s.archivedEntry.SetVisible(n > 0)
}

func (s *Sidebar) newHeader() gtk.Widgetter {
	s.title = gtk.NewLabel(appName)
	s.title.AddCSSClass("sidebar-title")
	s.title.SetXAlign(0)
	s.title.SetHExpand(true)
	s.title.SetEllipsize(pango.EllipsizeEnd)
	header := gtk.NewBox(gtk.OrientationHorizontal, 8)
	s.header = header
	header.AddCSSClass("sidebar-header")
	header.Append(s.title)
	header.Append(s.newHeaderMenu())
	s.newChat = s.newChatButton()
	header.Append(s.newChat)
	return header
}

// headerMenuModel is the ⋮ menu: the registered items and Log out. Log
// out is an application action, so it greys out while disabled (a logout
// in progress).
func headerMenuModel() *gio.Menu {
	return headerMenuModelFor(headerMenuItems(extensions.menuItems))
}

// newHeaderMenu is the header's ⋮ button with its menu, styled like the
// other header buttons and the chat context menu.
func (s *Sidebar) newHeaderMenu() gtk.Widgetter {
	mb := gtk.NewMenuButton()
	mb.AddCSSClass("header-button")
	mb.SetTooltipText(i18n.T("Menu"))
	mb.SetVAlign(gtk.AlignCenter)
	mb.SetAlwaysShowArrow(false)
	mb.SetChild(newIcon(iconMenu, headerIconSize, ""))
	menu := headerMenuModel()
	if _, ok := s.c.Backend.(model.GroupManager); ok {
		menu.Prepend(i18n.T("New group"), "groups.create")
		group := gio.NewSimpleActionGroup()
		create := gio.NewSimpleAction("create", nil)
		create.ConnectActivate(func(*glib.Variant) { s.ShowTab(tabChats); s.openCompose(); s.compose.newGroup() })
		group.AddAction(create)
		mb.InsertActionGroup("groups", group)
	}
	mb.SetMenuModel(menu)
	if pop := mb.Popover(); pop != nil {
		pop.AddCSSClass("chat-menu")
		pop.SetHasArrow(false)
	}
	guardMenuButton(mb)
	s.headerMenu = mb
	return mb
}

// newSearchBar copies ChatScreen.tsx SearchBar: a rounded pill with an icon
// and a borderless text field that filters the list live.
func (s *Sidebar) newSearchBar() gtk.Widgetter {
	s.search = newSearchText()
	s.search.AddCSSClass("search-text")
	setSearchHint(s.search, i18n.T(searchPlaceholder))
	s.search.SetHExpand(true)
	s.search.SetVAlign(gtk.AlignCenter)
	s.search.SetMaxLength(256)
	s.search.ConnectChanged(s.searchChanged)

	pill := gtk.NewBox(gtk.OrientationHorizontal, 12)
	pill.AddCSSClass("search-pill")
	pill.Append(newIcon(iconSearch, searchIconSize, "search-icon"))
	pill.Append(s.search)
	// Clicking anywhere on the pill focuses the field.
	click := gtk.NewGestureClick()
	click.ConnectPressed(func(int, float64, float64) { s.search.GrabFocus() })
	pill.AddController(click)

	bar := gtk.NewBox(gtk.OrientationVertical, 0)
	bar.AddCSSClass("search-bar")
	bar.Append(pill)
	s.searchBar = bar
	return bar
}

// loadSelf fetches the account profile for the header avatar. The shell
// calls it once logged in (before pairing there is no profile).
func (s *Sidebar) loadSelf() {
	c := s.c
	if c == nil || c.Backend == nil || c.Post == nil {
		return
	}
	gen := s.selfGen
	go func() {
		ctx := ctxOf(c)
		p, err := c.Backend.Self(ctx)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("self profile: %v", err)
			}
			return
		}
		c.Post(func() {
			if gen != s.selfGen {
				return // logged out meanwhile
			}
			same := p.JID == s.selfJID && s.selfJID != ""
			changed := !same || p.LID != s.selfLID || p.Name != s.selfName
			s.selfJID, s.selfLID, s.selfName = p.JID, p.LID, p.Name
			if changed {
				s.redrawNames()
			}
			if same {
				// Same account (the push name or picture arrived): keep
				// the shown picture while the new one loads.
				s.self.UpdateName(p.Name)
				s.self.Reload()
			} else {
				s.self.Update(p.JID, p.Name)
			}
			w := gtk.BaseWidget(s.self.Root)
			w.SetTooltipText(p.Name)
			w.SetVisible(true)
			s.profile.SetVisible(true)
		})
	}()
}

// listItem and stringObject wrap factory/model objects after a GType check.
// gotk4's Object.Cast goes through generated marshalers whose pointer
// conversion trips the checkptr instrumentation of `go test -race`.
// ctxOf is c.Ctx, or context.Background() when unset.
func ctxOf(c *Context) context.Context {
	if c == nil || c.Ctx == nil {
		return context.Background()
	}
	return c.Ctx
}

func listItem(obj *coreglib.Object) *gtk.ListItem {
	if obj == nil || !obj.Type().IsA(gtk.GTypeListItem) {
		return nil
	}
	return &gtk.ListItem{Object: obj}
}

func stringObject(obj *coreglib.Object) *gtk.StringObject {
	if obj == nil || !obj.Type().IsA(gtk.GTypeStringObject) {
		return nil
	}
	return &gtk.StringObject{Object: obj}
}

func (s *sidebarPage) setupRow(obj *coreglib.Object) {
	item := listItem(obj)
	if item == nil {
		return
	}
	r := newChatRow(s.owner.c)
	r.names = s.owner.mentionName
	r.seen = s.owner.unread
	r.item = item
	item.SetSelectable(false) // arrows move the focus only; see s.sel
	item.SetChild(r.root)
	s.rows[obj.Native()] = r
	click := gtk.NewGestureClick()
	click.SetButton(3) // right click opens the chat menu
	click.ConnectPressed(func(_ int, x, y float64) {
		if s.owner.openMenuAt(r, x, y) {
			click.SetState(gtk.EventSequenceClaimed)
		}
	})
	r.root.AddController(click)
}

func (s *sidebarPage) bindRow(obj *coreglib.Object) {
	item := listItem(obj)
	r := s.rows[obj.Native()]
	if item == nil || r == nil {
		return
	}
	so := stringObject(item.Item())
	if so == nil {
		return
	}
	id := so.String()
	chat, ok := s.list.chat(id)
	if !ok {
		return
	}
	s.bindChatRow(r, chat)
}

// Prefer our current WhatsApp profile over a saved self-contact or phone number.
func (s *Sidebar) ownMentionName(jid string) string {
	if s != nil && s.selfJID != "" && (sameUser(jid, s.selfJID) || sameUser(jid, s.selfLID)) {
		return strings.TrimSpace(s.selfName)
	}
	return ""
}

// groupName is the name of a group in the chat list; "" when it has none
// there, or only its ID (a group without a name).
func (s *Sidebar) groupName(jid string) string {
	if s == nil || !view.MentionGroup(jid) {
		return ""
	}
	c, ok := s.list.chat(jid)
	if name := strings.TrimSpace(c.Name); ok && name+"@g.us" != jid {
		return name
	}
	return ""
}

// mentionName resolves a mentioned JID for the chat-list previews: the
// name of its direct chat, else the open chat view's names (contacts,
// senders; an unknown JID is looked up once and namesChanged follows).
func (s *Sidebar) mentionName(jid string) (string, bool) {
	if name := s.ownMentionName(jid); name != "" {
		return name, true
	}
	if c, ok := s.list.chat(jid); ok && c.Kind != model.ChatGroup && isRealName(c.Name) {
		return c.Name, true
	}
	return s.c.host().Name(jid)
}

// Avatar, typing and contact-name changes aren't part of the chat diff.
// Keep those up to date even for rows that remain bound behind Archived.
func (s *Sidebar) eachRow(fn func(*sidebarPage, *chatRow)) {
	for _, p := range []*sidebarPage{s.inbox, s.archive} {
		if p != nil {
			for _, r := range p.rows {
				fn(p, r)
			}
		}
	}
}

// redrawNames redraws the mentions in the open chat and the list.
func (s *Sidebar) redrawNames() {
	if h := s.c.host(); h != nil && h.chat != nil {
		h.chat.ctl.queueNamesRestyle()
		return
	}
	s.namesChanged()
}

// namesChanged rebinds the visible rows whose preview mentions someone (a
// display name arrived).
func (s *Sidebar) namesChanged() {
	s.eachRow(func(p *sidebarPage, r *chatRow) {
		chat, ok := s.list.chat(r.id)
		if !ok || (s.typing[r.id] == nil && !view.HasMentionText(chat.LastMessage, chat.LastEntities)) {
			return
		}
		p.bindChatRow(r, chat)
	})
}

// teardownRow drops a row for good; its callbacks (the right-click
// gesture captures the row) would keep it alive (gobject_release.go).
func (s *sidebarPage) teardownRow(obj *coreglib.Object) {
	if r := s.rows[obj.Native()]; r != nil {
		releaseGoHandlers(r.root)
	}
	delete(s.rows, obj.Native())
}

func (s *Sidebar) now() time.Time {
	if s.c != nil && s.c.Now != nil {
		return s.c.Now()
	}
	return time.Now()
}

// Reset empties the sidebar after a logout: no chats, no search, the main
// list, no selection, no pending menu changes and no self avatar.
func (s *Sidebar) Reset() {
	s.clearTyping()
	s.menu.popover.Popdown()
	s.menu.chatID = ""
	s.headerMenu.Popdown()
	s.closeCompose()
	s.profile.SetVisible(false)
	s.selfGen++
	s.selfJID, s.selfLID, s.selfName = "", "", ""
	s.self.Update("", "")
	self := gtk.BaseWidget(s.self.Root)
	self.SetTooltipText("")
	self.SetVisible(false)
	s.selectedUnread = 0
	s.unread.reset()
	s.sidebarPage = s.inbox
	jumpDrawerPage(s.drawer, sidebarList)
	s.list.reset()
	s.filters.rebuild()
	s.ShowTab(tabChats)
	s.search.SetText("") // its changed handler refreshes when it had text
	s.refresh()
}

// refresh pushes chatList changes into the GTK model.
func (s *Sidebar) refresh() {
	if s.arrivalTimer != 0 { // this redraw covers it
		coreglib.SourceRemove(s.arrivalTimer)
		s.arrivalTimer = 0
	}
	s.list.expireMutes(s.now()) // their rows rebind below
	s.armMuteTimer()
	if t := communitiesTabOf(s.c.host()); t != nil {
		t.refreshActivity()
	}
	s.updateArchived()
	s.updateFilters()
	s.unread.sync(s.list.chats) // before any row rebinds
	// Apply arrivals to the retained inbox as they happen. An archive search
	// should not rebuild the hidden inbox on every keystroke.
	if s.Archived() && s.list.query == "" {
		s.inbox.syncRows()
	}
	s.syncRows()
	if s.list.groupNamed {
		s.list.groupNamed = false
		s.redrawNames()
	}
	// Rows that stay in place would say "22:14" for yesterday's messages.
	if day := view.Date(s.now()); day != s.drawnOn {
		s.drawnOn = day
		s.eachRow(func(p *sidebarPage, r *chatRow) {
			if chat, ok := s.list.chat(r.id); ok {
				p.bindChatRow(r, chat)
			}
		})
	}
	name := sidebarEmpty
	if len(s.list.shown) > 0 {
		name = s.name
	} else if s.list.unreadable {
		s.empty.SetText(i18n.T(emptyUnreadable))
	} else if !s.list.loaded {
		s.empty.SetText("")
	} else if s.list.filter != folderAll && !s.list.archived && s.list.query == "" {
		s.empty.SetText(i18n.T("No chats in this list"))
	} else if s.list.query != "" && (len(s.list.chats) > 0 || s.list.archived) {
		s.empty.SetText(i18n.T(emptyNoMatches))
	} else {
		s.empty.SetText(i18n.T(emptyNoChats))
	}
	s.body.SetVisibleChildName(name)
	s.showPage()
}

// showPage slides the drawer to the active page. A keyboard focus inside
// the archive it closes returns to the archived entry (or the list):
// GtkStack would restore the inbox's last focus, which stays hidden when
// that was the entry of an archive just emptied, or else pick the
// inbox's first widget, a folder chip.
func (s *Sidebar) showPage() {
	closing := s.archive != nil && s.sidebarPage == s.inbox && s.drawer.VisibleChildName() == sidebarArchive
	refocus := closing && focusWithin(s.Root, s.archive.root)
	showDrawerPage(s.drawer, s.name, sidebarList)
	if refocus {
		s.focusInbox()
	}
}

// focusInbox focuses the archived entry, else the inbox body's first
// focusable widget.
func (s *Sidebar) focusInbox() {
	if s.archivedEntry.Visible() && s.archivedEntry.GrabFocus() {
		return
	}
	gtk.BaseWidget(s.inbox.body).ChildFocus(gtk.DirTabForward)
}

// focusWithin reports whether the focus of root's window is on w or inside it.
func focusWithin(root, w gtk.Widgetter) bool {
	win := windowOf(root)
	if win == nil {
		return false
	}
	f := win.Focus()
	return f != nil && (sameObject(f, w) || gtk.BaseWidget(f).IsAncestor(w))
}

// syncRows applies only changes since this page was last displayed: rows
// that moved, came or went, then the data of those that stayed.
func (s *sidebarPage) syncRows() {
	// diff replaces the shown slices and map. Keep their old references to
	// tell which rows changed.
	before := *s.list
	sp := s.list.diff()
	if !sp.empty() {
		atTop := s.view.VAdjustment().Value() < 1
		placed := map[string]bool{} // bound with the new data already
		for _, small := range smallSplices(before.shown[sp.pos:sp.pos+sp.removed], sp.added) {
			s.ids.Splice(uint(sp.pos+small.pos), uint(small.removed), small.added)
			for _, id := range small.added {
				placed[id] = true
			}
		}
		// GTK holds the rows in view still, so at the top of the list a
		// chat placed first would hide above it.
		if atTop && len(placed) > 0 && len(s.list.shown) > 0 {
			s.view.ScrollTo(0, gtk.ListScrollNone, nil)
			if pos := s.list.position(s.opening); pos >= 0 && !s.onFirstPage(pos) {
				s.view.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
			}
		}
		for _, r := range s.rows {
			if !placed[r.id] && before.dirty(r.id) {
				if chat, ok := s.list.chat(r.id); ok {
					s.bindChatRow(r, chat)
				}
			}
		}
	}
	s.syncSelection()
}

// maxMuteWait caps one wait of the mute-expiry timer (a far-future end
// re-arms instead of overflowing the GLib timeout).
const maxMuteWait = 24 * time.Hour

// armMuteTimer keeps one timer for the soonest timed-mute end among the
// chats: when it fires, refresh clears ended mutes and their rows lose the
// bell (nothing else would redraw them). A refresh that runs first, after
// the end, does the same and moves the timer to the next end.
func (s *Sidebar) armMuteTimer() {
	at, ok := s.list.nextMuteExpiry(s.now())
	if s.muteTimer != 0 && ok && at.Equal(s.muteAt) {
		return
	}
	if s.muteTimer != 0 {
		coreglib.SourceRemove(s.muteTimer)
		s.muteTimer, s.muteAt = 0, time.Time{}
	}
	if !ok {
		return
	}
	s.muteAt = at
	s.muteTimer = coreglib.TimeoutAdd(muteWaitMillis(at.Sub(s.now())), func() bool {
		s.muteTimer, s.muteAt = 0, time.Time{}
		s.refresh()
		return false
	})
}

// muteWaitMillis is the timer delay for d: rounded up to whole
// milliseconds (firing early would find nothing expired), at least 1 ms
// and at most maxMuteWait.
func muteWaitMillis(d time.Duration) uint {
	d = min(max(d, time.Millisecond), maxMuteWait)
	return uint((d + time.Millisecond - 1) / time.Millisecond)
}

// SetChats replaces the chat list.
func (s *Sidebar) SetChats(chats []model.Chat) {
	s.list.set(chats)
	s.loadFolders()
	s.refresh()
}

// ChatsUnreadable reports that the chat list could not be loaded. Chats that
// are shown already stay.
func (s *Sidebar) ChatsUnreadable() {
	s.list.unreadable = !s.list.loaded
	s.refresh()
}

// Apply updates the list for NewMessage, MessageStatus, ChatMuted and
// ChatUpdate events. ChatListRefresh needs no work here: the shell reloads
// and calls SetChats.
func (s *Sidebar) Apply(ev model.Event) {
	if ev.Type == model.EventTyping {
		s.applyTyping(ev)
		return
	}
	if ev.Type == model.EventNewMessage && len(s.typing) > 0 {
		s.applyTyping(ev)
	}
	if s.list.apply(ev) {
		s.refreshSoon()
	}
}

// arrivalGap is the least time between two redraws of the list for
// events: too short to notice, and the thousands of messages missed while
// offline cost a few redraws a second instead of one each.
const arrivalGap = 200 * time.Millisecond

// refreshSoon is refresh for events: at once when the list was quiet, else
// arrivalGap after the last such redraw, together with whatever else arrives
// until then. The chats themselves are up to date already.
func (s *Sidebar) refreshSoon() {
	if s.arrivalTimer != 0 {
		return
	}
	redraw := func() {
		s.refresh()
		s.arrivalAt = time.Now() // after the work: a slow redraw is followed by a pause too
	}
	wait := arrivalGap - time.Since(s.arrivalAt)
	if wait <= 0 {
		redraw()
		return
	}
	s.arrivalTimer = coreglib.TimeoutAdd(uint(wait/time.Millisecond)+1, func() bool {
		s.arrivalTimer = 0
		redraw()
		return false
	})
}

// RefreshAvatar reloads every avatar showing jid (EventPictureUpdate): the
// bound rows and the header's self avatar.
func (s *Sidebar) RefreshAvatar(jid string) {
	if jid == "" {
		return
	}
	s.eachRow(func(_ *sidebarPage, r *chatRow) {
		if r.pair != nil && r.pair.root.Visible() {
			r.pair.reload(jid)
		}
		if r.avatarID == jid {
			r.avatar.Reload()
		}
	})
	if jid == s.selfJID {
		// Our own picture event also marks the push name arriving, so
		// refetch the profile (name + picture), not just the picture.
		s.loadSelf()
	}
}

// Select opens chatID as if the user clicked it: highlights the row, clears
// its unread counter and marked-unread dot (locally and via
// Backend.MarkRead) and calls OnSelect.
// Unknown IDs are ignored.
func (s *Sidebar) Select(chatID string) {
	prev, _ := s.list.chat(chatID)
	chat, ok := s.list.selectChat(chatID)
	if !ok {
		return
	}
	s.refresh()
	s.scrollToChat(chatID)
	if view.ShowsUnread(prev) { // a count or the marked-unread dot
		s.markRead(chatID)
	}
	s.selectedUnread = prev.Unread
	if s.OnSelect != nil {
		s.OnSelect(chat)
	}
}

// scrollToChat brings the row of id into view. GTK scrolls when it next lays
// the list out: in the next frame, or once the page is shown. Until then
// the list still claims to be where it was, so opening tells syncRows.
func (s *sidebarPage) scrollToChat(id string) {
	pos := s.list.position(id)
	if pos < 0 {
		return
	}
	s.view.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
	s.opening = id
	s.awaitScroll()
}

// onFirstPage reports whether row pos is in view with the list at its top,
// going by the last layout (rows are about equally high).
func (s *sidebarPage) onFirstPage(pos int) bool {
	adj, n := s.view.VAdjustment(), s.ids.NItems()
	return adj.PageSize() > 0 && float64(pos+1)*adj.Upper()/float64(max(n, 1)) <= adj.PageSize()
}

// awaitScroll forgets opening once the list was laid out: at the second
// frame from now. A list out of view waits until it is mapped (newPage).
func (s *sidebarPage) awaitScroll() {
	id, frames := s.opening, 0
	if id == "" || !s.view.Mapped() {
		return
	}
	s.view.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if s.opening != id || !s.view.Mapped() {
			return false
		}
		if frames++; frames < 2 {
			return true
		}
		s.opening = ""
		return false
	})
}

// syncSelection makes the list's selection the open chat's row (none
// when it is not listed).
func (s *sidebarPage) syncSelection() {
	want := uint(gtk.INVALID_LIST_POSITION)
	if s.list.selected != "" {
		if pos := s.list.position(s.list.selected); pos >= 0 {
			want = uint(pos)
		}
	}
	if s.sel.Selected() == want {
		return
	}
	s.syncingSel = true
	s.sel.SetSelected(want)
	s.syncingSel = false
}

// selectionChanged opens the chat selected from outside (AT-SPI
// Selection.SelectChild), on the next idle: the request is still running
// and opening refreshes the model it reads. An unselection closes
// nothing; the selection is put back.
func (s *sidebarPage) selectionChanged() {
	if s.syncingSel || s != s.owner.sidebarPage {
		return
	}
	id := ""
	if pos := s.sel.Selected(); pos != gtk.INVALID_LIST_POSITION {
		id = s.ids.String(pos)
	}
	glib.IdleAdd(func() {
		if s != s.owner.sidebarPage {
			return
		}
		if id != "" && id != s.list.selected {
			s.owner.Select(id)
			return
		}
		s.syncSelection()
	})
}

// markRead tells the backend the chat was read (off the main thread).
func (s *Sidebar) markRead(chatID string) {
	c := s.c
	if c == nil || c.Backend == nil {
		return
	}
	go func() {
		ctx := ctxOf(c)
		if err := c.Backend.MarkRead(ctx, chatID, nil); err != nil && ctx.Err() == nil {
			log.Printf("mark read %s: %v", chatID, err)
		}
	}()
}
