package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Scrolling thresholds.
const (
	// loadOlderPx: load older history when the viewport top is this close
	// to the top of the loaded content.
	loadOlderPx = 200
	// atBottomPx: the view counts as "at the bottom" within this distance.
	atBottomPx = 40
	// pinFrames: frames spent re-pinning to the bottom after a jump, while
	// the list view replaces estimated row heights with measured ones.
	pinFrames = 8
)

// ChatView shows the open conversation: header, message history and
// composer. Main-thread only.
type ChatView struct {
	Root gtk.Widgetter

	c   *Context
	ctl *chatController

	avatar   *Avatar
	name     *gtk.Label
	subtitle *gtk.Label
	phone    *gtk.DrawingArea

	list    *gtk.ListView
	keys    *gtk.StringList
	scroll  *gtk.ScrolledWindow
	adj     *gtk.Adjustment
	spinner *gtk.Spinner
	input   *composer

	rows    []view.Row
	byKey   map[string]view.Row
	items   map[uintptr]*timelineRow // list item → its widget
	bound   map[string]*timelineRow  // row key → widget currently showing it
	isGroup bool
	drafts  map[string]string

	settled bool // initial jump to bottom finished; paging allowed
	pinning int  // frames left in the current pin-to-bottom
	tickID  uint
}

// NewChatView creates the conversation pane.
func NewChatView(c *Context) *ChatView {
	v := &ChatView{
		c:      c,
		byKey:  map[string]view.Row{},
		items:  map[uintptr]*timelineRow{},
		bound:  map[string]*timelineRow{},
		drafts: map[string]string{},
	}
	v.ctl = newChatController(c, v)

	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("chat-view")
	root.Append(v.buildHeader())
	root.Append(v.buildHistory())

	v.input = newComposer(c)
	v.input.onSend = v.ctl.send
	root.Append(v.input.root)

	v.Root = root
	return v
}

// buildHeader copies ChatHeader.tsx: avatar, name, subtitle, call and info
// icons (decorative in this phase).
func (v *ChatView) buildHeader() gtk.Widgetter {
	v.avatar = NewAvatar(v.c, "", "", 40)

	v.name = gtk.NewLabel("")
	v.name.AddCSSClass("chat-title")
	v.name.SetXAlign(0)
	v.name.SetEllipsize(pango.EllipsizeEnd)

	v.subtitle = gtk.NewLabel("")
	v.subtitle.AddCSSClass("chat-subtitle")
	v.subtitle.SetXAlign(0)
	v.subtitle.SetEllipsize(pango.EllipsizeEnd)
	v.subtitle.SetVisible(false)

	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetVAlign(gtk.AlignCenter)
	text.SetHExpand(true)
	text.Append(v.name)
	text.Append(v.subtitle)

	v.phone = newIcon(iconChatPhone, 22, "header-icon")
	info := newIcon(iconChatInfo, 20, "header-icon")
	info.AddCSSClass("info")

	h := gtk.NewBox(gtk.OrientationHorizontal, 12)
	h.AddCSSClass("chat-header")
	h.Append(v.avatar.Root)
	h.Append(text)
	h.Append(v.phone)
	h.Append(info)
	return h
}

// buildHistory: the static wallpaper (color + tile at low opacity, like the
// web UI's .chat-wallpaper::after) under the scrolling message list.
func (v *ChatView) buildHistory() gtk.Widgetter {
	tile := gtk.NewBox(gtk.OrientationVertical, 0)
	tile.AddCSSClass("chat-wallpaper-tile")
	tile.SetHExpand(true)
	tile.SetVExpand(true)
	tile.SetCanTarget(false)

	v.keys = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(v.setupItem)
	factory.ConnectBind(v.bindItem)
	factory.ConnectUnbind(v.unbindItem)
	factory.ConnectTeardown(v.teardownItem)
	v.list = gtk.NewListView(gtk.NewNoSelection(v.keys), &factory.ListItemFactory)
	v.list.AddCSSClass("message-list")

	v.scroll = gtk.NewScrolledWindow()
	v.scroll.AddCSSClass("chat-scroll")
	v.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	v.scroll.SetChild(v.list)
	v.adj = v.scroll.VAdjustment()
	v.adj.ConnectValueChanged(v.maybeLoadOlder)
	v.adj.ConnectChanged(v.maybeLoadOlder)

	v.spinner = gtk.NewSpinner()
	v.spinner.SetSizeRequest(32, 32)
	v.spinner.SetHAlign(gtk.AlignCenter)
	v.spinner.SetVAlign(gtk.AlignCenter)
	v.spinner.SetVisible(false)

	ov := gtk.NewOverlay()
	ov.AddCSSClass("chat-wallpaper")
	ov.SetVExpand(true)
	ov.SetChild(tile)
	ov.AddOverlay(v.scroll)
	ov.AddOverlay(v.spinner)
	return ov
}

// chatListItem extracts the *gtk.ListItem a factory signal refers to.
func chatListItem(obj *coreglib.Object) *gtk.ListItem {
	if li, ok := obj.Cast().(*gtk.ListItem); ok {
		return li
	}
	return &gtk.ListItem{Object: obj}
}

func (v *ChatView) setupItem(obj *coreglib.Object) {
	li := chatListItem(obj)
	li.SetActivatable(false)
	li.SetFocusable(false)
	li.SetSelectable(false)
	w := newTimelineRow(v.c)
	li.SetChild(w.root)
	v.items[obj.Native()] = w
}

func (v *ChatView) bindItem(obj *coreglib.Object) {
	w := v.items[obj.Native()]
	if w == nil {
		return
	}
	so, ok := chatListItem(obj).Item().Cast().(*gtk.StringObject)
	if !ok {
		return
	}
	key := so.String()
	r, ok := v.byKey[key]
	if !ok {
		return
	}
	w.bind(r, v.isGroup)
	v.bound[key] = w
}

func (v *ChatView) unbindItem(obj *coreglib.Object) {
	w := v.items[obj.Native()]
	if w != nil && v.bound[w.key] == w {
		delete(v.bound, w.key)
	}
}

func (v *ChatView) teardownItem(obj *coreglib.Object) {
	delete(v.items, obj.Native())
}

// Open shows chat.
func (v *ChatView) Open(chat model.Chat) {
	if prev := v.ctl.chatID(); prev != "" {
		if t := v.input.text(); t != "" {
			v.drafts[prev] = t
		} else {
			delete(v.drafts, prev)
		}
	}
	v.name.SetText(chat.Name)
	v.isGroup = chat.Kind == model.ChatGroup
	// The web UI shows no subtitle for direct chats, and for groups a
	// participant list the backend cannot supply yet (rulings R8/R9), so the
	// line stays hidden and the name centers vertically.
	v.setSubtitle("")
	v.phone.SetVisible(!v.isGroup)
	v.avatar.Update(chat.ID, chat.Name)

	v.input.setChat(chat)
	if chat.ID != v.ctl.chatID() {
		v.input.clear()
		v.input.restore(v.drafts[chat.ID])
		delete(v.drafts, chat.ID)
		v.ctl.open(chat)
	}
	v.input.focus()
}

// setSubtitle shows text under the chat name; "" hides the line.
func (v *ChatView) setSubtitle(text string) {
	v.subtitle.SetText(text)
	v.subtitle.SetVisible(text != "")
}

// restyle rebinds the rows on screen, e.g. after a theme change (link and
// mention colors are Pango attributes computed for the current theme).
func (v *ChatView) restyle() {
	for key, w := range v.bound {
		if r, ok := v.byKey[key]; ok {
			w.bind(r, v.isGroup)
		}
	}
}

// Apply handles NewMessage and MessageStatus events for the open chat.
func (v *ChatView) Apply(ev model.Event) { v.ctl.apply(ev) }

// ChatID is the open chat's ID, or "".
func (v *ChatView) ChatID() string { return v.ctl.chatID() }

// Loaded reports whether the open chat's first page is shown and the view
// has settled at the bottom (used by screenshot mode).
func (v *ChatView) Loaded() bool { return v.ctl.loaded && v.settled }

// --- chatSurface ---

func (v *ChatView) setRows(rows []view.Row, upd rowUpdate) {
	follow := upd == updSent || upd == updReset || (upd == updNew && v.atBottom())

	d := diffTimeline(v.rows, rows)
	v.rows = rows
	v.byKey = make(map[string]view.Row, len(rows))
	for _, r := range rows {
		v.byKey[r.Key] = r
	}
	if d.removed > 0 || len(d.added) > 0 {
		v.keys.Splice(uint(d.pos), uint(d.removed), d.added)
	}
	for _, key := range d.changed {
		if w := v.bound[key]; w != nil {
			w.bind(v.byKey[key], v.isGroup)
		}
	}

	if upd == updReset {
		v.settled = false
	}
	if follow {
		v.pinToBottom()
	}
}

func (v *ChatView) setLoading(loading bool) {
	v.spinner.SetVisible(loading)
	v.spinner.SetSpinning(loading)
	gtk.BaseWidget(v.scroll).SetVisible(!loading)
}

func (v *ChatView) restoreDraft(text string) { v.input.restore(text) }

// --- scrolling ---

func (v *ChatView) atBottom() bool {
	upper := v.adj.Upper()
	return upper <= 0 || v.adj.Value()+v.adj.PageSize() >= upper-atBottomPx
}

// pinToBottom scrolls to the last row and keeps it there for a few frames
// while row heights are measured.
func (v *ChatView) pinToBottom() {
	v.pinning = pinFrames
	v.scrollEnd()
	if v.tickID != 0 {
		return
	}
	v.tickID = v.list.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		v.scrollEnd()
		v.pinning--
		if v.pinning > 0 {
			return true
		}
		v.tickID = 0
		if v.ctl.loaded {
			v.settled = true
			v.maybeLoadOlder()
		}
		return false
	})
}

func (v *ChatView) scrollEnd() {
	if n := v.keys.NItems(); n > 0 {
		v.list.ScrollTo(n-1, gtk.ListScrollNone, nil)
	}
	if upper, page := v.adj.Upper(), v.adj.PageSize(); upper > page {
		v.adj.SetValue(upper - page)
	}
}

// maybeLoadOlder pages in history when the viewport nears the top.
func (v *ChatView) maybeLoadOlder() {
	if !v.settled || v.pinning > 0 {
		return
	}
	if v.adj.Value() < loadOlderPx {
		v.ctl.loadOlder()
	}
}
