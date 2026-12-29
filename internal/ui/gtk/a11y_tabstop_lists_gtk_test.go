// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"os/exec"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Exercise the window binding from a focused list row. Single-widget
// tests still check the GTK focus chain used by programmatic moves.
func checkTabFocus(u *ui, name string) {
	before := u.window.Focus()
	if before == nil || !u.handleTab(gdk.KEY_Tab, 0, 0) || !sameObject(before, u.window.Focus()) ||
		!u.handleTab(gdk.KEY_ISO_Left_Tab, 0, gdk.ShiftMask) || !sameObject(before, u.window.Focus()) {
		failf("Tab or Shift+Tab changed focus in %s: %s", name, focusName(&u.window.Window))
	}
}

func tabOnRow(name string, row func(u *ui) gtk.Widgetter) uiStep {
	return uiStep{"Tab in " + name, func(u *ui) bool {
		r := row(u)
		if r == nil || !gtk.BaseWidget(r).Mapped() {
			return false
		}
		gtk.BaseWidget(r).GrabFocus()
		if !isFocus(&u.window.Window, r) {
			return false
		}
		checkTabFocus(u, name)
		return true
	}}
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

func TestTabKeepsCommunityRowFocus(t *testing.T) {
	setupCommunities(t)
	cs, details := manyCommunities(25)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, details: details}
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		tabOnRow("the communities", func(u *ui) gtk.Widgetter { return commTab(u).order[5].row }),

		uiStep{"open the home", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[5].c)
			home = tab.home
			return home != nil
		}},
		patient(uiStep{"home loaded", func(u *ui) bool { return home.loaded && !home.loading && len(home.groups) == 6 }}, 3),
		tabOnRow("the groups", func(u *ui) gtk.Widgetter { return home.groups[3].button }),
	)...)
}

func TestTabListsM5(t *testing.T) {
	setupCommunities(t)
	registerStatus()
	isolateInfoSections(t)
	registerChatInfo()
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		tabOnRow("the channels", func(u *ui) gtk.Widgetter { return chanTab(u).rows[1].row }),

		stepTab(statusTabID),
		uiStep{"status loaded", func(u *ui) bool { t := statusTabIn(u); return t.loaded && len(t.rows) == 3 }},
		tabOnRow("the statuses", func(u *ui) gtk.Widgetter { return statusTabIn(u).rows[1] }),

		stepTab(tabChats),
		stepInfo(fake.M5GroupID),
		tabOnRow("the members", func(u *ui) gtk.Widgetter { return panelOf(u).members.list.RowAtIndex(1) }),
	)...)
}

func TestTabKeepsSearchResultFocus(t *testing.T) {
	fastSearch(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		stepType("m7", isSearchDone),
		tabOnRow("the results", func(u *ui) gtk.Widgetter { return searchPanelIn(u).rows[2] }),
	)...)
}

func TestTabKeepsStarredRowFocus(t *testing.T) {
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
		tabOnRow("the starred messages", func(u *ui) gtk.Widgetter { return page.box.RowAtIndex(0) }),
	)...)
}

// hyprKeyMods is hyprKey with modifiers ("SHIFT").
func hyprKeyMods(ctx context.Context, class, mods, key string) {
	go exec.CommandContext(ctx, "hyprctl", "dispatch",
		"hl.dsp.send_shortcut({ mods = '"+mods+"', key = '"+key+"', window = 'class:"+class+"' })").Run()
}

// Check real key delivery as well as the final focus. The focus walks
// exercise GTK's traversal order separately, without pressing a key.
func tabsKeepFocus(t *testing.T, focus func(*ui) bool) []uiStep {
	var before gtk.Widgetter
	var released int
	return []uiStep{
		{"focus and press Tab", func(u *ui) bool {
			if !focus(u) {
				return false
			}
			before = u.window.Focus()
			tabStopsFor(&u.window.Window).keys.ConnectKeyReleased(func(key, _ uint, _ gdk.ModifierType) {
				if key == gdk.KEY_Tab || key == gdk.KEY_ISO_Left_Tab {
					released++
				}
			})
			hyprKeyMods(t.Context(), u.app.ApplicationID(), "", "Tab")
			return true
		}},
		{"Tab kept focus", func(u *ui) bool {
			if released < 1 {
				return false
			}
			if !sameObject(before, u.window.Focus()) {
				failf("Tab moved focus to %s", focusName(&u.window.Window))
			}
			hyprKeyMods(t.Context(), u.app.ApplicationID(), "SHIFT", "Tab")
			return true
		}},
		{"Shift+Tab kept focus", func(u *ui) bool {
			if released < 2 {
				return false
			}
			if !sameObject(before, u.window.Focus()) {
				failf("Shift+Tab moved focus to %s", focusName(&u.window.Window))
			}
			return true
		}},
	}
}

func TestTabStopRealKeys(t *testing.T) {
	if !realTabKeys() {
		t.Skip("set W4L_REAL_KEYS=1 on Hyprland to send real keys")
	}
	setupStatus(t)
	var tab *statusTab
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"status", func(u *ui) bool { u.sidebar.ShowTab(statusTabID); tab = statusTabIn(u); return true }},
		uiStep{"rows", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 && tab.rows[0].Mapped() }},
		tabsKeepFocus(t, func(u *ui) bool { return tab.rows[0].GrabFocus() }),
		uiStep{"nothing opened", func(u *ui) bool {
			if storyViewerOf(u.c.Host()) != nil || tab.list.SelectedRow() != nil {
				failf("a row opened")
			}
			return true
		}},
	)...)
}

// The viewer consumes Tab even if focus was left behind on a status row.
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
			// The focus left behind on a row (the page host's trap blocks
			// grabs, so lift it for the grab).
			u.fullPages.untrap()
			tab.rows[1].GrabFocus()
			u.fullPages.trap()
			if !isFocus(&u.window.Window, tab.rows[1]) || len(u.fullPages.blocked) == 0 {
				failf("focus on %s, trap %d", focusName(&u.window.Window), len(u.fullPages.blocked))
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
			if !v.windowKey(gdk.KEY_Tab, 0) || !isFocus(&u.window.Window, tab.rows[1]) {
				failf("Tab changed focus: %s", focusName(&u.window.Window))
			}
			return true
		}},
	)...)
}

// Search and list rows both keep focus after filtering or replacing rows.
func TestCommunitiesSearchTabCycle(t *testing.T) {
	setupCommunities(t)
	cs, details := manyCommunities(38)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, details: details}
	cycle := func(name string, i int) []uiStep {
		return []uiStep{
			tabOnRow(name, func(u *ui) gtk.Widgetter { return commTab(u).order[i].row }),
			// Leave the search focused for filtering and list replacement.
			{name + ": focus the search", func(u *ui) bool {
				commTab(u).search()
				if !isFocus(&u.window.Window, u.sidebar.search) {
					return false
				}
				checkTabFocus(u, name)
				return true
			}},
		}
	}
	fresh := make([]model.Community, 0, 40)
	for i := range 40 {
		fresh = append(fresh, model.Community{JID: fmt.Sprintf("n%02d@g.us", i), Name: fmt.Sprintf("New %02d", i)})
	}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		cycle("first entry", 0),
		cycle("different row", 3),
		uiStep{"type and clear the search", func(u *ui) bool {
			u.sidebar.search.SetText("Community 1")
			u.sidebar.search.SetText("")
			return commTab(u).state == tabStateList
		}},
		cycle("after a search", 3),
		uiStep{"reload", func(u *ui) bool { commTab(u).setCommunities(cs); return true }},
		cycle("after a reload", 3),
		uiStep{"new communities", func(u *ui) bool { commTab(u).setCommunities(fresh); return len(commTab(u).order) == 40 }},
		cycle("new rows", 0),
	)...)
}

func TestCommunitiesSearchTabCycleRealKeys(t *testing.T) {
	if !realTabKeys() {
		t.Skip("set W4L_REAL_KEYS=1 on Hyprland to send real keys")
	}
	cs, details := manyCommunities(38)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, details: details}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		tabsKeepFocus(t, func(u *ui) bool {
			commTab(u).search()
			return isFocus(&u.window.Window, u.sidebar.search)
		}),
	)...)
}
