package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type channelPreview struct {
	verified             *gtk.DrawingArea
	follow               *gtk.Button
	notice               *gtk.Box
	followers, dismissed string
}

func (v *ChatView) channelTitle() *gtk.Box {
	title := gtk.NewBox(gtk.OrientationHorizontal, 4)
	title.Append(v.name)
	p := &v.channel
	p.verified = newIcon(channelVerified, 14, "channel-verified")
	setAccessibleLabel(p.verified, i18n.T("Verified"))
	p.verified.SetVisible(false)
	title.Append(p.verified)
	p.follow = gtk.NewButtonWithLabel(i18n.T("Follow"))
	p.follow.AddCSSClass("channel-header-follow")
	p.follow.SetVAlign(gtk.AlignCenter)
	p.follow.SetCursorFromName("pointer")
	p.follow.SetVisible(false)
	p.follow.ConnectClicked(func() {
		h := v.c.host()
		t := channelTabs[h]
		c, ok := h.OpenChat()
		if ok && t != nil && t.browse.svc != nil && c.Channel != nil && !t.browse.follows(c.ID) {
			t.browse.follow(*c.Channel)
		}
	})
	return title
}

func (v *ChatView) channelNotice() *gtk.Box {
	bar := gtk.NewBox(gtk.OrientationHorizontal, 0)
	bar.AddCSSClass("channel-privacy")
	bar.SetVisible(false)
	line := gtk.NewBox(gtk.OrientationHorizontal, 0)
	line.SetHAlign(gtk.AlignCenter)
	line.SetHExpand(true)
	label := callsLabel(i18n.T("This channel has added privacy for your profile and phone number."), "channel-privacy-copy")
	label.SetNaturalWrapMode(gtk.NaturalWrapNone)
	label.SetJustify(gtk.JustifyCenter)
	line.Append(label)
	more := gtk.NewButtonWithLabel(i18n.T("Learn more"))
	more.AddCSSClass("channel-link")
	more.ConnectClicked(func() {
		showConfirm(v.c.host(), confirmSpec{Title: i18n.T("Channel privacy"), Body: i18n.T("Following a channel doesn’t share your phone number with other followers. Your channel follows are separate from your personal chats."), Cancel: i18n.T("Close")}, func(bool, bool) {})
	})
	line.Append(more)
	bar.Append(line)
	bar.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", func() {
		v.channel.dismissed = v.ChatID()
		bar.SetVisible(false)
	}))
	v.channel.notice = bar
	return bar
}

// Keep the preview open while follow state and metadata arrive independently.
func (v *ChatView) updateChannel(chat model.Chat) {
	p := &v.channel
	isChannel := chat.Kind == model.ChatNewsletter || isChannelID(chat.ID)
	t := channelTabs[v.c.host()]
	var following, busy, canFollow bool
	if isChannel && t != nil {
		following = t.browse.follows(chat.ID)
		if listed := t.known(chat); listed.Channel != nil {
			chat.Channel = listed.Channel
		}
		busy = t.browse.busy[chat.ID]
		canFollow = t.loaded && t.browse.svc != nil && !following
	}
	p.followers = ""
	meta := chat.Channel
	if isChannel && meta != nil {
		v.ctl.chat.Channel = meta
		p.followers = channelFollowerCount(meta.Followers, accountRegion(v.c.host().SelfJID()))
	}
	readOnly := isChannel && (meta == nil || !meta.CanPost)
	p.verified.SetVisible(isChannel && meta != nil && meta.Verified)
	p.follow.SetVisible(canFollow && meta != nil && readOnly)
	p.follow.SetSensitive(!busy)
	p.notice.SetVisible(readOnly && p.dismissed != chat.ID)
	v.input.root.SetVisible(!readOnly)
	if isChannel {
		v.input.setLocked(readOnly)
	}
}
