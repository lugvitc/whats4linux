// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// stepsOneTabStop checks that the list container() is one Tab stop:
// with the focus on row(), Tab leaves the list and Shift+Tab comes back
// to that row (Tab used to walk row by row).
func stepsOneTabStop(name string, container func(u *ui) gtk.Widgetter, row func(u *ui) gtk.Widgetter) []uiStep {
	win := func(u *ui) *gtk.Window { return &u.window.Window }
	return []uiStep{
		{"focus a row of " + name, func(u *ui) bool {
			r := row(u)
			if r == nil || !gtk.BaseWidget(r).Mapped() {
				return false
			}
			gtk.BaseWidget(r).GrabFocus()
			return isFocus(win(u), r)
		}},
		{"Tab leaves " + name, func(u *ui) bool {
			pressTab(win(u), false)
			f := u.window.Focus()
			if f == nil || !gtk.BaseWidget(f).Mapped() || gtk.BaseWidget(f).IsAncestor(container(u)) {
				failf("Tab in %s: focus on %s", name, focusName(win(u)))
			}
			pressTab(win(u), true)
			return true
		}},
		{"Shift+Tab returns to the row of " + name, func(u *ui) bool { return isFocus(win(u), row(u)) }},
	}
}

// manyCommunities is n communities; the sixth has an announcement group
// and six joined groups.
func manyCommunities(n int) (cs []model.Community, details map[string]model.CommunityDetails) {
	for i := range n {
		cs = append(cs, model.Community{JID: fmt.Sprintf("c%02d@g.us", i), Name: fmt.Sprintf("Community %02d", i)})
	}
	d := model.CommunityDetails{Name: cs[5].Name, Announcement: &model.CommunityGroup{JID: "ann@g.us", Name: "Announcements", IsAnnouncement: true, IsJoined: true}}
	for i := range 6 {
		d.Groups = append(d.Groups, model.CommunityGroup{JID: fmt.Sprintf("g%d@g.us", i), Name: fmt.Sprintf("Group %d", i), IsJoined: true})
	}
	return cs, map[string]model.CommunityDetails{cs[5].JID: d}
}

// The Communities list and a community's groups are one Tab stop each,
// like the chat list.
func TestLongListsAreOneTabStop(t *testing.T) {
	setupCommunities(t)
	cs, details := manyCommunities(25)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, details: details}
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		stepsOneTabStop("the communities",
			func(u *ui) gtk.Widgetter { return commTab(u).list },
			func(u *ui) gtk.Widgetter { return commTab(u).order[5].row }),

		uiStep{"open the home", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[5].c)
			home = tab.home
			return home != nil
		}},
		patient(uiStep{"home loaded", func(u *ui) bool { return home.loaded && !home.loading && len(home.groups) == 6 }}, 3),
		stepsOneTabStop("the groups",
			func(u *ui) gtk.Widgetter { return home.sections },
			func(u *ui) gtk.Widgetter { return home.groups[3].button }),
	)...)
}

// The Channels and Status lists and the chat info's members are one Tab
// stop each.
func TestTabListsM5(t *testing.T) {
	setupCommunities(t)
	registerStatus()
	isolateInfoSections(t)
	registerChatInfo()
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		stepsOneTabStop("the channels",
			func(u *ui) gtk.Widgetter { return chanTab(u).list },
			func(u *ui) gtk.Widgetter { return chanTab(u).rows[1].row }),

		stepTab(statusTabID),
		uiStep{"status loaded", func(u *ui) bool { t := statusTabIn(u); return t.loaded && len(t.rows) == 3 }},
		stepsOneTabStop("the statuses",
			func(u *ui) gtk.Widgetter { return statusTabIn(u).list },
			func(u *ui) gtk.Widgetter { return statusTabIn(u).rows[1] }),

		stepTab(tabChats),
		stepInfo(fake.M5GroupID),
		stepsOneTabStop("the members",
			func(u *ui) gtk.Widgetter { return panelOf(u).members.list },
			func(u *ui) gtk.Widgetter { return panelOf(u).members.list.RowAtIndex(1) }),
	)...)
}

// The message search results and the Starred messages page are one Tab
// stop too.
func TestSearchResultsOneTabStop(t *testing.T) {
	fastSearch(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		stepType("m7", isSearchDone),
		stepsOneTabStop("the results",
			func(u *ui) gtk.Widgetter { return searchPanelIn(u).results },
			func(u *ui) gtk.Widgetter { return searchPanelIn(u).rows[2] }),
	)...)
}

func TestStarredPageOneTabStop(t *testing.T) {
	setupStar(t)
	fb := newM3(t)
	var page *starredList
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"star", func(u *ui) bool {
			go func() {
				for _, id := range []string{fake.M3MsgQuoteTarget, fake.M3MsgReply} {
					_ = fb.StarMessage(context.Background(), fake.M3DirectID, id, true)
				}
			}()
			return true
		}},
		uiStep{"stored", func(u *ui) bool {
			list, _ := fb.StarredMessages(context.Background(), fake.M3DirectID)
			return len(list) == 2
		}},
		uiStep{"open", func(u *ui) bool {
			page = openStarredPage(u.c.Host())
			return page != nil
		}},
		uiStep{"listed", func(u *ui) bool { return page.box.RowAtIndex(1) != nil && page.box.Mapped() }},
		stepsOneTabStop("the starred messages",
			func(u *ui) gtk.Widgetter { return page.box },
			func(u *ui) gtk.Widgetter { return page.box.RowAtIndex(0) }),
	)...)
}

// hyprKeyMods is hyprKey with modifiers ("SHIFT").
func hyprKeyMods(ctx context.Context, class, mods, key string) {
	go exec.CommandContext(ctx, "hyprctl", "dispatch",
		"hl.dsp.send_shortcut({ mods = '"+mods+"', key = '"+key+"', window = 'class:"+class+"' })").Run()
}

// Real Tab and Shift+Tab (Hyprland send_shortcut, W4L_REAL_KEYS=1, see
// TestListBoxRealKeysDoNotSelect) leave the Status list and come back
// to the row, opening nothing.
func TestTabStopRealKeys(t *testing.T) {
	if os.Getenv("W4L_REAL_KEYS") != "1" {
		t.Skip("set W4L_REAL_KEYS=1 to send real keys through Hyprland")
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("not on Hyprland")
	}
	if _, err := exec.LookPath("hyprctl"); err != nil {
		t.Skip("no hyprctl")
	}
	setupStatus(t)
	var tab *statusTab
	var sent time.Time
	send := func(u *ui, mods string) {
		hyprKeyMods(t.Context(), u.app.ApplicationID(), mods, "Tab")
		sent = time.Now()
	}
	// resend repeats a key the window may have missed (not mapped yet).
	resend := func(u *ui, mods string) {
		if time.Since(sent) > 3*time.Second {
			send(u, mods)
		}
	}
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"status", func(u *ui) bool { u.sidebar.ShowTab(statusTabID); tab = statusTabIn(u); return true }},
		uiStep{"rows", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 && tab.rows[0].Mapped() }},
		uiStep{"focus the first row", func(u *ui) bool {
			tab.rows[0].GrabFocus()
			send(u, "")
			return true
		}},
		uiStep{"Tab left the list", func(u *ui) bool {
			f := u.window.Focus()
			if f == nil || gtk.BaseWidget(f).IsAncestor(tab.list) {
				resend(u, "")
				return false
			}
			send(u, "SHIFT")
			return true
		}},
		uiStep{"Shift+Tab came back", func(u *ui) bool {
			if !isFocus(&u.window.Window, tab.rows[0]) {
				resend(u, "SHIFT")
				return false
			}
			return true
		}},
		uiStep{"nothing opened", func(u *ui) bool {
			if storyViewerOf(u.c.Host()) != nil || tab.list.SelectedRow() != nil {
				failf("a row opened")
			}
			return true
		}},
	)...)
}

// With the story viewer open over the Status list, a Tab with the focus
// left on a status row is the viewer's (it moves the focus into
// itself), not the list's.
func TestTabStopYieldsToStoryViewer(t *testing.T) {
	setupStatus(t)
	var tab *statusTab
	var v *storyViewer
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"status", func(u *ui) bool { u.sidebar.ShowTab(statusTabID); tab = statusTabIn(u); return true }},
		uiStep{"rows", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 && tab.rows[0].Mapped() }},
		uiStep{"open a story", func(u *ui) bool { tab.activate(1); return true }},
		uiStep{"viewer open", func(u *ui) bool {
			v = storyViewerOf(u.c.Host())
			return v != nil && v.mapped && u.fullPages.top() == storyViewerID
		}},
		uiStep{"Tab from a status row", func(u *ui) bool {
			if v.closed {
				failf("the viewer closed")
				return true
			}
			// The focus left behind on a row (the trap blocks grabs, so
			// lift it for the grab).
			v.untrap()
			tab.rows[1].GrabFocus()
			v.trap()
			if !isFocus(&u.window.Window, tab.rows[1]) || len(v.blocked) == 0 {
				failf("focus on %s, trap %d", focusName(&u.window.Window), len(v.blocked))
				return true
			}
			ts := windowTabStops[nativeOf(&u.window.Window)]
			if ts == nil {
				failf("no tab stops")
				return true
			}
			if ts.key(&u.window.Window, gdk.KEY_Tab, 0) {
				failf("the Status list took the Tab from the story viewer")
			}
			if !v.windowKey(gdk.KEY_Tab, 0) || !v.focusInside() {
				failf("the viewer did not take the focus: %s", focusName(&u.window.Window))
			}
			return true
		}},
	)...)
}
