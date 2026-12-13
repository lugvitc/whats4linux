// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestCommunityRowCountFollowsHome: the list row counts what the home
// lists once live details arrive (joined and joinable groups, never the
// announcement group); stored details and failures leave it alone.
func TestCommunityRowCountFollowsHome(t *testing.T) {
	setupCommunities(t)
	p := newCacheProbe(t)
	p.results = []commResult{{cs: []model.Community{{JID: "c1@g.us", Name: "Club", GroupCount: 1}}}}
	live := p.details["c1@g.us"]
	live.Announcement = &model.CommunityGroup{JID: "a@g.us", IsAnnouncement: true, IsJoined: true}
	p.details["c1@g.us"] = live
	p.infoGate = make(chan struct{})
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		stepOpenProbeHome(&home),
		uiStep{"cached shown", func(u *ui) bool { return home.loaded }},
		uiStep{"stored count kept", func(u *ui) bool {
			tab := commTab(u)
			if got := tab.order[0].sub.Text(); got != "1 group" {
				failf("row after stored details: %q", got)
			}
			close(p.infoGate)
			return true
		}},
		uiStep{"live", func(u *ui) bool { return !home.loading }},
		uiStep{"live count", func(u *ui) bool {
			tab := commTab(u)
			expectLabels("home", home.root, "Groups you're in · 1", "Groups you can join · 1")
			if got := tab.order[0].sub.Text(); got != "2 groups" || tab.order[0].c.GroupCount != 2 {
				failf("row after live details: %q", got)
			}
			// A failed live reload changes nothing; unknown JIDs are ignored.
			p.mu.Lock()
			p.infoErr = errors.New("offline")
			p.mu.Unlock()
			home.load(true)
			tab.groupCountKnown("other@g.us", 7)
			return true
		}},
		uiStep{"reload failed", func(u *ui) bool { return !home.loading }},
		uiStep{"count kept", func(u *ui) bool {
			if got := commTab(u).order[0].sub.Text(); got != "2 groups" {
				failf("row after a failed reload: %q", got)
			}
			return true
		}},
	)...)
}
