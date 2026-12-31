package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

var (
	railChats    = iconDef{24, "M2 4h17a3 3 0 0 1 3 3v10a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3V7L1 5Z M7 9v2h11V9Z M7 13v2h8v-2Z"}
	railStatus   = iconDef{24, "M11 2v2a8 8 0 0 0-6.4 11l-1.8.9A10 10 0 0 1 11 2ZM13 2a10 10 0 0 1 8.2 13.9l-1.8-.9A8 8 0 0 0 13 4ZM4 18l1.6-1.2a8 8 0 0 0 12.8 0L20 18a10 10 0 0 1-16 0ZM12 6a6 6 0 1 0 0 12a6 6 0 1 0 0-12ZM12 8a4 4 0 1 1 0 8a4 4 0 1 1 0-8Z"}
	railChannels = iconDef{24, "M12 2a10 10 0 1 1-5 18.66L2 22l1.34-5A10 10 0 0 1 12 2ZM12 4a8 8 0 0 0-6.5 12.66L4.8 19.2l2.54-.7A8 8 0 1 0 12 4ZM12 10.5a1.5 1.5 0 1 1 0 3a1.5 1.5 0 1 1 0-3ZM7 8a7 7 0 0 0 0 8l1.7-1A5 5 0 0 1 8.7 9ZM17 8a7 7 0 0 1 0 8l-1.7-1A5 5 0 0 0 15.3 9Z"}
	railMedia    = iconDef{24, "M19 3H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2Zm0 16H5V5h14v14Zm-5.04-6.71-2.75 3.54-1.96-2.36L6.5 17h11l-3.54-4.71Z"}
	railEvents   = iconDef{24, "M19 4h-1V2h-2v2H8V2H6v2H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V6c0-1.1-.9-2-2-2zm0 16H5V10h14v10zm0-12H5V6h14v2zm-7 5a2 2 0 1 0 0 4 2 2 0 0 0 0-4z"}
	railNew      = iconDef{24, "M2 4h17a3 3 0 0 1 3 3v10a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3V7L1 5Z M11.5 8v3h-3v2h3v3h2v-3h3v-2h-3V8Z"}
)

func (s *Sidebar) railIcon(id string) gtk.Widgetter {
	icon := iconNewChat
	switch id {
	case callsTabID:
		icon = iconChatPhone
	case communitiesTabID:
		icon = iconCommunityPeople
	case channelsTabID:
		icon = railChannels
	case mediaHubTabID:
		icon = railMedia
	case eventsTabID:
		icon = railEvents
	case statusTabID:
		overlay := gtk.NewOverlay()
		overlay.SetChild(newIcon(railStatus, 24, ""))
		s.statusDot = gtk.NewBox(gtk.OrientationHorizontal, 0)
		s.statusDot.SetHAlign(gtk.AlignEnd)
		s.statusDot.SetVAlign(gtk.AlignStart)
		s.statusDot.AddCSSClass("status-dot")
		s.statusDot.SetVisible(false)
		s.statusDot.SetCanTarget(false)
		overlay.AddOverlay(s.statusDot)
		return overlay
	case tabChats:
		overlay := gtk.NewOverlay()
		overlay.SetChild(newIcon(railChats, 24, ""))
		s.unreadBadge = gtk.NewLabel("")
		s.unreadBadge.AddCSSClass("rail-badge")
		s.unreadBadge.SetCanTarget(false)
		s.unreadBadge.SetHAlign(gtk.AlignEnd)
		s.unreadBadge.SetVAlign(gtk.AlignStart)
		s.unreadBadge.SetVisible(false)
		overlay.AddOverlay(s.unreadBadge)
		return overlay
	}
	return newIcon(icon, 24, "")
}

func (s *Sidebar) newRail(tabs *gtk.Box) gtk.Widgetter {
	rail := gtk.NewBox(gtk.OrientationVertical, 0)
	rail.AddCSSClass("sidebar-rail")
	if tabs != nil {
		rail.Append(tabs)
	}
	spacer := gtk.NewBox(gtk.OrientationVertical, 0)
	spacer.SetVExpand(true)
	rail.Append(spacer)
	s.self = NewAvatar(s.c, "", "", headerAvatarSize)
	gtk.BaseWidget(s.self.Root).SetVisible(false)
	s.profile = gtk.NewButton()
	s.profile.AddCSSClass("sidebar-tab")
	s.profile.SetChild(s.self.Root)
	s.profile.SetTooltipText(i18n.T("Profile"))
	setAccessibleLabel(s.profile, i18n.T("Profile"))
	s.profile.SetCursorFromName("pointer")
	s.profile.SetVisible(false)
	s.profile.ConnectClicked(func() { openSettings(s.c.host()).editProfile() })
	rail.Append(s.profile)
	return rail
}
