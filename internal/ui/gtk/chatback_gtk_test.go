// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// openCommunityGroup opens the community home and then its first group
// (the sidebar switches to Chats); it returns that group's JID via *jid.
func openCommunityGroupSteps(home **communityHome, jid *string) []uiStep {
	return steps(
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"open home", func(u *ui) bool {
			tab := commTab(u)
			if len(tab.order) == 0 {
				return false
			}
			tab.open(tab.order[0].c)
			*home = tab.home
			return *home != nil
		}},
		patient(uiStep{"home loaded", func(u *ui) bool { return (*home).loaded && !(*home).loading && len((*home).groups) > 0 }}, 3),
		uiStep{"open group", func(u *ui) bool {
			*jid = (*home).groups[0].g.JID
			(*home).groups[0].button.Emit("clicked")
			chat, ok := u.c.Host().OpenChat()
			if !ok || chat.ID != *jid || u.sidebar.CurrentTab() != tabChats {
				failf("group not opened: %q tab %q", chat.ID, u.sidebar.CurrentTab())
			}
			return true
		}},
	)
}

// M5 integration: Escape from a group opened from a community home goes
// back to that home on the Communities tab, after the side panel; it is
// forgotten once another chat opens, and waits while another tab covers
// the chat.
func TestChatBackToCommunityHome(t *testing.T) {
	setupCommunities(t)
	fb := newM5(t)
	var home *communityHome
	var group string
	all := patient(stepLoaded, 3)
	all = append(all, openCommunityGroupSteps(&home, &group)...)
	all = append(all,
		uiStep{"panel first, then back", func(u *ui) bool {
			h := u.c.Host()
			h.OpenSidePanel(SidePanel{ID: "probe", Title: "Probe", Body: gtk.NewLabel("x")})
			if !pressShortcut(u.window, "Escape") || h.SidePanelID() != "" || u.sidebar.CurrentTab() != tabChats {
				failf("escape did not close the panel first: panel %q tab %q", h.SidePanelID(), u.sidebar.CurrentTab())
			}
			if !pressShortcut(u.window, "Escape") {
				failf("escape not handled")
			}
			tab := commTab(u)
			if u.sidebar.CurrentTab() != communitiesTabID || contentPage(u) != communityHomeID || tab.selected != fake.M5CommunityID {
				failf("not back on the home: tab %q page %q selected %q", u.sidebar.CurrentTab(), contentPage(u), tab.selected)
			}
			home = tab.home
			return true
		}},
		// Escape on the home is the community's own (back to the welcome).
		uiStep{"home escape", func(u *ui) bool {
			if !pressShortcut(u.window, "Escape") || contentPage(u) != communitiesWelcomeID {
				failf("home escape: page %q", contentPage(u))
			}
			if pressShortcut(u.window, "Escape") {
				failf("escape on the welcome page handled")
			}
			return true
		}},
	)
	all = append(all, openCommunityGroupSteps(&home, &group)...)
	all = append(all,
		uiStep{"covered by another tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID) // not registered here: ignored
			u.sidebar.ShowTab(channelsTabID)
			if u.sidebar.CurrentTab() != channelsTabID {
				failf("tab %q", u.sidebar.CurrentTab())
			}
			if u.c.Host().runChatBack() {
				failf("went back while another tab covered the chat")
			}
			u.sidebar.ShowTab(tabChats)
			if !pressShortcut(u.window, "Escape") || u.sidebar.CurrentTab() != communitiesTabID {
				failf("record lost while covered: tab %q", u.sidebar.CurrentTab())
			}
			return true
		}},
	)
	all = append(all, openCommunityGroupSteps(&home, &group)...)
	all = append(all,
		uiStep{"another chat opened", func(u *ui) bool {
			u.c.Host().SelectChat(fake.M5ContactID)
			if chat, ok := u.c.Host().OpenChat(); !ok || chat.ID != fake.M5ContactID {
				failf("contact not opened: %q", chat.ID)
			}
			u.c.Host().SelectChat(group) // back to the group from the list: a new opening
			if pressShortcut(u.window, "Escape") || u.sidebar.CurrentTab() != tabChats {
				failf("stale record used: tab %q", u.sidebar.CurrentTab())
			}
			return true
		}},
	)
	runUISteps(t, fb, Options{}, all...)
}

// Escape from a channel opened from the Channels tab returns to the tab.
func TestChatBackToChannels(t *testing.T) {
	setupCommunities(t)
	fb := newM5(t)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		uiStep{"open channel", func(u *ui) bool {
			tab := chanTab(u)
			row := tab.list.RowAtIndex(0)
			if row == nil || len(tab.shownCs) == 0 {
				return false
			}
			id := tab.shownCs[0].ID
			row.Activate()
			if chat, ok := u.c.Host().OpenChat(); !ok || chat.ID != id || u.sidebar.CurrentTab() != tabChats {
				failf("channel not opened: %q tab %q", chat.ID, u.sidebar.CurrentTab())
			}
			if !pressShortcut(u.window, "Escape") || u.sidebar.CurrentTab() != channelsTabID {
				failf("escape: tab %q", u.sidebar.CurrentTab())
			}
			if chat, ok := u.c.Host().OpenChat(); !ok || chat.ID != id {
				failf("channel closed by going back: %q", chat.ID)
			}
			// Used up: a second Escape on the Channels tab is not ours.
			u.sidebar.ShowTab(tabChats)
			if pressShortcut(u.window, "Escape") {
				failf("record used twice")
			}
			return true
		}},
	)...)
}
