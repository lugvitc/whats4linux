package gtkui

import (
	"context"
	"html"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var channelCamera = iconDef{24, "M14 3v2H9L7 8H4v11h16v-8h2v8a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h2l2-3ZM12 9a4 4 0 1 0 0 8a4 4 0 1 0 0-8ZM12 11a2 2 0 1 1 0 4a2 2 0 1 1 0-4ZM19 1h2v2h2v2h-2v2h-2V5h-2V3h2Z"}
var channelAddStatus = iconDef{24, "M11 2v2a8 8 0 0 0-6.5 11L3 16a10 10 0 0 1 8-14ZM5 17l1.5-1a8 8 0 0 0 13.5-5h2A10 10 0 0 1 5 17ZM12 6a6 6 0 1 1 0 12a6 6 0 1 1 0-12ZM12 8a4 4 0 1 0 0 8a4 4 0 1 0 0-8ZM18 1h2v3h3v2h-3v3h-2V6h-3V4h3Z"}

// Switching channels cancels the old lookup, including a reply already on
// its way to the main loop. Never delay showing locally stored posts.
func (v *ChatView) loadChannelDetails(chat model.Chat) {
	p := &v.channel
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	if !isChannelID(chat.ID) {
		return
	}
	h := v.c.host()
	svc, ok := h.Backend().(model.ChannelManager)
	if !ok {
		return
	}
	ctx, stop := context.WithTimeout(ctxOf(v.c), 15*time.Second)
	p.stop = stop
	post := hostPost(h)
	go func() {
		detail, err := svc.ChannelDetails(ctx, chat.ID)
		post(func() {
			defer stop()
			if err == nil && ctx.Err() == nil && v.ChatID() == chat.ID && detail.ID == chat.ID {
				v.applyChannelDetails(detail)
			}
		})
	}()
}

func (v *ChatView) applyChannelDetails(meta model.ChannelSummary) {
	if v.ChatID() != meta.ID {
		return
	}
	c := &v.ctl.chat
	if old := c.Channel; old != nil && !meta.CanPost && meta.Followers == 0 {
		meta.Followers = old.Followers
	}
	c.Channel = &meta
	if meta.Name != "" && meta.Name != c.Name {
		c.Name = meta.Name
		v.Rename(*c)
	}
	if t := channelTabs[v.c.host()]; t != nil {
		for i, entry := range t.all {
			if entry.ID == meta.ID {
				t.all[i].Channel = &meta
				t.all[i].Name = c.Name
				t.render()
				break
			}
		}
	}
	v.updateChannel(*c)
	v.refreshSubtitle()
	if panel := hubOf(v.c.host()).panel; panel != nil && panel.chat.ID == meta.ID {
		panel.chat = *c
		panel.refresh()
	}
}

func (v *ChatView) channelAdvisory() *gtk.Box {
	bar := gtk.NewBox(gtk.OrientationHorizontal, 12)
	bar.AddCSSClass("channel-advisory")
	bar.SetVisible(false)
	bar.Append(newIcon(iconHeaderInfo, 22, "channel-privacy-copy"))
	label := callsLabel("", "channel-advisory-label")
	label.SetHExpand(true)
	label.SetMarkup(html.EscapeString(i18n.T("Channels in your country are required to label AI content.")) + " <a href=\"details\">" + html.EscapeString(i18n.T("See details")) + "</a>")
	label.ConnectActivateLink(func(string) bool {
		showConfirm(v.c.host(), confirmSpec{Title: i18n.T("AI content"), Body: i18n.T("Label AI-generated content when posting channel updates. Check the available labelling options in WhatsApp before publishing."), Cancel: i18n.T("Close")}, func(bool, bool) {})
		return true
	})
	bar.Append(label)
	bar.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", func() { v.channel.advisoryClosed = v.ChatID(); bar.SetVisible(false) }))
	v.channel.advisory = bar
	return bar
}

func (v *ChatView) syncChannelStart() {
	p := &v.channel
	if p.start == nil {
		return
	}
	meta := v.ctl.chat.Channel
	visible := meta != nil && meta.CanPost && v.ctl.loaded && len(v.rows) == 0 && !v.spinner.Visible()
	p.start.SetVisible(visible)
	if !visible {
		if p.startMeta.ID != "" {
			p.start.SetChild(nil)
			p.startMeta = model.ChannelSummary{}
		}
		return
	}
	if p.startMeta == *meta {
		return
	}
	p.startMeta = *meta
	p.start.SetChild(v.channelStart(*meta))
}

func channelPill(title string, run func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(title)
	b.AddCSSClass("channel-pill")
	b.SetCursorFromName("pointer")
	b.ConnectClicked(run)
	return b
}

func channelCenter(text, class string) *gtk.Label {
	label := callsLabel(text, class)
	label.SetNaturalWrapMode(gtk.NaturalWrapWord)
	label.SetJustify(gtk.JustifyCenter)
	label.SetXAlign(.5)
	label.SetHAlign(gtk.AlignCenter)
	return label
}

func (v *ChatView) channelStart(meta model.ChannelSummary) gtk.Widgetter {
	h := v.c.host()
	col := gtk.NewBox(gtk.OrientationVertical, 10)
	col.SetVAlign(gtk.AlignEnd)
	col.SetVExpand(true)
	col.AddCSSClass("channel-start")
	if !meta.CreatedAt.IsZero() {
		col.Append(channelCenter(view.Date(meta.CreatedAt.Local()), "date-pill"))
	}
	privacy := gtk.NewButton()
	privacy.AddCSSClass("channel-public")
	privacy.SetCursorFromName("pointer")
	line := channelCenter(i18n.T("This channel is public and visible to anyone, including WhatsApp. There is added privacy for your profile and phone number. Click to learn more."), "channel-public-copy")
	privacy.SetChild(line)
	privacy.ConnectClicked(func() { showChannelPrivacy(h) })
	disclosure := newWidthClamp(privacy, 386)
	disclosure.SetHAlign(gtk.AlignCenter)
	col.Append(disclosure)
	if meta.Owner {
		col.Append(channelCenter(i18n.Tf("You created this channel, “%s”.", meta.Name), "channel-created"))
	}
	card := gtk.NewBox(gtk.OrientationVertical, 12)
	card.AddCSSClass("channel-growth")
	if meta.HasPhoto {
		a := NewAvatar(v.c, meta.ID, meta.Name, 88)
		gtk.BaseWidget(a.Root).SetHAlign(gtk.AlignCenter)
		card.Append(a.Root)
	} else {
		card.Append(channelPhotoButton(h, meta, 88))
	}
	card.Append(channelCenter(i18n.Tf("Start growing “%s”", meta.Name), "channel-grow-title"))
	desc := channelCenter(i18n.T("Get started by adding an icon, description and your first update. Invite people by sharing your link."), "channel-grow-copy")
	card.Append(desc)
	actions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	actions.SetHAlign(gtk.AlignCenter)
	if meta.Description == "" {
		actions.Append(channelPill(i18n.T("Add description"), func() { editChannelText(h, meta, false) }))
	}
	actions.Append(channelPill(i18n.T("Share channel link"), func() { showChannelLink(h, meta) }))
	card.Append(actions)
	frame := newWidthClamp(card, 410)
	frame.SetHAlign(gtk.AlignCenter)
	col.Append(frame)
	return col
}

func channelPhotoButton(h *Host, meta model.ChannelSummary, size int) *gtk.Button {
	b := gtk.NewButton()
	b.SetHAlign(gtk.AlignCenter)
	b.SetSizeRequest(size, size)
	b.SetCursorFromName("pointer")
	b.AddCSSClass("channel-camera")
	b.AddCSSClass(channelColor(meta.ID))
	b.SetChild(newIcon(channelCamera, 36, ""))
	setAccessibleLabel(b, i18n.T("Add channel photo"))
	b.ConnectClicked(func() { pickChannelPhoto(h, meta, b) })
	return b
}

func pickChannelPhoto(h *Host, meta model.ChannelSummary, button *gtk.Button) {
	chooseProfilePhoto(i18n.T("Channel photo"), h, ctxOf(h.c), button, func(_ decodedImage, data []byte) {
		if cur, ok := h.OpenChat(); ok && cur.ID == meta.ID {
			showConfirm(h, confirmSpec{Title: i18n.T("Update channel photo?"), Confirm: i18n.T("Save"), Cancel: i18n.T("Cancel")}, func(ok, _ bool) {
				if ok {
					saveChannelEdit(h, meta, model.ChannelEdit{Photo: data}, nil)
				}
			})
		}
	})
}
