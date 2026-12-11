package gtkui

import (
	"context"
	"log"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Header geometry copied from ChatScreen.tsx Header.
const (
	headerAvatarSize = 32
	headerIconSize   = 24
	searchIconSize   = 20
)

// Placeholder copy for the search field and empty states.
const (
	searchPlaceholder = "Search or start new chat" // ChatScreen.tsx SearchBar
	emptyNoChats      = "No chats available. Start a conversation!"
	emptyNoMatches    = "No chats match your search."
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
	view   *gtk.ListView
	rows   map[uintptr]*chatRow // keyed by GtkListItem pointer
	body   *gtk.Stack
	empty  *gtk.Label
	search *gtk.Text
	self   *Avatar
}

// Body stack pages.
const (
	sidebarList  = "list"
	sidebarEmpty = "empty"
)

// NewSidebar creates the chat list.
func NewSidebar(c *Context) *Sidebar {
	s := &Sidebar{c: c, list: newChatList(), rows: map[uintptr]*chatRow{}}

	s.ids = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(s.setupRow)
	factory.ConnectBind(s.bindRow)
	factory.ConnectTeardown(s.teardownRow)

	s.view = gtk.NewListView(gtk.NewNoSelection(s.ids), &factory.ListItemFactory)
	s.view.AddCSSClass("chat-list")
	s.view.SetSingleClickActivate(true)
	s.view.ConnectActivate(func(pos uint) {
		if id := s.ids.String(pos); id != "" {
			s.Select(id)
		}
	})

	scroll := gtk.NewScrolledWindow()
	scroll.AddCSSClass("chat-list-scroll")
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(s.view)

	s.empty = gtk.NewLabel(emptyNoChats)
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
	box.Append(s.newSearchBar())
	box.Append(s.body)
	s.Root = box
	return s
}

// newHeader copies ChatScreen.tsx Header: title, new-chat and menu buttons,
// self avatar.
func (s *Sidebar) newHeader() gtk.Widgetter {
	title := gtk.NewLabel("WhatsApp")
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
	header.Append(newHeaderButton(iconNewChat, "New chat"))
	header.Append(newHeaderButton(iconMenu, "Menu"))
	header.Append(s.self.Root)
	return header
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
	s.search = gtk.NewText()
	s.search.AddCSSClass("search-text")
	s.search.SetPlaceholderText(searchPlaceholder)
	s.search.SetHExpand(true)
	s.search.SetVAlign(gtk.AlignCenter)
	s.search.SetMaxLength(256)
	s.search.ConnectChanged(func() {
		s.list.setQuery(s.search.Text())
		s.refresh()
	})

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
	return bar
}

// loadSelf fetches the account profile for the header avatar. The shell
// calls it once logged in (before pairing there is no profile).
func (s *Sidebar) loadSelf() {
	c := s.c
	if c == nil || c.Backend == nil || c.Post == nil {
		return
	}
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
			s.self.Update(p.JID, p.Name)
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
	item.SetChild(r.root)
	s.rows[obj.Native()] = r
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
	r.bind(chat, id == s.list.selected, s.now())
}

func (s *Sidebar) teardownRow(obj *coreglib.Object) {
	delete(s.rows, obj.Native())
}

func (s *Sidebar) now() time.Time {
	if s.c != nil && s.c.Now != nil {
		return s.c.Now()
	}
	return time.Now()
}

// refresh pushes chatList changes into the GTK model.
func (s *Sidebar) refresh() {
	sp := s.list.diff()
	if !sp.empty() {
		s.ids.Splice(uint(sp.pos), uint(sp.removed), sp.added)
	}
	if len(s.list.shown) > 0 {
		s.body.SetVisibleChildName(sidebarList)
		return
	}
	if s.list.query != "" && len(s.list.chats) > 0 {
		s.empty.SetText(emptyNoMatches)
	} else {
		s.empty.SetText(emptyNoChats)
	}
	s.body.SetVisibleChildName(sidebarEmpty)
}

// SetChats replaces the chat list.
func (s *Sidebar) SetChats(chats []model.Chat) {
	s.list.set(chats)
	s.refresh()
}

// Apply updates the list for NewMessage, MessageStatus and ChatMuted events.
// ChatListRefresh needs no work here: the shell reloads and calls SetChats.
func (s *Sidebar) Apply(ev model.Event) {
	if s.list.apply(ev) {
		s.refresh()
	}
}

// Select opens chatID as if the user clicked it: highlights the row, clears
// its unread counter (locally and via Backend.MarkRead) and calls OnSelect.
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
	if prev.Unread > 0 {
		s.markRead(chatID)
	}
	if s.OnSelect != nil {
		s.OnSelect(chat)
	}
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
