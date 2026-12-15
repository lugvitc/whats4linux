package gtkui

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Header geometry copied from ChatScreen.tsx Header.
const (
	headerAvatarSize = 32
	headerIconSize   = 24
	searchIconSize   = 20
	archiveIconSize  = 20 // ChatScreen.tsx archived entry svg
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
	searchPlaceholder = "Search or start new chat" // ChatScreen.tsx SearchBar
	emptyNoChats      = "No chats available. Start a conversation!"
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
	Root     gtk.Widgetter
	OnSelect func(chat model.Chat)

	c      *Context
	list   *chatList
	ids    *gtk.StringList
	sel    *gtk.SingleSelection // over ids: the open chat (a11y_nav.go)
	view   *gtk.ListView
	rows   map[uintptr]*chatRow // keyed by GtkListItem pointer
	body   *gtk.Stack
	empty  *gtk.Label
	search *gtk.Text
	self   *Avatar
	menu   *chatMenu

	headerMenu *gtk.MenuButton // the ⋮ button: Log out

	selfJID, selfLID, selfName string
	selfGen                    int // bumps on Reset: a profile of the previous account is dropped

	typing      map[string]*view.TypingState
	typingTimer coreglib.SourceHandle

	muteTimer coreglib.SourceHandle // fires when the soonest timed mute ends
	muteAt    time.Time             // what muteTimer is armed for

	archivedEntry  *gtk.Button // main list: opens the archived list
	archivedCount  *gtk.Label
	archivedHeader *gtk.Button // archived list: the whole row returns to chats

	syncingSel     bool // syncSelection is moving the selection
	selectedUnread int  // unread count of the last selected chat before it was cleared (chat view receipts)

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
	// OnRename receives a newer value of a transient chat (its name
	// arrived after it was opened).
	OnRename func(chat model.Chat)
}

// Body stack pages.
const (
	sidebarList  = "list"
	sidebarEmpty = "empty"
)

// NewSidebar creates the chat list.
func NewSidebar(c *Context) *Sidebar {
	s := &Sidebar{c: c, list: newChatList(), rows: map[uintptr]*chatRow{}, curTab: tabChats}
	if h := c.host(); h != nil && h.sidebar == nil {
		h.sidebar = s
	}

	s.ids = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(s.setupRow)
	factory.ConnectBind(s.bindRow)
	factory.ConnectTeardown(s.teardownRow)

	// The selection is the open chat, for assistive technologies: its
	// items are not selectable (the keyboard and pointer activate), an
	// AT-SPI selection opens the chat (a11y_nav.go).
	s.sel = gtk.NewSingleSelection(s.ids)
	s.sel.SetAutoselect(false)
	s.sel.SetCanUnselect(true)
	s.sel.ConnectSelectionChanged(func(uint, uint) { s.selectionChanged() })
	s.view = gtk.NewListView(s.sel, &factory.ListItemFactory)
	s.view.AddCSSClass("chat-list")
	s.view.SetSingleClickActivate(true)
	// Tab leaves the list, the arrows move between chats (GTK's list
	// convention; ListTabAll took 50+ Tabs to get past the chats).
	s.view.SetTabBehavior(gtk.ListTabItem)
	s.view.ConnectActivate(func(pos uint) {
		if id := s.ids.String(pos); id != "" {
			s.Select(id)
		}
	})
	s.view.AddController(newShortcuts("<Shift>F10|Menu", s.openMenuForFocused))

	scroll := gtk.NewScrolledWindow()
	scroll.AddCSSClass("chat-list-scroll")
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(s.view)

	s.empty = gtk.NewLabel(i18n.T(emptyNoChats))
	s.empty.AddCSSClass("chat-list-empty")
	s.empty.SetWrap(true)
	s.empty.SetJustify(gtk.JustifyCenter)
	s.empty.SetVAlign(gtk.AlignCenter)

	s.body = gtk.NewStack()
	s.body.SetVExpand(true)
	s.body.AddNamed(scroll, sidebarList)
	s.body.AddNamed(s.empty, sidebarEmpty)
	s.body.SetVisibleChildName(sidebarEmpty)

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("sidebar")
	box.Append(s.newHeader())
	if specs := tabSpecs(extensions.tabs); len(specs) >= 2 {
		// ChatScreen.tsx: header, pill strip, search bar, tab content.
		chats := gtk.NewBox(gtk.OrientationVertical, 0)
		chats.AddCSSClass("sidebar-chats")
		chats.Append(s.newArchivedEntry())
		chats.Append(s.newArchivedHeader())
		chats.Append(s.body)
		strip, stack := s.newTabStrip(specs, chats)
		s.tabStrip = strip
		box.Append(hScrollable(strip)) // narrower than the pills: scrolls (minsize.go)
		box.Append(s.newSearchBar())
		box.Append(stack)
		for _, t := range s.tabs {
			setClass(&t.button.Widget, "active", t.spec.ID == tabChats)
		}
	} else {
		box.Append(s.newSearchBar())
		box.Append(s.newArchivedEntry())
		box.Append(s.newArchivedHeader())
		box.Append(s.body)
	}
	for _, f := range extensions.footers {
		box.Append(f.New(c.host()))
	}
	s.installMenuItems(box, extensions.menuItems)
	// Escape leaves the archived list (React ChatScreen.tsx); it only
	// reaches the sidebar while focus is inside it.
	box.AddController(newShortcuts("Escape", s.escape))
	s.Root = box
	s.menu = newChatMenu(s, box)
	s.updateArchived()
	return s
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
	icon.SetSizeRequest(rowAvatarSize, -1)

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
	s.list.setArchivedView(on)
	s.refresh()
	if len(s.list.shown) > 0 {
		s.view.ScrollTo(0, gtk.ListScrollNone, nil)
	}
}

// Archived reports whether the archived list is shown.
func (s *Sidebar) Archived() bool { return s.list.archived }

// updateArchived syncs the archived entry/header with the list state. The
// archived list closes itself once its last chat is unarchived (React).
func (s *Sidebar) updateArchived() {
	n := s.list.archivedCount()
	if s.list.archived && n == 0 {
		s.list.setArchivedView(false)
	}
	s.archivedCount.SetText(strconv.Itoa(n))
	s.archivedEntry.SetVisible(!s.list.archived && n > 0)
	s.archivedHeader.SetVisible(s.list.archived)
}

// newHeader copies ChatScreen.tsx Header: title, new-chat and menu buttons,
// self avatar.
func (s *Sidebar) newHeader() gtk.Widgetter {
	title := gtk.NewLabel(i18n.T("WhatsApp"))
	title.AddCSSClass("sidebar-title")
	title.SetXAlign(0)
	title.SetHExpand(true)

	s.self = NewAvatar(s.c, "", "", headerAvatarSize)
	self := gtk.BaseWidget(s.self.Root)
	self.AddCSSClass("self-avatar")
	self.SetVisible(false) // until Backend.Self answers

	header := gtk.NewBox(gtk.OrientationHorizontal, 4)
	header.AddCSSClass("sidebar-header")
	header.Append(title)
	header.Append(newHeaderButton(iconNewChat, i18n.T("New chat")))
	header.Append(s.newHeaderMenu())
	header.Append(s.self.Root)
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
	mb.SetMenuModel(headerMenuModel())
	if pop := mb.Popover(); pop != nil {
		pop.AddCSSClass("chat-menu")
		pop.SetHasArrow(false)
	}
	guardMenuButton(mb)
	s.headerMenu = mb
	return mb
}

// newHeaderButton is a round icon button. The actions (new chat, settings
// menu) are not implemented in the native UI yet.
func newHeaderButton(icon iconDef, tooltip string) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("header-button")
	b.SetTooltipText(tooltip)
	b.SetVAlign(gtk.AlignCenter)
	b.SetChild(newIcon(icon, headerIconSize, ""))
	return b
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

	pill := gtk.NewBox(gtk.OrientationHorizontal, 16)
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
				if v := c.host().chat; v != nil {
					v.ctl.queueNamesRestyle()
				} else {
					s.namesChanged()
				}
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

func (s *Sidebar) setupRow(obj *coreglib.Object) {
	item := listItem(obj)
	if item == nil {
		return
	}
	r := newChatRow(s.c)
	r.names = s.mentionName
	r.item = item
	item.SetSelectable(false) // arrows move the focus only; see s.sel
	item.SetChild(r.root)
	s.rows[obj.Native()] = r
	click := gtk.NewGestureClick()
	click.SetButton(3) // right click opens the chat menu
	click.ConnectPressed(func(_ int, x, y float64) {
		if s.openMenuAt(r, x, y) {
			click.SetState(gtk.EventSequenceClaimed)
		}
	})
	r.root.AddController(click)
}

func (s *Sidebar) bindRow(obj *coreglib.Object) {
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

// namesChanged rebinds the visible rows whose preview mentions someone (a
// display name arrived).
func (s *Sidebar) namesChanged() {
	for _, r := range s.rows {
		chat, ok := s.list.chat(r.id)
		if !ok || (s.typing[r.id] == nil && !view.HasMention(chat.LastEntities)) {
			continue
		}
		s.bindChatRow(r, chat)
	}
}

// teardownRow drops a row for good; its callbacks (the right-click
// gesture captures the row) would keep it alive (gobject_release.go).
func (s *Sidebar) teardownRow(obj *coreglib.Object) {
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
	s.selfGen++
	s.selfJID, s.selfLID, s.selfName = "", "", ""
	s.self.Update("", "")
	self := gtk.BaseWidget(s.self.Root)
	self.SetTooltipText("")
	self.SetVisible(false)
	s.selectedUnread = 0
	s.list.reset()
	s.ShowTab(tabChats)
	s.search.SetText("") // its changed handler refreshes when it had text
	s.refresh()
}

// refresh pushes chatList changes into the GTK model.
func (s *Sidebar) refresh() {
	s.list.expireMutes(s.now()) // their rows rebind below
	s.armMuteTimer()
	s.updateArchived()
	sp := s.list.diff()
	if !sp.empty() {
		// A selection or chat-data change can dirty several rows without
		// changing their IDs or order. Rebind those rows in place: splicing
		// them makes GtkListView recycle widgets and flashes their avatars.
		if s.sameIDs(sp) {
			dirty := make(map[string]bool, len(sp.added))
			for _, id := range sp.added {
				dirty[id] = true
			}
			for _, r := range s.rows {
				if dirty[r.id] {
					if chat, ok := s.list.chat(r.id); ok {
						s.bindChatRow(r, chat)
					}
				}
			}
		} else {
			s.ids.Splice(uint(sp.pos), uint(sp.removed), sp.added)
		}
	}
	s.syncSelection()
	if len(s.list.shown) > 0 {
		s.body.SetVisibleChildName(sidebarList)
		return
	}
	if s.list.query != "" && (len(s.list.chats) > 0 || s.list.archived) {
		s.empty.SetText(i18n.T(emptyNoMatches))
	} else {
		s.empty.SetText(i18n.T(emptyNoChats))
	}
	s.body.SetVisibleChildName(sidebarEmpty)
}

// sameIDs reports that the splice only changes data bound to existing rows.
func (s *Sidebar) sameIDs(sp listSplice) bool {
	if sp.removed != len(sp.added) || sp.pos+sp.removed > int(s.ids.NItems()) {
		return false
	}
	for i, id := range sp.added {
		if s.ids.String(uint(sp.pos+i)) != id {
			return false
		}
	}
	return true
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
		s.refresh()
	}
}

// RefreshAvatar reloads every avatar showing jid (EventPictureUpdate): the
// bound rows and the header's self avatar.
func (s *Sidebar) RefreshAvatar(jid string) {
	if jid == "" {
		return
	}
	for _, r := range s.rows {
		if r.avatarID == jid {
			r.avatar.Reload()
		}
	}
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
	if pos := s.list.position(chatID); pos >= 0 {
		s.view.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
	}
	if view.ShowsUnread(prev) { // a count or the marked-unread dot
		s.markRead(chatID)
	}
	s.selectedUnread = prev.Unread
	if s.OnSelect != nil {
		s.OnSelect(chat)
	}
}

// syncSelection makes the list's selection the open chat's row (none
// when it is not listed).
func (s *Sidebar) syncSelection() {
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
func (s *Sidebar) selectionChanged() {
	if s.syncingSel {
		return
	}
	id := ""
	if pos := s.sel.Selected(); pos != gtk.INVALID_LIST_POSITION {
		id = s.ids.String(pos)
	}
	glib.IdleAdd(func() {
		if id != "" && id != s.list.selected {
			s.Select(id)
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
