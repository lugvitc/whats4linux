package gtkui

import (
	"context"
	"image"
	"math"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Menu row paths from the supplied WhatsApp SVGs.
var (
	iconHeaderInfo   = iconDef{24, "M12 17c.28 0 .52-.1.71-.29.2-.19.29-.43.29-.71v-4c0-.28-.1-.52-.29-.71A.97.97 0 0 0 12 11c-.28 0-.52.1-.71.29A.94.94 0 0 0 11 12v4c0 .28.1.52.29.71.19.2.43.29.71.29Zm0-8c.28 0 .52-.1.71-.29.2-.19.29-.43.29-.71 0-.28-.1-.52-.29-.71A.97.97 0 0 0 12 7c-.28 0-.52.1-.71.29A.94.94 0 0 0 11 8c0 .28.1.52.29.71.19.2.43.29.71.29Zm0 13a10.1 10.1 0 0 1-9.21-6.1A9.74 9.74 0 0 1 2 12a10.1 10.1 0 0 1 6.1-9.21A9.74 9.74 0 0 1 12 2a10.1 10.1 0 0 1 9.21 6.1c.53 1.22.79 2.52.79 3.9s-.26 2.68-.79 3.9a10.1 10.1 0 0 1-5.31 5.31A9.74 9.74 0 0 1 12 22Zm0-2c2.23 0 4.13-.77 5.68-2.32A7.72 7.72 0 0 0 20 12a7.7 7.7 0 0 0-2.32-5.67A7.72 7.72 0 0 0 12 4a7.7 7.7 0 0 0-5.67 2.33A7.72 7.72 0 0 0 4 12c0 2.23.78 4.13 2.33 5.68A7.72 7.72 0 0 0 12 20Z"}
	iconHeaderSearch = iconDef{24, "M9.5 16a6.27 6.27 0 0 1-4.61-1.89A6.27 6.27 0 0 1 3 9.5c0-1.82.63-3.35 1.89-4.61A6.27 6.27 0 0 1 9.5 3c1.82 0 3.35.63 4.61 1.89A6.27 6.27 0 0 1 16 9.5a6.1 6.1 0 0 1-1.3 3.8l5.6 5.6c.18.18.27.42.27.7 0 .28-.09.52-.27.7a.95.95 0 0 1-.7.27.95.95 0 0 1-.7-.27l-5.6-5.6A5.96 5.96 0 0 1 9.5 16Zm0-2c1.25 0 2.31-.44 3.19-1.31A4.34 4.34 0 0 0 14 9.5c0-1.25-.44-2.31-1.31-3.19A4.34 4.34 0 0 0 9.5 5c-1.25 0-2.31.44-3.19 1.31A4.34 4.34 0 0 0 5 9.5c0 1.25.44 2.31 1.31 3.19A4.34 4.34 0 0 0 9.5 14Z"}
	iconHeaderMute   = iconDef{24, "M16.15 19H5a.97.97 0 0 1-.71-.29A.97.97 0 0 1 4 18c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h1v-7a6.3 6.3 0 0 1 .85-3.15l1.5 1.5A4.2 4.2 0 0 0 8 10v7h6.2L2.1 4.9a.95.95 0 0 1-.27-.7c0-.28.09-.52.27-.7a.95.95 0 0 1 .7-.27c.28 0 .52.09.7.27l17 17a1 1 0 0 1 0 1.4.95.95 0 0 1-.7.28.95.95 0 0 1-.7-.28L16.15 19ZM13.5 4.2a5.77 5.77 0 0 1 3.25 2.11A5.86 5.86 0 0 1 18 10v2.75c0 .33-.1.58-.31.75a1.05 1.05 0 0 1-1.38-.01.98.98 0 0 1-.31-.77V10c0-1.1-.4-2.04-1.18-2.83a3.85 3.85 0 0 0-3.67-1.07c-.3.07-.57.15-.8.25-.28.12-.56.14-.84.08a1 1 0 0 1-.63-.48.96.96 0 0 1-.14-.69.72.72 0 0 1 .39-.54c.21-.11.44-.21.67-.3l.7-.22v-.7c0-.42.15-.77.44-1.06.29-.3.64-.44 1.06-.44.42 0 .77.15 1.06.44.3.29.44.64.44 1.06v.7ZM12 22c-.5 0-.95-.14-1.34-.41a1.3 1.3 0 0 1-.59-1.11c0-.14.06-.25.17-.34a.5.5 0 0 1 .36-.14h2.8c.13 0 .25.05.36.14.11.09.17.2.17.34 0 .46-.2.83-.6 1.1A2.2 2.2 0 0 1 12 22Z"}
	iconHeaderTimer  = iconDef{24, "M12 2a10 10 0 1 0 .16 20 1.11 1.11 0 1 0-.03-2.22A7.8 7.8 0 0 1 4.23 12a7.78 7.78 0 0 1 7.9-7.78A1.11 1.11 0 1 0 12.16 2H12Zm4.86 1.26a1.11 1.11 0 1 0-1.08 1.94l.22.13a1.11 1.11 0 1 0 1.14-1.9l-.28-.17Zm2.19 3.22a1.11 1.11 0 0 1 1.53.38l.16.28a1.11 1.11 0 0 1-1.94 1.08 7.86 7.86 0 0 0-.13-.22c-.31-.52-.14-1.2.38-1.52ZM22 11.84a1.11 1.11 0 1 0-2.22.03 7.8 7.8 0 0 1 0 .26 1.11 1.11 0 0 0 2.22.03 9.93 9.93 0 0 0 0-.32Zm-1.69 3.51c.54.3.73.97.43 1.5l-.16.3a1.11 1.11 0 1 1-1.9-1.15l.12-.22c.3-.54.98-.73 1.51-.43Zm-3.17 5.23a1.11 1.11 0 1 0-1.14-1.9l-.22.12a1.11 1.11 0 0 0 1.08 1.94l.28-.16ZM16.78 7.62a.64.64 0 0 0-.84-.06l-4.6 3.46a1.33 1.33 0 0 0-.15 2.01l.18.18c.58.58 1.53.51 2.01-.14l3.46-4.61a.64.64 0 0 0-.06-.84Z"}
	iconHeaderExit   = iconDef{24, "M5 21c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41V5c0-.55.2-1.02.59-1.41C3.98 3.19 4.45 3 5 3h6c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 11 5H5v14h6c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 11 21H5Zm12.18-8H10a.97.97 0 0 1-.71-.29A.97.97 0 0 1 9 12c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h7.18L15.3 9.12a1 1 0 0 1 .7-1.69c.28 0 .52.1.73.3l3.57 3.57a.96.96 0 0 1 0 1.4l-3.57 3.57c-.2.2-.44.3-.72.3a1.08 1.08 0 0 1-.71-.32.97.97 0 0 1-.26-.71c0-.28.1-.5.29-.69L17.18 13Z"}
)

type chatHeaderMenuItem struct {
	label       string
	icon        iconDef
	run         func()
	breakBefore bool
	children    []chatHeaderMenuItem
}

func chatHeaderMenuItems(h *Host, chat model.Chat) []chatHeaderMenuItem {
	items := make([]chatHeaderMenuItem, 0, 7)
	add := func(label string, icon iconDef, run func()) {
		items = append(items, chatHeaderMenuItem{label: label, icon: icon, run: run})
	}
	kind, hasInfo := infoKindOf(chat)
	channel := hasInfo && kind == infoChannel
	onChat := !channel && selectableChat(chat) && h.chat != nil
	if _, ok := h.Backend().(model.GroupManager); ok && onChat && chat.Kind == model.ChatGroup && !chat.IsDefaultSub && !chat.IsParent {
		add(i18n.T("Add member"), iconCallPerson, func() {
			if p := openChatInfo(h, chat); p != nil {
				p.addRequested = true
				p.showRequestedMembers()
			}
		})
	}
	if hasInfo {
		label := i18n.T("Contact info")
		switch {
		case channel:
			label = i18n.T("Channel info")
		case chat.Kind == model.ChatGroup:
			label = i18n.T("Group info")
			if chat.IsDefaultSub {
				label = i18n.T("Announcements info")
			}
		}
		add(label, iconHeaderInfo, func() { toggleChatInfo(h, chat) })
	}
	if messageSearchVisible(chat) {
		add(i18n.T("Search"), iconHeaderSearch, func() { toggleMessageSearch(h, chat) })
	}
	if channel && chat.Channel != nil {
		return appendChannelMenu(h, chat, items)
	}
	if onChat {
		add(i18n.T("Select messages"), iconMessageSelect, func() {
			if h.chat.ChatID() == chat.ID {
				h.chat.selectMessages(true)
			}
		})
	}
	if a, ok := h.Backend().(chatActions); ok {
		muted := view.IsMuted(chat, time.Now())
		label, icon := i18n.T("Mute notifications"), iconHeaderMute
		if muted {
			label, icon = i18n.T("Unmute notifications"), iconInfoMute
		}
		add(label, icon, func() {
			runInfoCall(h, func(ctx context.Context) error { return a.ToggleChatMute(ctx, chat.ID, !muted) }, func(err error) {
				if err != nil {
					h.Toast(i18n.T(failMute))
				}
			})
		})
		if _, ok := h.Backend().(model.TimedMuter); ok && onChat && !muted && h.sidebar != nil {
			for _, opt := range view.MuteOptions() {
				i := len(items) - 1
				items[i].children = append(items[i].children, chatHeaderMenuItem{label: opt.Label(), icon: iconHeaderTimer, run: func() { h.sidebar.setMuted(chat.ID, true, opt) }})
			}
		}
	}
	if _, ok := h.Backend().(model.DisappearingSetter); ok && hasDisappearingTimer(chat) {
		add(i18n.T("Disappearing messages"), iconHeaderTimer, func() {
			if p := openChatInfo(h, chat); p != nil {
				p.timerRequested = true
				p.showRequestedTimer()
			}
		})
	}
	if onChat {
		items = append(items, conversationMenu(h, chat)...)
	}
	cut := len(items)
	if _, ok := h.Backend().(localHistory); ok && onChat {
		add(i18n.T("Clear chat"), iconMsgDelete, func() { clearConversation(h, chat) })
	}
	switch {
	case channel:
		if t := channelTabs[h]; t != nil && t.browse.svc != nil && t.browse.follows(chat.ID) {
			item := model.ChannelSummary{ID: chat.ID, Name: chat.Name}
			if listed := t.known(chat); listed.Channel != nil {
				item = *listed.Channel
			}
			if !item.CanPost {
				add(i18n.T("Unfollow channel"), iconHeaderExit, func() { t.browse.follow(item) })
			}
		}
	case chat.Kind == model.ChatDirect:
		add(i18n.T("Report"), iconInfoReport, func() { showConfirm(h, reportNotice(infoContact, chat.Name, false), func(bool, bool) {}) })
		if _, ok := h.Backend().(model.Blocker); ok {
			blocked := infoStateOf(h).blocked[chat.ID]
			label := i18n.T("Block")
			if blocked {
				label = i18n.T("Unblock")
			}
			add(label, iconInfoBlock, func() {
				showConfirm(h, blockConfirm(chat.Name, blocked), func(ok, _ bool) {
					if ok {
						setChatBlocked(h, chat.ID, chat.Name, !blocked)
					}
				})
			})
		}
	case chat.Kind == model.ChatGroup:
		if _, ok := h.Backend().(model.GroupService); ok {
			if chat.IsDefaultSub && chat.ParentJID != "" {
				add(i18n.T("Exit community"), iconHeaderExit, func() {
					showConfirm(h, confirmSpec{Title: i18n.T("Exit community"), Body: i18n.Tf("Exit %s and its linked groups?", chat.ParentName), Confirm: i18n.T("Exit"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
						if ok {
							leaveGroup(h, chat.ParentJID)
						}
					})
				})
			} else {
				add(i18n.T("Exit group"), iconHeaderExit, func() {
					showConfirm(h, exitConfirm(chat.Name), func(ok, _ bool) {
						if ok {
							leaveGroup(h, chat.ID)
						}
					})
				})
			}
		}
	}
	if len(items) > cut {
		items[cut].breakBefore = true
	}
	return items
}

func (v *ChatView) ensureHeaderMenu() *gtk.Popover {
	if v.headerMenu != nil {
		return v.headerMenu
	}
	for _, e := range v.header {
		if e.id == headerInfo {
			v.headerMenu = guardPopover(gtk.NewPopover())
			v.headerMenu.AddCSSClass("chat-menu")
			v.headerMenu.AddCSSClass("header-chat-menu")
			v.headerMenu.SetHasArrow(false)
			v.headerMenu.SetPosition(gtk.PosBottom)
			v.headerMenu.SetHAlign(gtk.AlignEnd)
			v.headerMenu.SetParent(e.widget)
			repeatEntrance(v.headerMenu)
			break
		}
	}
	return v.headerMenu
}

func toggleChatHeaderMenu(h *Host, chat model.Chat) {
	if h == nil || h.chat == nil {
		return
	}
	v := h.chat
	if v.headerMenu != nil && v.headerMenu.IsVisible() {
		v.headerMenu.Popdown()
		return
	}
	p := v.ensureHeaderMenu()
	if p == nil {
		return
	}
	p.SetPosition(gtk.PosBottom)
	p.SetHAlign(gtk.AlignEnd)
	p.SetPointingTo(nil)
	v.showHeaderItems(h, chat, chatHeaderMenuItems(h, chat))
	showPopover(p)
}

func (v *ChatView) openHeaderMenuAt(x, y float64) bool {
	h := v.c.host()
	if h == nil {
		return false
	}
	chat, ok := h.OpenChat()
	if !ok || !hasChatInfo(chat) {
		return false
	}
	items := chatHeaderMenuItems(h, chat)
	if len(items) == 0 {
		return false
	}
	p := v.ensureHeaderMenu()
	if p == nil {
		return false
	}
	if p.IsVisible() {
		p.Popdown()
	}
	v.showHeaderItems(h, chat, items)
	parent := p.Parent()
	px, py, ok := pointIn(v.rootBox, parent, x, y)
	area, areaOK := rectIn(v.rootBox, parent)
	if ok && areaOK {
		popoverAt(p, menuAtPointer(image.Pt(int(math.Round(px)), int(math.Round(py))), popoverSize(p), area))
	} else {
		p.SetPosition(gtk.PosBottom)
		p.SetHAlign(gtk.AlignEnd)
		p.SetPointingTo(nil)
	}
	showPopover(p)
	return true
}

func inBubble(root gtk.Widgetter, x, y float64) bool {
	top := coreglib.InternObject(gtk.BaseWidget(root)).Native()
	for w := gtk.BaseWidget(root).Pick(x, y, gtk.PickDefault); w != nil; w = gtk.BaseWidget(w).Parent() {
		bw := gtk.BaseWidget(w)
		if coreglib.InternObject(bw).Native() == top {
			return false
		}
		if bw.HasCSSClass("bubble") || bw.HasCSSClass("bubble-wrap") {
			return true
		}
	}
	return false
}

func (v *ChatView) showHeaderItems(h *Host, chat model.Chat, items []chatHeaderMenuItem) {
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, item := range items {
		if item.breakBefore {
			sep := gtk.NewSeparator(gtk.OrientationHorizontal)
			box.Append(sep)
		}
		btn := gtk.NewButton()
		btn.AddCSSClass("flat")
		btn.AddCSSClass("msg-action")
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.Append(newIcon(item.icon, 18, "msg-action-icon"))
		label := gtk.NewLabel(item.label)
		label.SetXAlign(0)
		label.SetHExpand(true)
		label.SetEllipsize(pango.EllipsizeEnd)
		label.SetMaxWidthChars(28)
		row.Append(label)
		if len(item.children) > 0 {
			row.Append(newIcon(iconLightboxNext, 14, ""))
		}
		btn.SetChild(row)
		btn.ConnectClicked(func() {
			if len(item.children) > 0 {
				back := chatHeaderMenuItem{label: item.label, icon: iconGoBack, run: func() { v.showHeaderItems(h, chat, items) }}
				v.showHeaderItems(h, chat, append([]chatHeaderMenuItem{back}, item.children...))
				return
			}
			if item.icon == iconGoBack {
				item.run()
				return
			}
			v.headerMenu.Popdown()
			if current, ok := h.OpenChat(); ok && current.ID == chat.ID {
				item.run()
			}
		})
		box.Append(btn)
	}
	height := max(130, h.Window().Height()-97)
	_, natural, _, _ := box.Measure(gtk.OrientationVertical, -1)
	if natural <= height {
		v.headerMenu.SetChild(box)
		return
	}
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(height)
	scroll.SetChild(box)
	v.headerMenu.SetChild(scroll)
}
