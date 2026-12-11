package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/native/model"
)

// ChatView shows the open conversation. Placeholder until Task 6 replaces it.
type ChatView struct {
	Root gtk.Widgetter

	c     *Context
	label *gtk.Label
	chat  model.Chat
}

// NewChatView creates the conversation pane.
func NewChatView(c *Context) *ChatView {
	l := gtk.NewLabel("")
	l.AddCSSClass("placeholder")
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("chat-view")
	l.SetVExpand(true)
	box.Append(l)
	return &ChatView{Root: box, c: c, label: l}
}

// Open shows chat.
func (v *ChatView) Open(chat model.Chat) {
	v.chat = chat
	v.label.SetText(chat.Name)
}

// Apply handles NewMessage and MessageStatus events for the open chat.
func (v *ChatView) Apply(ev model.Event) {}

// ChatID is the open chat's ID, or "".
func (v *ChatView) ChatID() string { return v.chat.ID }
