package gtkui

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	menuTheme = iconDef{24, "M12 2a10 10 0 1 0 0 20h2a3 3 0 0 0 3-3c0-2-2-2-2-3a1 1 0 0 1 1-1h2c3 0 4-2 4-4 0-5-5-9-10-9Zm0 2c4 0 8 3 8 7q0 2-2 2h-2a3 3 0 0 0-3 3c0 2 2 2 2 3a1 1 0 0 1-1 1h-2a8 8 0 1 1 0-16ZM6 10a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3Zm4-4a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3Zm5 0a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3Z"}
	menuHeart = iconDef{24, "M12 22 3 13C-4 6 5-2 12 5c7-7 16 1 9 8Zm0-3 7.5-7.5C24 7 18 1 13 7l-1 1-1-1C6 1 0 7 4.5 11.5Z"}
	menuList  = iconDef{24, "M6 2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2ZM6 4v14h14V4ZM1 7h2v14h14v2H1ZM8 7h10v2H8ZM8 11h7v2H8Z"}
)

type chatAppearance interface {
	ChatTheme(string) string
	SetChatTheme(context.Context, string, string) error
}

type chatLists interface {
	ChatFolders() model.ChatFolders
	SetChatFavorite(context.Context, string, bool) error
	SetChatList(context.Context, string, string, bool) error
}

func (v *ChatView) applyChatTheme(id string) {
	if themes, ok := v.c.host().Backend().(chatAppearance); ok {
		active := themes.ChatTheme(id)
		for _, name := range []string{"blue", "rose", "purple", "teal"} {
			setClass(gtk.BaseWidget(v.Root), "conversation-"+name, active == name)
		}
	}
}

func phoneOnly(h *Host, title, body string) {
	showConfirm(h, confirmSpec{Title: title, Body: body, Cancel: i18n.T("OK")}, nil)
}

func conversationMenu(h *Host, c model.Chat) []chatHeaderMenuItem {
	items := []chatHeaderMenuItem{{label: i18n.T("Lock chat"), icon: iconSettingsLock, run: func() {
		phoneOnly(h, i18n.T("Lock chat"), i18n.T("Manage Chat lock in the chat info on your phone. This desktop app cannot hide or lock the local conversation."))
	}}}
	if svc, ok := h.Backend().(chatAppearance); ok {
		theme := chatHeaderMenuItem{label: i18n.T("Chat theme"), icon: menuTheme}
		current := svc.ChatTheme(c.ID)
		for _, t := range []struct{ key, name string }{{"", i18n.T("Default")}, {"blue", i18n.T("Blue")}, {"rose", i18n.T("Rose")}, {"purple", i18n.T("Purple")}, {"teal", i18n.T("Teal")}} {
			icon := menuTheme
			if current == t.key {
				icon = iconMessageSelect
			}
			theme.children = append(theme.children, chatHeaderMenuItem{label: t.name, icon: icon, run: func() {
				runInfoCall(h, func(ctx context.Context) error { return svc.SetChatTheme(ctx, c.ID, t.key) }, func(err error) {
					if err != nil {
						h.Toast(i18n.T("Couldn’t save chat theme"))
					} else if h.chat.ChatID() == c.ID {
						h.chat.applyChatTheme(c.ID)
					}
				})
			}})
		}
		items = append(items, theme)
	}
	if svc, ok := h.Backend().(chatLists); ok {
		lists := svc.ChatFolders()
		on := lists.Favorites[c.ID]
		label := i18n.T("Add to favourites")
		if on {
			label = i18n.T("Remove from favourites")
		}
		items = append(items, chatHeaderMenuItem{label: label, icon: menuHeart, run: func() {
			runInfoCall(h, func(ctx context.Context) error { return svc.SetChatFavorite(ctx, c.ID, !on) }, func(err error) {
				if err != nil {
					h.Toast(i18n.T("Couldn’t update favourites"))
				} else {
					h.Toast(i18n.T("Favourites updated on this device"))
				}
			})
		}})
		listsItem := chatHeaderMenuItem{label: i18n.T("Add to list"), icon: menuList, run: func() {
			phoneOnly(h, i18n.T("Add to list"), i18n.T("Create a custom list on your phone first. Synced lists will appear here."))
		}}
		for _, list := range lists.Custom {
			checked := list.Chats[c.ID]
			icon := menuList
			if checked {
				icon = iconMessageSelect
			}
			listsItem.children = append(listsItem.children, chatHeaderMenuItem{label: list.Name, icon: icon, run: func() {
				runInfoCall(h, func(ctx context.Context) error { return svc.SetChatList(ctx, c.ID, list.ID, !checked) }, func(err error) {
					if err != nil {
						h.Toast(i18n.T("Couldn’t update the list"))
					} else if checked {
						h.Toast(i18n.Tf("Removed from %s", list.Name))
					} else {
						h.Toast(i18n.Tf("Added to %s", list.Name))
					}
				})
			}})
		}
		items = append(items, listsItem)
	}
	if svc, ok := h.Backend().(localHistory); ok {
		items = append(items, chatHeaderMenuItem{label: i18n.T("Export chat"), icon: iconMediaDownload, run: func() { exportConversation(h, svc, c) }})
	}
	return append(items, chatHeaderMenuItem{label: i18n.T("Close chat"), icon: iconSidePanelClose, run: func() { closeConversation(h, c.ID) }})
}
