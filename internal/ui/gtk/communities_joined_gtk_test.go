// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// stepOpenM5Home opens the M5 community's home from the Communities tab
// and waits for its details; *home receives it.
func stepOpenM5Home(home **communityHome) []uiStep {
	return steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"open home", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			*home = tab.home
			return *home != nil
		}},
		patient(uiStep{"home loaded", func(u *ui) bool { return (*home).loaded && !(*home).loading }}, 3),
	)
}

func TestCommunityHomeJoinedSections(t *testing.T) {
	setupCommunities(t)
	var home *communityHome
	runUISteps(t, newM5(t), Options{}, steps(
		stepOpenM5Home(&home),
		uiStep{"sections", func(u *ui) bool {
			expectLabels("home", home.root, "Groups you're in · 3", "Groups you can join · 2",
				"Green Valley · Parents", fake.M5UnjoinedNames[0], fake.M5UnjoinedNames[1], "Not joined", "Joined group")
			if hasLabel(home.root, "Groups · 5") || home.joinedHeader == nil || home.openHeader == nil {
				failf("headers")
			}
			if len(home.groups) != 5 {
				failf("rows %d", len(home.groups))
			}
			for i, r := range home.groups {
				joined := i < 3
				// Unjoined rows stay sensitive and focusable (keyboard and
				// screen reader users reach them; L4), marked disabled for AT.
				if r.g.IsJoined != joined || !r.button.Sensitive() || !r.button.Focusable() || r.button.HasCSSClass("not-joined") == joined ||
					gtk.TestAccessibleHasState(r.button, gtk.AccessibleStateDisabled) == joined {
					failf("row %d (%s): joined %v sensitive %v", i, r.g.Name, r.g.IsJoined, r.button.Sensitive())
				}
				name, desc := communityGroupA11y(r.g, false)
				if r.a11yName != name || r.a11yDesc != desc {
					failf("row %d a11y %q %q", i, r.a11yName, r.a11yDesc)
				}
			}
			if home.ann == nil || !home.ann.button.Sensitive() {
				failf("announcement row")
			}
			return true
		}},
	)...)
}

func TestUnjoinedRowNotOpenable(t *testing.T) {
	setupCommunities(t)
	ann := &model.CommunityGroup{JID: "a@g.us", Name: "News", IsAnnouncement: true}
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{{JID: "c1@g.us", Name: "Club"}}}},
		details: map[string]model.CommunityDetails{"c1@g.us": {JID: "c1@g.us", Name: "Club", Announcement: ann,
			Groups: []model.CommunityGroup{{JID: "open@g.us", Name: "Open"}}}}}
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"open home", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			home = tab.home
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return home.loaded }},
		uiStep{"click unjoined", func(u *ui) bool {
			expectLabels("home", home.root, "Groups you can join · 1", "Not joined")
			if hasLabel(home.root, "Groups you're in · 0") || home.joinedHeader != nil {
				failf("empty joined section shown")
			}
			if !home.ann.button.Sensitive() || !home.groups[0].button.Sensitive() ||
				!gtk.TestAccessibleHasState(home.groups[0].button, gtk.AccessibleStateDisabled) {
				failf("unjoined rows insensitive or not marked disabled")
			}
			// Activated (click, Enter, AT), nothing opens: a toast says
			// to join on the phone.
			for i, act := range []func(){
				func() { home.ann.button.Emit("clicked") },
				func() { home.groups[0].button.Emit("clicked") },
				func() { home.openGroup(model.CommunityGroup{JID: "open@g.us"}) },
			} {
				u.toastLabel.SetText("")
				act()
				if toast(u) != communityJoinToast {
					failf("activation %d: toast %q", i, toast(u))
				}
			}
			u.toastLabel.SetText("")
			home.openGroup(model.CommunityGroup{JID: " ", IsJoined: false})
			if toast(u) != "" {
				failf("blank JID toasted")
			}
			if chat, ok := u.c.Host().OpenChat(); ok {
				failf("unjoined group opened: %q", chat.ID)
			}
			if contentPage(u) != communityHomeID || home.closed {
				failf("home left: %q", contentPage(u))
			}
			return true
		}},
	)...)
}

// TestCommunityRowFocusKeptOnRefill pins L4: the stored details fill the
// home first, then the live ones rebuild the rows; the row that had the
// keyboard focus (found by JID) gets it back.
func TestCommunityRowFocusKeptOnRefill(t *testing.T) {
	setupCommunities(t)
	d := model.CommunityDetails{JID: "c1@g.us", Name: "Club", Groups: []model.CommunityGroup{
		{JID: "in@g.us", Name: "In", IsJoined: true}, {JID: "open@g.us", Name: "Open"}}}
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{{JID: "c1@g.us", Name: "Club"}}}},
		details: map[string]model.CommunityDetails{"c1@g.us": d}}
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"open home", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			home = tab.home
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return home.loaded && !home.loading }},
		uiStep{"focus and refill", func(u *ui) bool {
			old := home.groups[1]
			if old.g.JID != "open@g.us" || !old.button.GrabFocus() || home.focusedRow() != "open@g.us" {
				failf("could not focus the unjoined row (%s)", old.g.JID)
				return true
			}
			home.fill(d) // what a live answer after the stored one does
			if home.groups[1] == old || !home.groups[1].button.IsFocus() || home.focusedRow() != "open@g.us" {
				failf("focus not restored to the unjoined row")
			}
			// No focused row: nothing is grabbed.
			u.window.SetFocus(nil)
			home.fill(d)
			if home.focusedRow() != "" {
				failf("a row grabbed the focus")
			}
			return true
		}},
	)...)
}

func TestCommunityRowATSPIDescription(t *testing.T) {
	setupCommunities(t)
	probe := newATSPIProbe(t)
	var home *communityHome
	runUISteps(t, newM5(t), Options{}, steps(
		stepOpenM5Home(&home),
		stepATSPI(probe, "unjoined row", func() []string { return []string{"exact", fake.M5UnjoinedNames[0], "button"} },
			func(u *ui, r atspiReply) {
				_, desc := communityGroupA11y(model.CommunityGroup{}, false)
				if !r.Found || r.Description != desc || r.has("sensitive") || r.has("enabled") || !r.has("focusable") {
					failf("unjoined row: %+v", r)
				}
			}),
		stepATSPI(probe, "joined row", func() []string { return []string{"exact", "Green Valley · Parents", "button"} },
			func(u *ui, r atspiReply) {
				_, desc := communityGroupA11y(model.CommunityGroup{IsJoined: true}, false)
				if !r.Found || r.Description != desc || !r.has("sensitive") {
					failf("joined row: %+v", r)
				}
			}),
	)...)
}
