package gtkui

import (
	"context"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// chatActions is the optional backend half of the chat context menu
// (*backend.Backend and the fake implement it). Without it the menu is off.
type chatActions interface {
	ToggleChatPin(ctx context.Context, chatID string, pinned bool) error
	ToggleChatArchive(ctx context.Context, chatID string, archived bool) error
	ToggleChatMute(ctx context.Context, chatID string, muted bool) error
}

// chatMuterFor mutes a chat for a while (d <= 0 = forever). Without it the
// menu offers only a permanent mute.
type chatMuterFor interface {
	MuteChatFor(ctx context.Context, chatID string, d time.Duration) error
}

// Menu action names (prefix chatMenuGroup).
const (
	chatMenuGroup = "chatmenu"
	actPin        = "pin"
	actArchive    = "archive"
	actUnmute     = "unmute"
)

// Copy shown by the chat menu (ChatScreen.tsx chat context menu) and its
// failure toasts.
const (
	menuPin       = "Pin chat"
	menuUnpin     = "Unpin chat"
	menuArchive   = "Archive chat"
	menuUnarchive = "Unarchive chat"
	menuMute      = "Mute notifications"
	menuUnmute    = "Unmute notifications"

	failPin     = "Couldn't update the pin. Try again."
	failArchive = "Couldn't update the archive. Try again."
	failMute    = "Couldn't update notifications. Try again."
)

// menuItem is one entry of the chat menu: an action, or a submenu.
type menuItem struct {
	label, action string
	sub           []menuItem
}

// chatMenuItems lists the menu for chat at now. timed adds the 8 hours /
// 1 week mute choices (else "Mute notifications" mutes forever).
func chatMenuItems(c model.Chat, now time.Time, timed bool) []menuItem {
	items := make([]menuItem, 0, 3)
	if c.Pinned {
		items = append(items, menuItem{label: menuUnpin, action: actPin})
	} else {
		items = append(items, menuItem{label: menuPin, action: actPin})
	}
	if c.Archived {
		items = append(items, menuItem{label: menuUnarchive, action: actArchive})
	} else {
		items = append(items, menuItem{label: menuArchive, action: actArchive})
	}
	switch {
	case view.IsMuted(c, now):
		items = append(items, menuItem{label: menuUnmute, action: actUnmute})
	case timed:
		sub := make([]menuItem, 0, 3)
		for _, o := range view.MuteOptions() {
			sub = append(sub, menuItem{label: o.Label(), action: o.Action()})
		}
		items = append(items, menuItem{label: menuMute, sub: sub})
	default:
		items = append(items, menuItem{label: menuMute, action: view.MuteAlways.Action()})
	}
	return items
}

func menuModel(items []menuItem) *gio.Menu {
	m := gio.NewMenu()
	for _, it := range items {
		if it.sub != nil {
			m.AppendSubmenu(it.label, menuModel(it.sub))
			continue
		}
		m.Append(it.label, chatMenuGroup+"."+it.action)
	}
	return m
}

// chatMenu is the row context menu (right click, Menu key, Shift+F10):
// Pin/Unpin, Archive/Unarchive, Mute (8 hours, 1 week, Always)/Unmute.
// Main-thread only.
type chatMenu struct {
	s       *Sidebar
	popover *gtk.PopoverMenu
	chatID  string // chat the open menu acts on
}

func newChatMenu(s *Sidebar, parent *gtk.Box) *chatMenu {
	m := &chatMenu{s: s}
	group := gio.NewSimpleActionGroup()
	add := func(name string, f func(id string)) {
		a := gio.NewSimpleAction(name, nil)
		a.ConnectActivate(func(*glib.Variant) {
			if m.chatID != "" {
				f(m.chatID)
			}
		})
		group.AddAction(a)
	}
	add(actPin, s.togglePin)
	add(actArchive, s.toggleArchive)
	add(actUnmute, func(id string) { s.setMuted(id, false, view.MuteAlways) })
	for _, o := range view.MuteOptions() {
		add(o.Action(), func(id string) { s.setMuted(id, true, o) })
	}
	parent.InsertActionGroup(chatMenuGroup, group)

	m.popover = gtk.NewPopoverMenuFromModel(gio.NewMenu())
	m.popover.AddCSSClass("chat-menu")
	m.popover.SetHasArrow(false)
	m.popover.SetPosition(gtk.PosBottom)
	m.popover.SetHAlign(gtk.AlignStart)
	m.popover.SetParent(parent)
	return m
}

// open shows the menu for chatID pointing at rect (in parent coordinates).
// It reports whether the menu opened.
func (m *chatMenu) open(chatID string, rect gdk.Rectangle) bool {
	chat, ok := m.s.list.chat(chatID)
	if !ok || m.s.actions() == nil {
		return false
	}
	_, timed := m.s.c.Backend.(chatMuterFor)
	m.chatID = chatID
	m.popover.SetMenuModel(menuModel(chatMenuItems(chat, m.s.now(), timed)))
	m.popover.SetPointingTo(&rect)
	m.popover.Popup()
	return true
}

// openMenuAt opens the menu for the chat bound to r at (x, y) in r's
// coordinates (right click).
func (s *Sidebar) openMenuAt(r *chatRow, x, y float64) bool {
	if r == nil || r.id == "" {
		return false
	}
	p, ok := gtk.BaseWidget(r.root).ComputePoint(s.Root, graphene.NewPointAlloc().Init(float32(x), float32(y)))
	if !ok {
		return false
	}
	return s.menu.open(r.id, gdk.NewRectangle(int(p.X()), int(p.Y()), 1, 1))
}

// openMenuForFocused opens the menu under the focused row (Menu key,
// Shift+F10). It reports whether a focused row was found.
func (s *Sidebar) openMenuForFocused() bool {
	for _, r := range s.rows {
		parent := gtk.BaseWidget(r.root).Parent()
		if parent == nil || r.id == "" || !gtk.BaseWidget(parent).IsFocus() {
			continue
		}
		b, ok := gtk.BaseWidget(r.root).ComputeBounds(s.Root)
		if !ok {
			return false
		}
		return s.menu.open(r.id, gdk.NewRectangle(int(b.X())+rowAvatarSize, int(b.Y()+b.Height()/2), 1, 1))
	}
	return false
}

// OpenMenu opens the chat menu of a shown chat (screenshots and tests).
func (s *Sidebar) OpenMenu(chatID string) bool {
	for _, r := range s.rows {
		if r.id == chatID {
			return s.openMenuAt(r, rowAvatarSize+32, 24)
		}
	}
	return false
}

// actions is the backend's chat-state API, or nil.
func (s *Sidebar) actions() chatActions {
	if s.c == nil || s.c.Post == nil {
		return nil
	}
	a, _ := s.c.Backend.(chatActions)
	return a
}

func (s *Sidebar) togglePin(id string) {
	prev, ok := s.list.chat(id)
	a := s.actions()
	if !ok || a == nil {
		return
	}
	want, at := !prev.Pinned, s.now()
	s.runChatAction(id, fieldPin, failPin,
		func() { s.list.setPinned(id, want, at) },
		func() { s.list.setPinned(id, prev.Pinned, prev.PinnedAt) },
		func(ctx context.Context) error { return a.ToggleChatPin(ctx, id, want) })
}

func (s *Sidebar) toggleArchive(id string) {
	prev, ok := s.list.chat(id)
	a := s.actions()
	if !ok || a == nil {
		return
	}
	want := !prev.Archived
	s.runChatAction(id, fieldArchive, failArchive,
		func() { s.list.setArchived(id, want) },
		func() { s.list.setArchived(id, prev.Archived) },
		func(ctx context.Context) error { return a.ToggleChatArchive(ctx, id, want) })
}

// setMuted mutes (for opt's duration) or unmutes a chat.
func (s *Sidebar) setMuted(id string, muted bool, opt view.MuteOption) {
	prev, ok := s.list.chat(id)
	a := s.actions()
	if !ok || a == nil {
		return
	}
	until := opt.Until(s.now())
	timed, _ := s.c.Backend.(chatMuterFor)
	if muted && opt.Duration() > 0 && timed == nil {
		return // the menu never offers this without chatMuterFor
	}
	s.runChatAction(id, fieldMute, failMute,
		func() { s.list.setMute(id, muted, until) },
		func() { s.list.setMute(id, prev.Muted, prev.MutedUntil) },
		func(ctx context.Context) error {
			if muted && opt.Duration() > 0 {
				return timed.MuteChatFor(ctx, id, opt.Duration())
			}
			return a.ToggleChatMute(ctx, id, muted)
		})
}

// runChatAction applies an optimistic change of id's field and calls the
// backend off the main thread. When the call fails the field falls back
// (see chatList.endOp) and a toast explains.
func (s *Sidebar) runChatAction(id string, f chatField, fail string, apply, restore func(), call func(context.Context) error) {
	seq := s.list.beginOp(id, f, apply, restore)
	s.refresh()
	c := s.c
	go func() {
		ctx := ctxOf(c)
		err := call(ctx)
		c.Post(func() {
			quiet := err != nil && ctx.Err() != nil // shutting down
			if s.list.endOp(id, f, seq, err != nil && !quiet) {
				s.refresh()
			}
			if err == nil || quiet {
				return
			}
			log.Printf("chat %s: %v", id, err)
			c.toast(fail)
		})
	}()
}
