package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Starred messages (wave 3; WhatsApp: Star/Unstar in the message menu, a
// star in the bubble's meta row, "Starred messages" in chat info and in
// the main menu). Stars sync with the other devices through the backend
// (model.MessageStarrer). Clicking a starred message jumps to it.

const (
	actionStar     = "star"
	actionUnstar   = "unstar"
	orderStar      = 35
	starTimeout    = 15 * time.Second
	starredExtKey  = "w3.starred"
	starredPageID  = "starred-messages"
	starredMenuID  = "starred-messages"
	starredMenuOrd = 50
	starredInfoID  = "starred"
	starredInfoOrd = 25 // after the media section (20), before mute (30)
	starredSnippet = 300
)

// Icons: Material "star" and "star_border".
var (
	iconMsgStar   = iconDef{24, "M12 17.27L18.18 21l-1.64-7.03L22 9.24l-7.19-.61L12 2 9.19 8.63 2 9.24l5.46 4.73L5.82 21z"}
	iconMsgUnstar = iconDef{24, "M22 9.24l-7.19-.62L12 2 9.19 8.63 2 9.24l5.46 4.73L5.82 21 12 17.27 18.18 21l-1.63-7.03L22 9.24zM12 15.4l-3.76 2.27 1-4.28-3.32-2.88 4.38-.38L12 6.1l1.71 4.04 4.38.38-3.32 2.88 1 4.28L12 15.4z"}
)

func init() { registerStarExtensions() }

// registerStarExtensions registers Star/Unstar, the chat info row, the
// main-menu item and the list refresh handlers (init; tests call it after
// isolateExtensions).
func registerStarExtensions() {
	registerMessageAction(MessageAction{ID: actionStar, Label: "Star", Icon: &iconMsgStar, Order: orderStar,
		Visible:  func(a MessageActionCtx) bool { return starVisible(a, true) },
		Activate: func(a MessageActionCtx) { setStar(a.Host, a.Chat.ID, a.Msg, true) }})
	registerMessageAction(MessageAction{ID: actionUnstar, Label: "Unstar", Icon: &iconMsgUnstar, Order: orderStar,
		Visible:  func(a MessageActionCtx) bool { return starVisible(a, false) },
		Activate: func(a MessageActionCtx) { setStar(a.Host, a.Chat.ID, a.Msg, false) }})
	registerSidebarMenuItem(SidebarMenuItem{ID: starredMenuID, Label: "Starred messages", Order: starredMenuOrd,
		Activate: func(h *Host) { openStarredPage(h) }})
	registerInfoSection(infoSectionSpec{ID: starredInfoID, Order: starredInfoOrd, New: newStarredInfoSection})
	registerShortcut(Shortcut{ID: "starred-escape", Trigger: "Escape", Activate: starredEscape})
	for _, t := range []model.EventType{model.EventMessageUpdate, model.EventMessageRemoved, model.EventMessageDeleted} {
		registerEventHandler(t, "starred-refresh", refreshStarredLists)
	}
}

// starrerOf is the backend's model.MessageStarrer (nil without).
func starrerOf(h *Host) model.MessageStarrer {
	if h == nil {
		return nil
	}
	s, _ := h.Backend().(model.MessageStarrer)
	return s
}

// canStar: a message that is not revoked, a notice or still unsent.
func canStar(m model.Message) bool {
	if m.Deleted || m.Kind == model.KindDeleted || m.Kind.IsNotice() {
		return false
	}
	return !(m.FromMe && (m.Status == model.StatusPending || m.Status == model.StatusFailed || m.Status == model.StatusUnconfirmed))
}

// starVisible shows Star (star) on unstarred and Unstar (!star) on
// starred messages, when the backend stars.
func starVisible(a MessageActionCtx, star bool) bool {
	if starrerOf(a.Host) == nil {
		return false
	}
	if !star {
		return a.Msg.Starred
	}
	return !a.Msg.Starred && canStar(a.Msg)
}

// setStar stars or unstars m of chatID: the loaded message shows the new
// state at once; the backend call runs off the main thread and a failure
// puts the old state back with a toast.
func setStar(h *Host, chatID string, m model.Message, star bool) {
	s := starrerOf(h)
	if s == nil || m.ID == "" {
		return
	}
	if chatID == "" {
		chatID = m.ChatID
	}
	mark := func(on bool) {
		h.UpdateMessage(chatID, m.ID, func(x model.Message) model.Message { x.Starred = on; return x })
	}
	mark(star)
	c := h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), starTimeout)
		defer cancel()
		err := s.StarMessage(ctx, chatID, m.ID, star)
		if err == nil {
			return
		}
		c.Post(func() {
			mark(!star)
			h.Toast(starErrorText(star, err))
		})
	}()
}

// starErrorText is the toast of a failed star or unstar.
func starErrorText(star bool, err error) string {
	switch {
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("This message can't be starred")
	case star:
		return i18n.T("Couldn't star the message")
	}
	return i18n.T("Couldn't unstar the message")
}

// --- starred lists ---

// starredHub tracks the open starred lists (Host.Ext), for refreshes, and
// the list of the open Starred messages page (Escape).
type starredHub struct {
	lists []*starredList
	page  *starredList
}

func starredHubOf(h *Host) *starredHub {
	return hostExt(h, starredExtKey, func() *starredHub { return &starredHub{} })
}

// starredList is a list of starred messages: one chat's (chatID set) or
// every chat's (chat names shown). Rows jump to their message.
type starredList struct {
	h      *Host
	chatID string // "" = every chat
	root   *gtk.Box
	stack  *gtk.Stack
	empty  *gtk.Label
	box    *gtk.ListBox
	back   *gtk.Button // the page's back arrow (nil in chat info)

	msgs    []model.Message
	names   map[string]string // chat names (every chat)
	gen     int
	loading bool
	again   bool // a refresh waits for the load in flight
	closed  bool
	ctx     context.Context
	cancel  context.CancelFunc
}

func newStarredList(h *Host, chatID string) *starredList {
	l := &starredList{h: h, chatID: chatID, names: map[string]string{}}
	l.ctx, l.cancel = context.WithCancel(ctxOf(h.c))
	l.root = gtk.NewBox(gtk.OrientationVertical, 0)
	l.root.AddCSSClass("starred-list")
	l.root.SetVExpand(true)
	// The spinner and the empty state sit in the middle of the list's
	// room, like the other empty states.
	spinner := gtk.NewSpinner()
	spinner.SetSizeRequest(24, 24)
	spinner.SetHAlign(gtk.AlignCenter)
	spinner.SetVAlign(gtk.AlignCenter)
	l.empty = gtk.NewLabel(i18n.T("No starred messages"))
	l.empty.AddCSSClass("info-muted")
	l.empty.AddCSSClass("starred-empty")
	l.empty.SetVAlign(gtk.AlignCenter)
	l.empty.SetWrap(true)
	l.box = gtk.NewListBox()
	l.box.AddCSSClass("starred-rows")
	l.box.SetSelectionMode(gtk.SelectionNone)
	l.box.SetActivateOnSingleClick(true)
	singleTabStop(l.box) // Tab leaves the list, arrows move between rows (a11y_tabstop.go)
	l.box.ConnectRowActivated(func(row *gtk.ListBoxRow) { l.activate(row.Index()) })
	l.stack = gtk.NewStack()
	l.stack.AddNamed(spinner, "loading")
	l.stack.AddNamed(l.empty, "empty")
	l.stack.AddNamed(l.box, "list")
	l.stack.SetVisibleChildName("loading")
	l.stack.SetVExpand(true)
	l.root.Append(l.stack)
	hub := starredHubOf(h)
	hub.lists = append(hub.lists, l)
	l.load()
	return l
}

// load reads the starred messages (and, for every chat, the chat names)
// off the main thread; a load requested while one runs follows it.
func (l *starredList) load() {
	s := starrerOf(l.h)
	if l.closed || s == nil {
		return
	}
	if l.loading {
		l.again = true
		return
	}
	l.loading, l.again = true, false
	l.gen++
	gen, chatID, ctx, b, c := l.gen, l.chatID, l.ctx, l.h.Backend(), l.h.Context()
	go func() {
		tctx, cancel := context.WithTimeout(ctx, starTimeout)
		defer cancel()
		msgs, err := s.StarredMessages(tctx, chatID)
		var names map[string]string
		if err == nil && chatID == "" {
			if chats, cerr := b.ListChats(tctx); cerr == nil {
				names = make(map[string]string, len(chats))
				for _, ch := range chats {
					names[ch.ID] = forwardChatName(ch)
				}
			}
		}
		c.Post(func() { l.loaded(gen, msgs, names, err) })
	}()
}

func (l *starredList) loaded(gen int, msgs []model.Message, names map[string]string, err error) {
	if l.closed || gen != l.gen {
		return
	}
	l.loading = false
	if err != nil {
		l.empty.SetText(i18n.T("Couldn't load starred messages"))
		l.stack.SetVisibleChildName("empty")
	} else {
		l.msgs = msgs
		for k, v := range names {
			l.names[k] = v
		}
		l.render()
	}
	if l.again {
		l.load()
	}
}

// render rebuilds the rows.
func (l *starredList) render() {
	for child := l.box.FirstChild(); child != nil; child = l.box.FirstChild() {
		l.box.Remove(child)
	}
	if len(l.msgs) == 0 {
		l.empty.SetText(i18n.T("No starred messages"))
		l.stack.SetVisibleChildName("empty")
		return
	}
	now := hostNow(l.h)
	for _, m := range l.msgs {
		l.box.Append(l.row(m, now))
	}
	l.stack.SetVisibleChildName("list")
}

// row is one starred message: who (and in which chat), when, and the
// snippet.
func (l *starredList) row(m model.Message, now time.Time) *gtk.ListBoxRow {
	who := gtk.NewLabel(starredWho(l.h, m, l.chatID == "", l.names))
	who.AddCSSClass("starred-who")
	who.SetXAlign(0)
	who.SetHExpand(true)
	who.SetEllipsize(pango.EllipsizeEnd)
	when := gtk.NewLabel(starredTimeT(view.ChatTimeLabel(m.At, now)))
	when.AddCSSClass("starred-time")
	top := gtk.NewBox(gtk.OrientationHorizontal, 8)
	top.Append(who)
	top.Append(when)
	media := newMediaIcon(16, "starred-snippet")
	snippet := gtk.NewLabel(media.snippet(m.Kind, m.Text, starredSnippetText(m)))
	snippet.AddCSSClass("starred-snippet")
	snippet.SetXAlign(0)
	snippet.SetWrap(true)
	snippet.SetWrapMode(pango.WrapWordChar)
	snippet.SetLines(3)
	snippet.SetEllipsize(pango.EllipsizeEnd)
	bottom := gtk.NewBox(gtk.OrientationHorizontal, 8)
	bottom.Append(mediaLine(media, snippet))
	bottom.Append(newIcon(iconMsgStar, 14, "starred-icon"))
	col := gtk.NewBox(gtk.OrientationVertical, 2)
	col.AddCSSClass("starred-row")
	col.Append(top)
	col.Append(bottom)
	row := gtk.NewListBoxRow()
	row.SetChild(col)
	return row
}

// activate jumps to the message of row i.
func (l *starredList) activate(i int) {
	if l.closed || i < 0 || i >= len(l.msgs) {
		return
	}
	m, h := l.msgs[i], l.h
	if l.chatID == "" {
		// The page covers the chat pane, also the open chat's.
		h.CloseContent(starredPageID)
	}
	jumpToMediaMessage(h, m.ChatID, m.ID)
}

// has reports whether message id of chat is listed.
func (l *starredList) has(chat, id string) bool {
	return slices.ContainsFunc(l.msgs, func(m model.Message) bool { return m.ChatID == chat && m.ID == id })
}

// relevant reports whether ev changes what l shows.
func (l *starredList) relevant(ev model.Event) bool {
	if l.chatID != "" && ev.ChatID != l.chatID {
		return false
	}
	switch ev.Type {
	case model.EventMessageUpdate:
		if ev.Message == nil {
			return false
		}
		return ev.Message.Starred != l.has(ev.ChatID, ev.Message.ID) || (ev.Message.Starred && ev.Message.Edited)
	case model.EventMessageRemoved, model.EventMessageDeleted:
		return slices.ContainsFunc(ev.MessageIDs, func(id string) bool { return l.has(ev.ChatID, id) })
	}
	return false
}

// close stops the list's work and forgets it.
func (l *starredList) close() {
	if l.closed {
		return
	}
	l.closed = true
	l.cancel()
	hub := starredHubOf(l.h)
	hub.lists = slices.DeleteFunc(hub.lists, func(o *starredList) bool { return o == l })
	if hub.page == l {
		hub.page = nil
	}
}

// refreshStarredLists reloads the open lists an event changes.
func refreshStarredLists(h *Host, ev model.Event) {
	hub, ok := h.Ext(starredExtKey, nil).(*starredHub)
	if !ok {
		return
	}
	for _, l := range slices.Clone(hub.lists) {
		if l.relevant(ev) {
			l.load()
		}
	}
}

// starredWho is a row's first line: "You" or the sender, and the chat's
// name (every chat) when it is a group or differs from the sender.
func starredWho(h *Host, m model.Message, withChat bool, names map[string]string) string {
	sender := ""
	switch {
	case m.FromMe:
		sender = i18n.T("You")
	default:
		if n, ok := h.Name(m.SenderID); ok && n != "" {
			sender = n
		} else if strings.TrimSpace(m.SenderName) != "" {
			sender = m.SenderName
		} else {
			sender = jidFallbackName(m.SenderID)
		}
	}
	if !withChat {
		return sender
	}
	chat := names[m.ChatID]
	if chat == "" {
		chat = jidFallbackName(m.ChatID)
	}
	if chat == sender {
		return sender
	}
	return sender + " ▸ " + chat
}

// starredTimeT translates view.ChatTimeLabel's "Yesterday".
func starredTimeT(s string) string {
	if s == "Yesterday" {
		return i18n.T("Yesterday")
	}
	return s
}

// starredSnippetText is a row's text: the message text (formatting
// markers removed) or the placeholder of its kind, cut to starredSnippet
// bytes.
func starredSnippetText(m model.Message) string {
	q := model.Quote{Kind: m.Kind, Text: m.Text, Entities: m.Entities, FileName: m.FileName}
	text, _ := quoteSnippetRich(q, nil)
	text, _ = clipRich(text, nil, starredSnippet)
	return text
}

// --- pages ---

// openStarredPage shows every chat's starred messages in the content
// pane (the main menu's "Starred messages").
func openStarredPage(h *Host) *starredList {
	if h == nil {
		return nil
	}
	if starrerOf(h) == nil {
		h.Toast(i18n.T("Starred messages are not available"))
		return nil
	}
	l := newStarredList(h, "")
	// WhatsApp's header: a back arrow, then the title. It is the header of
	// the side panels (their height, divider, button and title), which the
	// chat header beside it matches.
	l.back = gtk.NewButton()
	l.back.AddCSSClass("header-button")
	l.back.AddCSSClass("starred-back")
	l.back.SetTooltipText(i18n.T("Back"))
	setAccessibleLabel(l.back, i18n.T("Back"))
	l.back.SetChild(newIcon(iconGoBack, backIconSize, ""))
	l.back.ConnectClicked(func() { h.CloseContent(starredPageID) })
	title := gtk.NewLabel(i18n.T("Starred messages"))
	title.AddCSSClass("side-panel-title")
	title.AddCSSClass("starred-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	title.SetEllipsize(pango.EllipsizeEnd)
	header := gtk.NewBox(gtk.OrientationHorizontal, 16)
	header.AddCSSClass("side-panel-header")
	header.AddCSSClass("starred-header")
	header.Append(l.back)
	header.Append(title)
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.AddCSSClass("starred-page")
	page.Append(header)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(l.root)
	page.Append(scroll)
	h.ShowContent(ContentPage{ID: starredPageID, Body: page, OnClose: l.close})
	starredHubOf(h).page = l
	// Keyboard users start in the page (the menu that opened it is gone).
	l.back.GrabFocus()
	return l
}

// starredEscape closes the open Starred messages page (a registered
// Escape shortcut: after full pages and the side panel). It reports
// whether it did.
func starredEscape(h *Host) bool {
	hub, ok := h.Ext(starredExtKey, nil).(*starredHub)
	if !ok || hub.page == nil || hub.page.closed {
		return false
	}
	h.CloseContent(starredPageID)
	return true
}

// starredInfoSection is the chat info row "Starred messages" opening the
// chat's starred list as a sub-page.
type starredInfoSection struct {
	h     *Host
	chat  model.Chat
	nav   infoNav
	block *gtk.Box // a block of the page like its siblings: their margins, a divider under it
	row   *gtk.Button
	list  *starredList
}

func newStarredInfoSection(h *Host, chat model.Chat, nav infoNav) infoSection {
	if h == nil || chat.ID == "" || starrerOf(h) == nil {
		return nil
	}
	s := &starredInfoSection{h: h, chat: chat, nav: nav}
	s.row, _ = infoRowButton(iconMsgStar, i18n.T("Starred messages"), false)
	s.row.AddCSSClass("starred-info-row")
	s.row.ConnectClicked(s.open)
	s.block = infoBlock()
	s.block.Append(s.row)
	return s
}

func (s *starredInfoSection) Root() gtk.Widgetter { return s.block }
func (s *starredInfoSection) Refresh()            {}

// Close drops the open sub-page's list.
func (s *starredInfoSection) Close() {
	if s.list != nil {
		s.list.close()
		s.list = nil
	}
}

// open pushes the chat's starred list.
func (s *starredInfoSection) open() {
	if s.nav == nil {
		return
	}
	l := newStarredList(s.h, s.chat.ID)
	s.list = l
	s.nav.Push(i18n.T("Starred messages"), l.root, func() {
		l.close()
		if s.list == l {
			s.list = nil
		}
	})
}
