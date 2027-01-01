package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// voiceChatBar is the strip under the header of a group's chat while a voice
// chat runs in it that we are not in. Main thread only.
type voiceChatBar struct {
	ctl  *callCtl
	root *gtk.Box
	text *gtk.Label
	join *gtk.Button
	chat string // the open chat ("" = none)
}

func newVoiceChatBar(h *Host) ChatBanner {
	b := &voiceChatBar{ctl: callCtlOf(h)}
	b.text = gtk.NewLabel("")
	b.text.AddCSSClass("voice-bar-text")
	b.text.SetXAlign(0)
	b.text.SetHExpand(true)
	b.text.SetEllipsize(pango.EllipsizeEnd)

	b.join = gtk.NewButton()
	b.join.AddCSSClass("voice-join")
	b.join.SetVAlign(gtk.AlignCenter)
	b.join.SetFocusOnClick(false)
	setAccessibleLabel(b.join, i18n.T("Join the voice chat"))
	b.join.ConnectClicked(func() { b.ctl.joinVoiceChat(b.ctl.voice.open[b.chat].CallID) })

	b.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	b.root.AddCSSClass("voice-bar")
	b.root.Append(newIcon(iconVoiceChat, 18, "voice-bar-icon"))
	b.root.Append(b.text)
	b.root.Append(b.join)
	b.root.SetVisible(false)
	b.ctl.voice.bars = append(b.ctl.voice.bars, b)
	return b
}

func (b *voiceChatBar) Root() gtk.Widgetter { return b.root }

func (b *voiceChatBar) SetChat(chat model.Chat) {
	b.chat = chat.ID
	b.render()
}

func (b *voiceChatBar) render() {
	n, runs := b.ctl.voice.open[b.chat]
	if !runs || b.ctl.inVoiceChat(n.CallID) {
		b.root.SetVisible(false)
		return
	}
	text := i18n.T("Voice chat in progress")
	if n.Caller != "" {
		text = i18n.Tf("Voice chat started by %s", n.Caller)
	}
	b.text.SetText(text)
	b.text.SetTooltipText(text)
	asking := b.ctl.voice.asking == n.CallID
	b.join.SetSensitive(!asking)
	if asking {
		b.join.SetLabel(i18n.T("Joining…"))
	} else {
		b.join.SetLabel(i18n.T("Join"))
	}
	b.root.SetVisible(true)
}
