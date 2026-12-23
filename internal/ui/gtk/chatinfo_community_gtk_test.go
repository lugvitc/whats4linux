// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setupCommunityInfo registers the chat info panel, its community section
// and the Communities tab.
func setupCommunityInfo(t *testing.T) {
	t.Helper()
	setupChatInfo(t)
	registerCommunities()
	registerCommunityInfo()
}

// m5Community is the fake M5 community's details.
func m5Community(t *testing.T, fb *fake.Backend) model.CommunityDetails {
	t.Helper()
	d, err := fb.CommunityInfo(context.Background(), fake.M5CommunityID)
	if err != nil || d.Announcement == nil || len(d.Groups) == 0 {
		t.Fatalf("m5 community %+v %v", d, err)
	}
	return d
}

// communitySectionOf is the open panel's community section (nil = none).
func communitySectionOf(u *ui) *communityInfoSection {
	p := panelOf(u)
	if p == nil {
		return nil
	}
	for _, s := range p.sections {
		if c, ok := s.(*communityInfoSection); ok {
			return c
		}
	}
	return nil
}

func TestCommunitySectionOnlyForSubgroups(t *testing.T) {
	cases := []struct {
		chat model.Chat
		want bool
	}{
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup, ParentJID: "p@g.us"}, true},
		{model.Chat{ID: "a@g.us", Kind: model.ChatGroup, ParentJID: "p@g.us", IsDefaultSub: true}, true},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, false},
		{model.Chat{ID: "p@g.us", Kind: model.ChatGroup, IsParent: true, ParentJID: "q@g.us"}, false},
		{model.Chat{ID: "1@s.whatsapp.net", Kind: model.ChatDirect, ParentJID: "p@g.us"}, false},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup, ParentJID: "  "}, false},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup, ParentJID: "g@g.us"}, false},
	}
	for _, tc := range cases {
		if got := hasCommunitySection(tc.chat); got != tc.want {
			t.Errorf("hasCommunitySection(%+v) = %v", tc.chat, got)
		}
	}

	setupCommunityInfo(t)
	fb := newM5(t)
	d := m5Community(t, fb)
	sub := d.Groups[0].JID
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5GroupID),
		uiStep{"plain group", func(u *ui) bool {
			if communitySectionOf(u) != nil || slices.Contains(panelOf(u).ids, infoSecCommunity) {
				failf("community section in a plain group")
			}
			return true
		}},
		stepInfo(sub),
		patient(uiStep{"name", func(u *ui) bool {
			s := communitySectionOf(u)
			return s != nil && s.name.Text() == d.Name
		}}, 3),
		uiStep{"section", func(u *ui) bool {
			s := communitySectionOf(u)
			expectLabels("section", s.root, d.Name, "Community · 5 groups")
			if s.note.Visible() {
				failf("announcement note in a plain sub-group")
			}
			if s.a11yName != "View groups of "+d.Name {
				failf("a11y name %q", s.a11yName)
			}
			ids := panelOf(u).ids
			if i, j := slices.Index(ids, infoSecCommunity), slices.Index(ids, infoSecAbout); i < 0 || i >= j {
				failf("section order %v", ids)
			}
			return true
		}},
	)...)
}

func TestCommunitySectionOpensHome(t *testing.T) {
	setupCommunityInfo(t)
	fb := newM5(t)
	d := m5Community(t, fb)
	sub := d.Groups[1].JID
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		stepTab(tabChats),
		stepInfo(sub),
		uiStep{"name from the tab", func(u *ui) bool {
			// The loaded Communities list names it at once.
			if s := communitySectionOf(u); s == nil || s.name.Text() != d.Name {
				failf("name not taken from the tab")
			}
			communitySectionOf(u).button.Emit("clicked")
			return true
		}},
		uiStep{"home", func(u *ui) bool {
			t := commTab(u)
			if contentPage(u) != "" || u.chatView.ChatID() != sub || t.home == nil || t.home.c.JID != fake.M5CommunityID ||
				u.sidebar.CurrentTab() != communitiesTabID {
				failf("home not shown: page %q tab %q", contentPage(u), u.sidebar.CurrentTab())
			}
			if u.c.Host().SidePanelID() != chatInfoPanelID {
				failf("community unexpectedly closed group info")
			}
			return true
		}},
	)...)
}

func TestAnnouncementNoteShown(t *testing.T) {
	setupCommunityInfo(t)
	fb := newM5(t)
	d := m5Community(t, fb)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(d.Announcement.JID),
		uiStep{"note", func(u *ui) bool {
			s := communitySectionOf(u)
			if s == nil || !s.note.Visible() {
				failf("no announcement note")
			}
			expectLabels("note", s.root, "Only community admins can send announcements. Members can react to posts.")
			return true
		}},
	)...)
}

func TestCommunitySectionNoCommunitiesTab(t *testing.T) {
	setupChatInfo(t)
	registerCommunityInfo()
	fb := newM5(t)
	d := m5Community(t, fb)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(d.Groups[0].JID),
		uiStep{"no section", func(u *ui) bool {
			if communitySectionOf(u) != nil {
				failf("section without a Communities tab")
			}
			return true
		}},
	)...)
}

func TestCommunitySectionNameLookup(t *testing.T) {
	setupCommunityInfo(t)
	fb := newM5(t)
	d := m5Community(t, fb)
	p := &commProbe{Backend: fb, results: []commResult{{err: errors.New("offline")}}, listGate: make(chan struct{})}
	var first *communityInfoSection
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(d.Groups[0].JID),
		uiStep{"lookup pending", func(u *ui) bool {
			first = communitySectionOf(u)
			if first == nil || first.name.Text() != d.Name || first.a11yName != "View groups of "+d.Name {
				failf("expected cached parent while looking up group count")
			}
			// Closing the panel cancels the lookup; its answer is dropped.
			u.c.Host().CloseSidePanel(chatInfoPanelID)
			return true
		}},
		uiStep{"panel closed", func(u *ui) bool { return first.closed }},
		uiStep{"cancelled", func(u *ui) bool { return p.get(func(p *commProbe) int { return p.listCancel }) == 1 }},
		uiStep{"reopen", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			toggleChatInfo(u.c.Host(), chat)
			close(p.listGate)
			return true
		}},
		stepSettle("lookup failed", 200*time.Millisecond),
		uiStep{"name kept", func(u *ui) bool {
			s := communitySectionOf(u)
			if s == nil || s == first || s.name.Text() != d.Name {
				failf("failed lookup changed the name")
			}
			return true
		}},
	)...)
}
