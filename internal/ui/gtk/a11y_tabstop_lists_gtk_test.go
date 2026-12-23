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

// stepsOneTabStop drives Tab through the list container() as a keyboard
// user would, starting on row(): Shift+Tab leaves it backwards (to the
// widget before it), Tab from there comes back to that row, Tab leaves
// it forwards (to another widget), Shift+Tab returns to the row and
// Shift+Tab again reaches the widget before. Tab used to walk row by
// row.
func stepsOneTabStop(name string, container func(u *ui) gtk.Widgetter, row func(u *ui) gtk.Widgetter) []uiStep {
	win := func(u *ui) *gtk.Window { return &u.window.Window }
	var before gtk.Widgetter
	outside := func(u *ui, what string) gtk.Widgetter {
		f := u.window.Focus()
		if f == nil || !gtk.BaseWidget(f).Mapped() || gtk.BaseWidget(f).IsAncestor(container(u)) {
			failf("%s %s: focus on %s", what, name, focusName(win(u)))
		}
		return f
	}
	press := func(what string, shift bool) uiStep {
		return uiStep{what + " (" + name + ")", func(u *ui) bool { pressTab(win(u), shift); return true }}
	}
	onRow := func(what string) uiStep {
		return uiStep{what + " (" + name + ")", func(u *ui) bool { return isFocus(win(u), row(u)) }}
	}
	return []uiStep{
		{"focus a row of " + name, func(u *ui) bool {
			r := row(u)
			if r == nil || !gtk.BaseWidget(r).Mapped() {
				return false
			}
			gtk.BaseWidget(r).GrabFocus()
			return isFocus(win(u), r)
		}},
		press("Shift+Tab", true),
		{"Shift+Tab left " + name, func(u *ui) bool { before = outside(u, "Shift+Tab in"); return true }},
		press("Tab from before", false),
		onRow("Tab came back to the row"),
		press("Tab", false),
		{"Tab left " + name, func(u *ui) bool {
			if f := outside(u, "Tab in"); sameObject(f, before) {
				failf("Tab in %s went back to the widget before it", name)
			}
			return true
		}},
		press("Shift+Tab from after", true),
		onRow("Shift+Tab came back to the row"),
		press("Shift+Tab again", true),
		{"Shift+Tab reached the widget before " + name, func(u *ui) bool {
			if !isFocus(win(u), before) {
				failf("Shift+Tab from %s: focus on %s", name, focusName(win(u)))
			}
			return true
		}},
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
			if !v.windowKey(gdk.KEY_Tab, 0) || !v.focusInside() {
				failf("the viewer did not take the focus: %s", focusName(&u.window.Window))
			}
			return true
		}},
	)...)
}

// From the "Search communities" field Tab enters the list (its first row,
// later the row last focused), Tab leaves it, Shift+Tab comes back and
// Shift+Tab reaches the field again; also after the search was typed and
// cleared, after a reload with the same communities and after one with
// new ones (new rows). No text-only pane is a Tab stop on the way.
func TestCommunitiesSearchTabCycle(t *testing.T) {
	setupCommunities(t)
	cs, details := manyCommunities(38)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, details: details}
	win := func(u *ui) *gtk.Window { return &u.window.Window }
	inList := func(u *ui) bool {
		f := u.window.Focus()
		return f != nil && gtk.BaseWidget(f).Mapped() && gtk.BaseWidget(f).IsAncestor(commTab(u).list)
	}
	press := func(name string, shift bool) uiStep {
		return uiStep{name, func(u *ui) bool { pressTab(win(u), shift); return true }}
	}
	cycle := func(name string, entry func(u *ui) gtk.Widgetter) []uiStep {
		return []uiStep{
			{name + ": focus the search", func(u *ui) bool {
				commTab(u).search()
				return isFocus(win(u), u.sidebar.search)
			}},
			press(name+": Tab", false),
			{name + ": Tab entered the list", func(u *ui) bool {
				if !inList(u) {
					failf("%s: Tab from the search: focus on %s", name, focusName(win(u)))
				}
				return entry == nil || isFocus(win(u), entry(u))
			}},
			press(name+": Tab again", false),
			{name + ": Tab left the list", func(u *ui) bool {
				f := u.window.Focus()
				if f == nil || inList(u) || isFocus(win(u), u.sidebar.search) {
					failf("%s: Tab in the list: focus on %s", name, focusName(win(u)))
				}
				if _, sw := f.(*gtk.ScrolledWindow); sw {
					failf("%s: a scrolled window around text is a Tab stop", name)
				}
				return true
			}},
			press(name+": Shift+Tab", true),
			{name + ": Shift+Tab came back", func(u *ui) bool {
				return inList(u) && (entry == nil || isFocus(win(u), entry(u)))
			}},
			press(name+": Shift+Tab again", true),
			{name + ": Shift+Tab reached the search", func(u *ui) bool {
				if !isFocus(win(u), u.sidebar.search) {
					failf("%s: Shift+Tab from the list: focus on %s", name, focusName(win(u)))
				}
				return true
			}},
		}
	}
	row := func(i int) func(u *ui) gtk.Widgetter {
		return func(u *ui) gtk.Widgetter { return commTab(u).order[i].row }
	}
	fresh := make([]model.Community, 0, 40)
	for i := range 40 {
		fresh = append(fresh, model.Community{JID: fmt.Sprintf("n%02d@g.us", i), Name: fmt.Sprintf("New %02d", i)})
	}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		cycle("first entry", row(0)),
		uiStep{"arrow to row 3", func(u *ui) bool { commTab(u).order[3].row.GrabFocus(); return true }},
		cycle("remembered row", row(3)),
		uiStep{"type and clear the search", func(u *ui) bool {
			u.sidebar.search.SetText("Community 1")
			u.sidebar.search.SetText("")
			return commTab(u).state == tabStateList
		}},
		cycle("after a search", row(3)),
		uiStep{"reload", func(u *ui) bool { commTab(u).setCommunities(cs); return true }},
		cycle("after a reload", row(3)),
		uiStep{"new communities", func(u *ui) bool { commTab(u).setCommunities(fresh); return len(commTab(u).order) == 40 }},
		cycle("new rows", nil),
	)...)
}

// TestCommunitiesSearchTabCycle with real keys (W4L_REAL_KEYS=1, see
// TestTabStopRealKeys): search → Tab → a row → Tab → out of the list (no
// scroll pane) → Shift+Tab → the row → Shift+Tab → the search.
func TestCommunitiesSearchTabCycleRealKeys(t *testing.T) {
	if os.Getenv("W4L_REAL_KEYS") != "1" || os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("set W4L_REAL_KEYS=1 on Hyprland to send real keys")
	}
	cs, details := manyCommunities(38)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, details: details}
	win := func(u *ui) *gtk.Window { return &u.window.Window }
	var sent time.Time
	var lastMods string
	send := func(u *ui, mods string) {
		hyprKeyMods(t.Context(), u.app.ApplicationID(), mods, "Tab")
		sent, lastMods = time.Now(), mods
	}
	inList := func(u *ui) bool {
		f := u.window.Focus()
		return f != nil && gtk.BaseWidget(f).IsAncestor(commTab(u).list)
	}
	// await waits for cond, resending the last key a missed one (the
	// window may not have had the keyboard yet), then sends next.
	await := func(name string, cond func(u *ui) bool, next string) uiStep {
		return uiStep{name, func(u *ui) bool {
			if !cond(u) {
				if time.Since(sent) > 3*time.Second {
					send(u, lastMods)
				}
				return false
			}
			if next != "-" {
				send(u, next)
			}
			return true
		}}
	}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"focus the search", func(u *ui) bool {
			commTab(u).search()
			if !isFocus(win(u), u.sidebar.search) {
				return false
			}
			send(u, "")
			return true
		}},
		await("Tab entered the list", inList, ""),
		await("Tab left the list", func(u *ui) bool {
			f := u.window.Focus()
			if f == nil || inList(u) {
				return false
			}
			if _, sw := f.(*gtk.ScrolledWindow); sw {
				failf("Tab stopped on a scrolled window")
			}
			return true
		}, "SHIFT"),
		await("Shift+Tab came back", inList, "SHIFT"),
		await("Shift+Tab reached the search", func(u *ui) bool { return isFocus(win(u), u.sidebar.search) }, "-"),
	)...)
}
