package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// communitiesWelcomeID is the content page shown while the Communities
// tab is selected and no community is open (React CommunitiesWelcome).
const communitiesWelcomeID = "communities-welcome"

// showCommunitiesWelcome shows the welcome content page (replacing any
// content page) and records it on the Communities tab of h.
func showCommunitiesWelcome(h *Host) {
	t := communitiesTabOf(h)
	body := vScrollable(newCommunitiesWelcome()) // scrolls in a short window (minsize.go)
	h.ShowContent(ContentPage{ID: communitiesWelcomeID, Body: body, OnClose: func() {
		if t != nil && t.page == communitiesWelcomeID {
			t.page = ""
		}
	}})
	if t != nil {
		t.page = communitiesWelcomeID
	}
}

// newCommunitiesWelcome builds the welcome body: the people glyph,
// "Communities" and two lines of explanation, centred, with the green
// bottom border of the chats welcome screen.
func newCommunitiesWelcome() *gtk.Box {
	icon := newIcon(iconCommunityPeople, 96, "communities-welcome-icon")
	icon.SetMarginBottom(24)

	title := gtk.NewLabel(i18n.T("Communities"))
	title.AddCSSClass("welcome-title")

	text := gtk.NewLabel(i18n.T("Communities bring members together in topic-based groups and let admins send announcements to everyone."))
	text.AddCSSClass("welcome-text")
	text.SetJustify(gtk.JustifyCenter)
	text.SetWrap(true)
	text.SetMaxWidthChars(56)

	hint := gtk.NewLabel(i18n.T("Select a community from the list to view its announcement channel and groups."))
	hint.AddCSSClass("communities-welcome-hint")
	hint.SetJustify(gtk.JustifyCenter)
	hint.SetWrap(true)
	hint.SetMaxWidthChars(48)

	inner := gtk.NewBox(gtk.OrientationVertical, 0)
	inner.SetVAlign(gtk.AlignCenter)
	inner.SetHAlign(gtk.AlignCenter)
	inner.SetVExpand(true)
	inner.Append(icon)
	inner.Append(title)
	inner.Append(text)
	inner.Append(hint)

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("welcome")
	outer.AddCSSClass("communities-welcome")
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.Append(inner)
	return outer
}
