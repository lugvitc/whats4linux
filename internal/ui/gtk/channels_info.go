package gtkui

import (
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The header abbreviates totals, but Channel info shows every digit.
func channelProfileSubtitle(m model.ChannelSummary, region string) string {
	title := i18n.T("Channel")
	if !channelCountKnown(m) {
		return title
	}
	if m.Followers == 1 {
		return title + " · " + i18n.T("1 follower")
	}
	n := strconv.Itoa(m.Followers)
	for i := len(n) - 3; i > 0; {
		n = n[:i] + "," + n[i:]
		if region == "IN" {
			i -= 2
		} else {
			i -= 3
		}
	}
	return title + " · " + i18n.Tf("%s followers", n)
}

func (s *profileSection) channelHeader() {
	p := s.p
	s.root.AddCSSClass("channel-profile")
	hero := gtk.NewOverlay()
	hero.SetHAlign(gtk.AlignCenter)
	hero.SetChild(s.avatar.Root)
	s.photo = callsButton(iconDef{24, iconAttachPhotos}, i18n.T("Change channel photo"), "calls-green", func() {
		if m := p.chat.Channel; m != nil && m.CanPost {
			pickChannelPhoto(p.h, *m, s.photo)
		}
	})
	s.photo.SetHAlign(gtk.AlignEnd)
	s.photo.SetVAlign(gtk.AlignEnd)
	s.photo.SetVisible(false)
	hero.AddOverlay(s.photo)
	s.root.Append(hero)
	row := gtk.NewBox(gtk.OrientationHorizontal, 4)
	row.SetHAlign(gtk.AlignCenter)
	row.Append(s.name)
	s.channelVerified = newIcon(channelVerified, 18, "channel-verified")
	setAccessibleLabel(s.channelVerified, i18n.T("Verified"))
	s.channelVerified.SetVisible(false)
	row.Append(s.channelVerified)
	s.edit = callsButton(iconMsgEdit, i18n.T("Edit channel name"), "header-button", func() {
		if m := p.chat.Channel; m != nil && m.CanPost {
			editChannelText(p.h, *m, true)
		}
	})
	s.edit.SetVisible(false)
	line := gtk.NewOverlay()
	line.SetChild(row)
	s.edit.SetHAlign(gtk.AlignEnd)
	line.AddOverlay(s.edit)
	s.root.Append(line)
}

func channelShortcut(title string, icon iconDef, run func()) *gtk.Box {
	col := gtk.NewBox(gtk.OrientationVertical, 8)
	b := callsButton(icon, title, "channel-shortcut", run)
	b.SetHAlign(gtk.AlignCenter)
	col.Append(b)
	col.Append(channelCenter(title, "channel-shortcut-label"))
	return col
}

func (s *profileSection) refreshChannelProfile(m model.ChannelSummary) string {
	p := s.p
	h := p.h
	s.edit.SetVisible(m.CanPost)
	s.photo.SetVisible(m.CanPost && m.HasPhoto)
	margin := 0
	if m.CanPost {
		margin = 40
	}
	s.name.SetMarginStart(margin)
	s.name.SetMarginEnd(margin)
	s.channelVerified.SetVisible(m.Verified)
	if s.channelCamera == nil && m.CanPost {
		s.channelCamera = channelPhotoButton(h, m, 120)
		s.channelCamera.SetMarginBottom(16)
		s.root.Prepend(s.channelCamera)
	}
	if s.channelCamera != nil {
		s.channelCamera.SetVisible(m.CanPost && !m.HasPhoto)
	}
	gtk.BaseWidget(s.avatar.Root).SetVisible(!m.CanPost || m.HasPhoto)
	col := s.channelDetails
	clearChannelBox(col)
	short := gtk.NewBox(gtk.OrientationHorizontal, 12)
	short.SetHAlign(gtk.AlignCenter)
	short.AddCSSClass("channel-shortcuts")
	t := channelTabs[h]
	followable := !m.CanPost && t != nil && t.browse.svc != nil && t.loaded
	following := followable && t.browse.follows(m.ID)
	if followable {
		label, icon := i18n.T("Follow"), iconDef{24, "M11 5h2v6h6v2h-6v6h-2v-6H5v-2h6Z"}
		if following {
			label, icon = i18n.T("Following"), iconDef{24, "M4 11l5 5L20 5l1.5 1.5L9 19 2.5 12.5Z"}
		}
		short.Append(channelShortcut(label, icon, func() { t.browse.follow(m) }))
	}
	forward := channelShortcut(i18n.T("Forward"), iconMsgForward, func() { shareChannelLink(h, m) })
	forward.SetSensitive(m.Link != "")
	short.Append(forward)
	copyLink := channelShortcut(i18n.T("Copy link"), iconGalleryLink, func() {
		col.Clipboard().SetText(m.Link)
		h.Toast(i18n.T("Link copied"))
	})
	copyLink.SetSensitive(m.Link != "")
	short.Append(copyLink)
	if messageSearchVisible(p.chat) {
		short.Append(channelShortcut(i18n.T("Search"), iconHeaderSearch, func() { toggleMessageSearch(h, p.chat) }))
	}
	col.Append(short)
	desc := infoLabel(m.Description, "channel-description")
	if m.CanPost {
		if m.Description == "" {
			desc.SetText(i18n.T("Add channel description"))
			desc.AddCSSClass("channel-empty-description")
		}
		edit := callsButton(iconMsgEdit, i18n.T("Edit channel description"), "header-button", func() { editChannelText(h, m, false) })
		col.Append(groupEditable(desc, edit))
	} else if m.Description != "" {
		col.Append(desc)
	}
	if !m.CreatedAt.IsZero() {
		at := m.CreatedAt.Local()
		col.Append(callsLabel(i18n.Tf("Created %s at %s", view.Date(at), view.Clock(at)), "info-muted"))
	}
	if m.Owner && channelCountKnown(m) && m.Followers < 100 {
		col.Append(lockedChannelInsights())
	}
	info := func(title, detail string, icon iconDef) {
		b := gtk.NewButton()
		b.AddCSSClass("info-row-button")
		line := gtk.NewBox(gtk.OrientationHorizontal, 16)
		line.Append(newIcon(icon, 20, "info-icon"))
		copy := gtk.NewBox(gtk.OrientationVertical, 4)
		copy.Append(callsLabel(title, "info-row-title"))
		copy.Append(callsLabel(detail, "info-caption"))
		line.Append(copy)
		b.SetChild(line)
		b.ConnectClicked(func() { showChannelPrivacy(h) })
		col.Append(b)
	}
	if m.CanPost {
		info(i18n.T("Public channel"), i18n.T("What you share is visible to anyone, but your phone number isn’t. Click to learn more."), iconHeaderInfo)
	} else {
		info(i18n.T("Public channel"), i18n.T("Anyone can find this channel and see what’s been shared."), iconHeaderInfo)
		info(i18n.T("Profile privacy"), i18n.T("This channel has added privacy for your profile and phone number. Click to learn more."), channelGlyph)
	}
	if m.CanPost {
		settings, _ := infoRowButton(iconSettingsGear, i18n.T("Channel settings"), false)
		settings.ConnectClicked(func() { channelSettings(h, m) })
		col.Append(settings)
	} else if following {
		leave, _ := infoRowButton(iconInfoExit, i18n.T("Unfollow channel"), true)
		leave.ConnectClicked(func() { t.browse.follow(m) })
		col.Append(leave)
	}
	return channelProfileSubtitle(m, accountRegion(h.SelfJID()))
}

// The owner panel displays a locked state below the insights threshold.
// Never fill the cards with invented reach or follower changes.
func lockedChannelInsights() *gtk.Box {
	col := gtk.NewBox(gtk.OrientationVertical, 14)
	col.SetMarginTop(24)
	col.Append(callsLabel(i18n.T("Insights for the last 30 days"), "info-caption"))
	row := gtk.NewBox(gtk.OrientationHorizontal, 8)
	row.SetHomogeneous(true)
	for _, title := range []string{i18n.T("Accounts reached"), i18n.T("Net follows")} {
		card := gtk.NewBox(gtk.OrientationVertical, 4)
		card.AddCSSClass("channel-insight")
		card.Append(callsLabel("— —", "info-muted"))
		card.Append(callsLabel(title, "info-caption"))
		row.Append(card)
	}
	col.Append(row)
	col.Append(callsLabel(i18n.T("Insights are available after reaching 100 followers."), "info-caption"))
	return col
}
