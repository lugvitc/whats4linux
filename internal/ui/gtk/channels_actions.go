package gtkui

import (
	"context"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func showChannelPrivacy(h *Host) {
	showConfirm(h, confirmSpec{Title: i18n.T("Channel privacy"), Body: i18n.T("Following a channel doesn’t share your phone number with other followers. Your channel follows are separate from your personal chats."), Cancel: i18n.T("Close")}, func(bool, bool) {})
}

func (v *ChatView) addChannelControls(head *gtk.Box) {
	p := &v.channel
	h := v.c.host()
	p.bell = callsButton(iconSettingsBell, i18n.T("Mute"), "header-action", func() {
		c, open := h.OpenChat()
		a, ok := h.Backend().(chatActions)
		if !ok || !open || !isChannelID(c.ID) {
			return
		}
		p.bell.SetSensitive(false)
		runInfoCall(h, func(ctx context.Context) error { return a.ToggleChatMute(ctx, c.ID, !c.Muted) }, func(err error) {
			p.bell.SetSensitive(true)
			if err != nil {
				h.Toast(i18n.T(failMute))
				return
			}
			if v.ChatID() == c.ID {
				v.ctl.chat.Muted = !c.Muted
				v.ctl.chat.MutedUntil = time.Time{}
				v.channelMuteIcon(!c.Muted)
			}
			if t := channelTabs[h]; t != nil {
				t.muted(c.ID, !c.Muted)
			}
		})
	})
	p.status = callsButton(channelAddStatus, i18n.T("Add to status"), "header-action", func() {
		meta := v.ctl.chat.Channel
		if meta == nil || meta.Link == "" {
			h.Toast(i18n.T("Channel link unavailable. Please try again."))
			return
		}
		t := statusTabOf(h)
		if t == nil || t.publisher == nil {
			h.Toast(i18n.T("Status updates are unavailable."))
			return
		}
		if t.editor != nil {
			return
		}
		t.compose(nil)
		if t.editor != nil {
			t.editor.input.Buffer().SetText(meta.Name + "\n" + meta.Link)
		}
	})
	p.share = callsButton(iconGalleryLink, i18n.T("Share"), "header-action", func() {
		if m := v.ctl.chat.Channel; m != nil {
			showChannelLink(h, *m)
		}
	})
	for _, b := range []*gtk.Button{p.status, p.share, p.bell} {
		b.SetVisible(false)
		head.Append(b)
	}
}

func (v *ChatView) channelMuteIcon(muted bool) {
	p := &v.channel
	if p.muted == muted {
		return
	}
	p.muted = muted
	icon, label := iconSettingsBell, i18n.T("Mute")
	if muted {
		icon, label = iconHeaderMute, i18n.T("Unmute")
	}
	p.bell.SetChild(newIcon(icon, 24, ""))
	p.bell.SetTooltipText(label)
	setAccessibleLabel(p.bell, label)
}

var iconMessageSelect = iconDef{24, "M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM5 5v14h14V5ZM10.5 16.5l-4-4L8 11l2.5 2.5L16 8l1.5 1.5Z"}

func appendChannelMenu(h *Host, c model.Chat, items []chatHeaderMenuItem) []chatHeaderMenuItem {
	m := *c.Channel
	if m.CanPost {
		items = append(items, chatHeaderMenuItem{i18n.T("Channel settings"), iconSettingsGear, func() { channelSettings(h, m) }, false, nil})
	}
	items = append(items,
		chatHeaderMenuItem{i18n.T("Select updates"), iconMessageSelect, func() { h.chat.selectMessages(true) }, false, nil},
		chatHeaderMenuItem{i18n.T("Close channel"), iconSidePanelClose, func() { closeChannel(h, c.ID) }, false, nil},
		chatHeaderMenuItem{i18n.T("Report"), iconInfoReport, func() { showConfirm(h, reportNotice(infoChannel, c.Name, false), func(bool, bool) {}) }, true, nil})
	if t := channelTabs[h]; !m.CanPost && t != nil && t.browse.svc != nil && t.browse.follows(c.ID) {
		items = append(items, chatHeaderMenuItem{i18n.T("Unfollow"), iconHeaderExit, func() { t.browse.follow(m) }, false, nil})
	}
	return items
}

// Close just this timeline. ChatView.Close is for logout and drops all drafts.
func closeChannel(h *Host, id string) {
	if isChannelID(id) {
		closeConversation(h, id)
	}
}

func closeConversation(h *Host, id string) {
	v := h.chat
	if v == nil || v.ChatID() != id || id == "" {
		return
	}
	v.input.batch.close()
	if draft := v.input.text(); draft != "" {
		v.drafts[id] = draft
	}
	h.CloseSidePanel("")
	v.selectMessages(false)
	v.loadChannelDetails(model.Chat{})
	v.releaseRows()
	k := v.ctl
	k.flushRead()
	k.endJump(false)
	k.gen++
	k.restart()
	k.chat, k.isOpen = model.Chat{}, false
	k.loaded, k.hasMore = false, false
	k.msgs, k.early = nil, nil
	k.resetRead()
	k.c.setActiveChat("")
	v.setRows(nil, updReset)
	v.setLoading(false)
	v.input.clear()
	v.input.setLocked(false)
	v.input.setChat(model.Chat{})
	v.updateChannel(model.Chat{})
	for _, b := range v.banners {
		b.SetChat(model.Chat{})
	}
	if h.sidebar != nil {
		h.sidebar.list.selectUnlisted("")
		h.sidebar.refresh()
	}
	if h.u != nil {
		h.u.content.SetVisibleChildName(contentEmpty)
	}
	if t := channelTabs[h]; t != nil && t.shown {
		t.render()
		t.browse.syncFollowed()
		t.browse.welcome()
	}
}

func showChannelLink(h *Host, m model.ChannelSummary) {
	if m.Link == "" {
		h.Toast(i18n.T("Channel link unavailable. Please try again."))
		return
	}
	col := gtk.NewBox(gtk.OrientationVertical, 8)
	col.AddCSSClass("channel-link-panel")
	row := gtk.NewBox(gtk.OrientationHorizontal, 16)
	row.AddCSSClass("channel-link-card")
	row.Append(NewAvatar(h.c, m.ID, m.Name, 48).Root)
	text := gtk.NewBox(gtk.OrientationVertical, 4)
	text.Append(callsLabel(m.Name, "chat-name"))
	link := infoLabel(m.Link, "group-link")
	text.Append(link)
	row.Append(text)
	col.Append(row)
	col.Append(callsLabel(i18n.T("People with this link can view and follow your channel."), "channel-link-copy"))
	col.Append(gtk.NewSeparator(gtk.OrientationHorizontal))
	col.Append(communityShortcut(i18n.T("Send link via WhatsApp"), iconMsgForward, false, func() { shareChannelLink(h, m) }))
	col.Append(communityShortcut(i18n.T("Copy link"), iconMsgCopy, false, func() { link.Clipboard().SetText(m.Link); h.Toast(i18n.T("Link copied")) }))
	qr := gtk.NewImage()
	qr.SetPixelSize(224)
	qr.SetHAlign(gtk.AlignCenter)
	qr.SetVisible(false)
	setAccessibleLabel(qr, i18n.T("QR code"))
	iconQR := iconDef{24, "M3 3h8v8H3ZM5 5v4h4V5ZM13 3h8v8h-8ZM15 5v4h4V5ZM3 13h8v8H3ZM5 15v4h4v-4ZM13 13h3v3h-3ZM18 13h3v3h-3ZM16 16h2v2h-2ZM13 18h3v3h-3ZM18 18h3v3h-3Z"}
	col.Append(communityShortcut(i18n.T("QR code"), iconQR, false, func() {
		if qr.Visible() {
			qr.SetVisible(false)
			return
		}
		data, err := qrPNG(m.Link, 224)
		if err == nil {
			if tex, err := gdk.NewTextureFromBytes(glib.NewBytes(data)); err == nil {
				qr.SetFromPaintable(tex)
				qr.SetVisible(true)
				return
			}
		}
		h.Toast(i18n.T("Couldn’t create QR code"))
	}))
	col.Append(qr)
	h.OpenSidePanel(SidePanel{ID: "channel-link", Title: i18n.T("Channel link"), Body: col})
}

func saveChannelEdit(h *Host, m model.ChannelSummary, edit model.ChannelEdit, done func(bool)) {
	svc, ok := h.Backend().(model.ChannelManager)
	finish := func(success bool) {
		if done != nil {
			done(success)
		}
	}
	if !ok {
		h.Toast(i18n.T("Channel editing is unavailable."))
		finish(false)
		return
	}
	runInfoCall(h, func(ctx context.Context) error { return svc.UpdateChannel(ctx, m.ID, edit) }, func(err error) {
		if err != nil {
			h.Toast(i18n.T("Couldn’t update this channel. Please try again."))
			finish(false)
			return
		}
		if cur, open := h.OpenChat(); open && cur.ID == m.ID && cur.Channel != nil {
			next := *cur.Channel
			if edit.Description != nil {
				next.Description = *edit.Description
			}
			if edit.Name != nil {
				next.Name = *edit.Name
			}
			if edit.Reactions != "" {
				next.Reactions = edit.Reactions
			}
			if edit.Photo != nil {
				next.HasPhoto = true
				h.chat.avatar.Reload()
			}
			h.chat.applyChannelDetails(next)
		}
		finish(true)
	})
}

func editChannelText(h *Host, m model.ChannelSummary, name bool) {
	title, value, limit := i18n.T("Channel description"), m.Description, 2048
	if name {
		title, value, limit = i18n.T("Channel name"), m.Name, 100
	}
	card := channelDialogCard(440)
	card.Append(callsLabel(title, "channel-dialog-title"))
	field := gtk.NewTextView()
	field.SetWrapMode(gtk.WrapWordChar)
	field.SetAcceptsTab(false)
	field.AddCSSClass("group-description")
	field.Buffer().SetText(value)
	scroll := channelScroller(field)
	scroll.SetMinContentHeight(108)
	card.Append(scroll)
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.SetHAlign(gtk.AlignEnd)
	const id = "channel-edit"
	cancel := channelPill(i18n.T("Cancel"), func() { h.ClosePage(id) })
	row.Append(cancel)
	save := gtk.NewButtonWithLabel(i18n.T("Save"))
	save.AddCSSClass("tab-action")
	row.Append(save)
	card.Append(row)
	get := func() string {
		b := field.Buffer()
		return strings.TrimSpace(b.Text(b.StartIter(), b.EndIter(), false))
	}
	save.SetSensitive(false)
	field.Buffer().ConnectChanged(func() {
		text := get()
		save.SetSensitive(field.Buffer().CharCount() <= limit && (!name || text != "") && text != value)
	})
	alive := true
	save.ConnectClicked(func() {
		card.SetSensitive(false)
		text := get()
		edit := model.ChannelEdit{Description: &text}
		if name {
			edit = model.ChannelEdit{Name: &text}
		}
		saveChannelEdit(h, m, edit, func(ok bool) {
			if !alive {
				return
			}
			card.SetSensitive(true)
			if ok {
				h.ClosePage(id)
			}
		})
	})
	h.ShowPage(FullPage{ID: id, Body: newDialogBackdrop(card, func() { h.ClosePage(id) }), Fade: true, OnClose: func() { alive = false }})
	field.GrabFocus()
}

func channelSettings(h *Host, m model.ChannelSummary) {
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.AddCSSClass("channel-link-panel")
	heading := callsLabel(i18n.T("Which reactions can followers send"), "channel-setting-label")
	col.Append(heading)
	var group *gtk.CheckButton
	radios := map[string]*gtk.CheckButton{}
	for _, choice := range []struct{ key, label string }{{"all", i18n.T("Any emoji")}, {"basic", i18n.T("Default only") + " (👍 ❤️ 😂 😮 😢 🙏)"}, {"none", i18n.T("None")}} {
		row := gtk.NewButton()
		row.AddCSSClass("channel-setting")
		r := gtk.NewCheckButtonWithLabel(choice.label)
		if group == nil {
			group = r
		} else {
			r.SetGroup(group)
		}
		radios[choice.key] = r
		r.SetActive(m.Reactions == choice.key)
		r.SetCanTarget(false)
		r.SetFocusable(false)
		r.AddCSSClass("region-radio")
		row.SetChild(r)
		setAccessibleLabel(row, choice.label)
		row.ConnectClicked(func() {
			if choice.key == m.Reactions {
				return
			}
			col.SetSensitive(false)
			saveChannelEdit(h, m, model.ChannelEdit{Reactions: choice.key}, func(ok bool) {
				col.SetSensitive(true)
				if ok {
					m.Reactions = choice.key
					radios[choice.key].SetActive(true)
				}
			})
		})
		col.Append(row)
	}
	h.OpenSidePanel(SidePanel{ID: "channel-settings", Title: i18n.T("Channel settings"), Body: col})
}
