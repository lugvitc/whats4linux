package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Chat header actions and banners (React ChatHeader.tsx: call and info
// buttons, title click opens ChatInfo; ChatDetail.tsx: the pinned
// message banner under the header).

// HeaderAction registers a chat header button (registerHeaderAction).
type HeaderAction struct {
	ID       string // "call" and "info" replace the built-in decorative icons
	Order    int    // built-ins: call 10, info 20
	Icon     iconDef
	Tooltip  string
	Visible  func(h *Host, chat model.Chat) bool // nil = always
	Activate func(h *Host, chat model.Chat)
}

// ChatBanner is a strip between the header and the history-sync row.
type ChatBanner interface {
	Root() gtk.Widgetter
	SetChat(chat model.Chat) // chat.ID == "" when the chat view closes
}

// ChatBannerSpec registers a chat banner (registerChatBanner).
type ChatBannerSpec struct {
	ID    string
	Order int
	New   func(h *Host) ChatBanner // shown between the header and the history-sync row
}

// Built-in header icons (ChatHeader.tsx), decorative until replaced.
const (
	headerCall = "call"
	headerInfo = "info"
)

// headerEntry is one icon or button of the header, in order.
type headerEntry struct {
	id      string
	order   int
	builtin bool // decorative icon, no action registered
	action  HeaderAction
	widget  gtk.Widgetter
}

// headerEntries merges the built-ins with the registered actions: an
// action with a built-in's ID replaces it; the rest are added in
// (Order, ID) order.
func headerEntries(actions []HeaderAction) []headerEntry {
	out := []headerEntry{{id: headerCall, order: 10, builtin: true}, {id: headerInfo, order: 20, builtin: true}}
	for _, a := range actions {
		e := headerEntry{id: a.ID, order: a.Order, action: a}
		replaced := false
		for i := range out {
			if out[i].builtin && out[i].id == a.ID {
				out[i] = e
				replaced = true
			}
		}
		if !replaced {
			out = append(out, e)
		}
	}
	return sortedEntries(out)
}

// sortedEntries orders entries by (order, id), stable.
func sortedEntries(es []headerEntry) []headerEntry {
	for i := 1; i < len(es); i++ {
		for j := i; j > 0 && (es[j].order < es[j-1].order || es[j].order == es[j-1].order && es[j].id < es[j-1].id); j-- {
			es[j], es[j-1] = es[j-1], es[j]
		}
	}
	return es
}

// chatHeaderIconSize is the icon size of every chat header entry: with
// the same margins (.header-icon) the buttons are equal and share one
// centre line. (ChatHeader.tsx drew the last one at 20 px with half the
// margin: a smaller button next to the others.)
const chatHeaderIconSize = 22

// newHeaderActionButton is a registered header action's button.
func newHeaderActionButton(h *Host, a HeaderAction, chat func() model.Chat) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("header-action")
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(i18n.T(a.Tooltip))
	setAccessibleLabel(b, i18n.T(a.Tooltip)) // icon-only: name it for screen readers
	b.SetChild(newIcon(a.Icon, chatHeaderIconSize, "header-icon"))
	b.ConnectClicked(func() { safeCall("header action "+a.ID, func() { a.Activate(h, chat()) }) })
	return b
}
