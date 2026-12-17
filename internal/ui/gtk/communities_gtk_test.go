// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setupCommunities isolates the registries and registers both tabs.
func setupCommunities(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerCommunities()
	registerChannels()
}

// commResult is one scripted ListCommunities outcome.
type commResult struct {
	cs  []model.Community
	err error
}

// commProbe wraps a backend with a scripted model.CommunityService:
// list results in order (the last repeats), optional gates that hold a
// call until released or cancelled, and an AvatarPath that counts its
// concurrency.
type commProbe struct {
	model.Backend
	mu         sync.Mutex
	results    []commResult
	listCalls  int
	listGate   chan struct{}
	listCancel int // calls that ended by cancellation
	details    map[string]model.CommunityDetails
	infoErr    error
	infoCalls  int
	infoGate   chan struct{}
	infoCancel int
	avGate     chan struct{}
	avActive   int
	avMax      int
	avCalls    int
	avPath     string
	avOnly     map[string]bool // non-nil: other JIDs (chat list rows) have no picture and are not counted
}

func (p *commProbe) ListCommunities(ctx context.Context) ([]model.Community, error) {
	p.mu.Lock()
	p.listCalls++
	i := min(p.listCalls-1, len(p.results)-1)
	gate := p.listGate
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			p.mu.Lock()
			p.listCancel++
			p.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	if i < 0 {
		return nil, nil
	}
	r := p.results[i]
	return slices.Clone(r.cs), r.err
}

func (p *commProbe) CommunityInfo(ctx context.Context, jid string) (model.CommunityDetails, error) {
	p.mu.Lock()
	p.infoCalls++
	gate, err := p.infoGate, p.infoErr
	d, ok := p.details[jid]
	if !ok && err == nil {
		err = model.ErrNotFound
	}
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			p.mu.Lock()
			p.infoCancel++
			p.mu.Unlock()
			return model.CommunityDetails{}, ctx.Err()
		}
	}
	return d, err
}

func (p *commProbe) AvatarPath(ctx context.Context, jid string) (string, error) {
	p.mu.Lock()
	if p.avOnly != nil && !p.avOnly[jid] {
		p.mu.Unlock()
		return "", nil
	}
	p.avCalls++
	p.avActive++
	p.avMax = max(p.avMax, p.avActive)
	gate, path := p.avGate, p.avPath
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.avActive--
		p.mu.Unlock()
	}()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return path, nil
}

func (p *commProbe) get(f func(p *commProbe) int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return f(p)
}

func commTab(u *ui) *communitiesTab { return communitiesTabOf(u.c.Host()) }

// stepTab selects tab id.
func stepTab(id string) uiStep {
	return uiStep{"tab " + id, func(u *ui) bool { u.sidebar.ShowTab(id); return u.sidebar.CurrentTab() == id }}
}

// stepCommState waits for the Communities tab state s.
func stepCommState(s string) uiStep {
	return uiStep{"communities " + s, func(u *ui) bool { return commTab(u).state == s && !commTab(u).loading }}
}

// visibleCommunities is the names of the rows the filter shows.
func visibleCommunities(t *communitiesTab) []string {
	var out []string
	for _, r := range t.order {
		if r.row.ChildVisible() && t.visible[r.c.JID] {
			out = append(out, r.name.Text())
		}
	}
	return out
}

func contentPage(u *ui) string {
	if u.contentPage.cur == nil {
		return ""
	}
	return u.contentPage.cur.ID
}

func TestSidebarTabsM5(t *testing.T) {
	setupCommunities(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"strip", func(u *ui) bool {
			var got []string
			for c := u.sidebar.tabStrip.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				got = append(got, c.(*gtk.Button).TooltipText())
			}
			if !u.sidebar.TabStripVisible() || !slices.Equal(got, []string{"Chats", "Channels", "Communities"}) {
				failf("strip %v", got)
			}
			return true
		}},
		stepTab(communitiesTabID),
		uiStep{"placeholder", func(u *ui) bool {
			if u.sidebar.search.PlaceholderText() != "Search communities" {
				failf("placeholder %q", u.sidebar.search.PlaceholderText())
			}
			return true
		}},
		stepTab(channelsTabID),
		uiStep{"placeholder", func(u *ui) bool {
			if u.sidebar.search.PlaceholderText() != "Search channels" {
				failf("placeholder %q", u.sidebar.search.PlaceholderText())
			}
			return true
		}},
	)...)
	if ScreenshotActions() == nil || !ValidShow("m5-communities") || !ValidShow("m5-community-home") || !ValidShow("m5-channels") {
		t.Fatal("screenshot actions missing")
	}
}

func TestCommunitiesTabStates(t *testing.T) {
	setupCommunities(t)
	gate := make(chan struct{})
	p := &commProbe{Backend: newM5(t), listGate: gate, results: []commResult{
		{err: errors.New("boom")},
		{cs: nil},
		{cs: []model.Community{{JID: "c1@g.us", Name: "Alpha", GroupCount: 2}, {JID: "c2@g.us", Name: "Beta"}}},
	}}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		uiStep{"loading", func(u *ui) bool {
			tab := commTab(u)
			if tab.state != tabStateLoading || !tab.loading || !hasLabel(tab.root, "Loading communities…") {
				failf("state %q loading=%v", tab.state, tab.loading)
			}
			if contentPage(u) != communitiesWelcomeID {
				failf("content page %q", contentPage(u))
			}
			expectLabels("welcome", u.contentPage.cur.Body, "Communities",
				"Select a community from the list to view its announcement channel and groups.")
			close(gate)
			return true
		}},
		stepCommState(tabStateError),
		uiStep{"error", func(u *ui) bool {
			tab := commTab(u)
			expectLabels("error", tab.root, "Could not load communities")
			tab.retry.Emit("clicked")
			return true
		}},
		stepCommState(tabStateEmpty),
		uiStep{"empty", func(u *ui) bool {
			tab := commTab(u)
			expectLabels("empty", tab.root, "You're not in any communities yet.",
				"Communities bring related groups together with a shared announcement channel.")
			if !tab.refresh.Visible() {
				failf("no Refresh")
			}
			u.sidebar.search.SetText("zz")
			return true
		}},
		uiStep{"no match", func(u *ui) bool {
			tab := commTab(u)
			if tab.query != "zz" {
				return false
			}
			if !hasLabel(tab.root, "No communities match your search.") || tab.refresh.Visible() {
				failf("search empty state: %q refresh=%v", labels(tab.root), tab.refresh.Visible())
			}
			u.sidebar.search.SetText("")
			tab.refresh.Emit("clicked")
			return true
		}},
		stepCommState(tabStateList),
		uiStep{"list", func(u *ui) bool {
			tab := commTab(u)
			if got := visibleCommunities(tab); !slices.Equal(got, []string{"Alpha", "Beta"}) {
				failf("rows %v", got)
			}
			expectLabels("rows", tab.list, "Alpha", "View all", "Beta")
			if p.get(func(p *commProbe) int { return p.listCalls }) != 3 {
				failf("list calls %d", p.listCalls)
			}
			return true
		}},
	)...)
}

func TestCommunitiesUnavailable(t *testing.T) {
	setupCommunities(t)
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		uiStep{"unavailable", func(u *ui) bool {
			tab := commTab(u)
			if tab.state != tabStateUnavailable || !hasLabel(tab.root, "Not available") {
				failf("state %q", tab.state)
			}
			// A home without the capability says so too.
			home := showCommunityHome(u.c.Host(), model.Community{JID: "c@g.us", Name: "C"})
			if home == nil || !home.failed || home.status.Text() != "Not available" {
				failf("home without capability")
			}
			if showCommunityHome(u.c.Host(), model.Community{JID: "  "}) != nil || showCommunityHome(nil, model.Community{JID: "c@g.us"}) != nil {
				failf("home for a blank JID or nil host")
			}
			if communitiesTabOf(nil) != nil {
				failf("tab of nil host")
			}
			return true
		}},
	)...)
}

func TestCommunityHome(t *testing.T) {
	setupCommunities(t)
	fb := newM5(t)
	var homeOpened *communityHome
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"open", func(u *ui) bool {
			tab := commTab(u)
			if got := visibleCommunities(tab); !slices.Equal(got, []string{"Green Valley Residents"}) {
				failf("rows %v", got)
			}
			expectLabels("row", tab.list, "Announcements", "View all")
			if len(tab.order[0].previews) != 3 || !tab.order[0].previews[0].g.IsAnnouncement {
				failf("want announcements and two recent groups")
			}
			tab.order[0].row.Activate()
			homeOpened = tab.home
			if homeOpened == nil || homeOpened.root.Parent() == nil || tab.overview.Visible() || contentPage(u) != communitiesWelcomeID || tab.selected != fake.M5CommunityID ||
				!tab.order[0].box.HasCSSClass("selected") {
				failf("home not shown")
			}
			return true
		}},
		patient(uiStep{"home loaded", func(u *ui) bool { return homeOpened.loaded && !homeOpened.loading }}, 3),
		uiStep{"home", func(u *ui) bool {
			home := homeOpened
			expectLabels("info", home.hero, "3 members", "Official community of Green Valley Apartments, Phase 2.")
			expectLabels("home", home.root, "Green Valley Residents", "Announcements", "Add group", "Groups you're in", "Groups you can join",
				"Green Valley · Parents", "Green Valley · Gardening 🌱", "Green Valley · Marketplace")
			if hasLabel(home.root, "Loading groups…") || home.ann == nil || len(home.groups) != 5 || home.emptyText != nil {
				failf("home rows: ann=%v groups=%d", home.ann != nil, len(home.groups))
			}
			if !home.concerns(fake.M5CommunityID) || !home.concerns(home.groups[1].g.JID) || home.concerns("x@g.us") {
				failf("concerns")
			}
			// Back → welcome, selection cleared.
			home.back.Emit("clicked")
			tab := commTab(u)
			if contentPage(u) != communitiesWelcomeID || tab.home != nil || tab.selected != "" || tab.order[0].box.HasCSSClass("selected") {
				failf("back: page %q", contentPage(u))
			}
			// Escape from the home → welcome; Escape on the welcome is not ours.
			tab.open(tab.order[0].c)
			homeOpened = tab.home
			if !pressShortcut(u.window, "Escape") || contentPage(u) != communitiesWelcomeID {
				failf("escape: page %q", contentPage(u))
			}
			if communitiesEscape(u.c.Host()) {
				failf("escape handled on the welcome page")
			}
			tab.open(tab.order[0].c)
			homeOpened = tab.home
			return true
		}},
		patient(uiStep{"home loaded again", func(u *ui) bool { return homeOpened.loaded && !homeOpened.loading }}, 3),
		uiStep{"open group", func(u *ui) bool {
			g := homeOpened.groups[0].g
			homeOpened.groups[0].button.Emit("clicked")
			chat, ok := u.c.Host().OpenChat()
			if !ok || chat.ID != g.JID || u.sidebar.CurrentTab() != communitiesTabID || contentPage(u) != "" || homeOpened.closed {
				failf("open group: %v %q tab %q page %q", ok, chat.ID, u.sidebar.CurrentTab(), contentPage(u))
			}
			if commTab(u).home != homeOpened || !homeOpened.root.Visible() {
				failf("group replaced its community sidebar")
			}
			return true
		}},
		uiStep{"announcement", func(u *ui) bool {
			tab := commTab(u)
			tab.back()
			if contentPage(u) != "" || !tab.overview.Visible() || u.chatView.ChatID() != homeOpened.groups[0].g.JID {
				failf("back did not preserve the group chat")
			}
			if len(tab.order) == 0 {
				return false
			}
			tab.open(tab.order[0].c)
			homeOpened = tab.home
			return true
		}},
		patient(uiStep{"home loaded 3", func(u *ui) bool { return homeOpened.loaded && !homeOpened.loading }}, 3),
		uiStep{"open announcement", func(u *ui) bool {
			a := homeOpened.ann.g
			homeOpened.ann.button.Emit("clicked")
			chat, ok := u.c.Host().OpenChat()
			if !ok || chat.ID != a.JID {
				failf("announcement not opened: %q", chat.ID)
			}
			// Opening a group with no JID does nothing.
			homeOpened.openGroup(model.CommunityGroup{})
			return true
		}},
	)...)
}

func TestCommunityHomeStates(t *testing.T) {
	setupCommunities(t)
	ann := &model.CommunityGroup{JID: "a@g.us", IsAnnouncement: true}
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{
		{JID: "c1@g.us", Name: "Only Ann"}, {JID: "c2@g.us", Name: ""}, {JID: "c3@g.us", Name: "Broken"},
		{JID: "c1@g.us", Name: "duplicate"}, {JID: "", Name: "no jid"},
	}}}, details: map[string]model.CommunityDetails{
		"c1@g.us": {JID: "c1@g.us", Name: "Only Ann", MemberCount: 1, Announcement: ann},
		"c2@g.us": {JID: "c2@g.us"},
	}}
	var home *communityHome
	var infos int
	open := func(i int) uiStep {
		return uiStep{fmt.Sprint("open ", i), func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[i].c)
			home = tab.home
			return true
		}}
	}
	loaded := uiStep{"settled", func(u *ui) bool { return home.loaded || home.failed }}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"rows", func(u *ui) bool {
			if got := visibleCommunities(commTab(u)); !slices.Equal(got, []string{"Only Ann", "Community", "Broken"}) {
				failf("rows %v", got)
			}
			return true
		}},
		open(0), loaded,
		uiStep{"only announcement", func(u *ui) bool {
			expectLabels("ann", home.root, "Only Ann", "Announcements", "Groups", "No other groups linked.")
			if !commTab(u).order[0].box.HasCSSClass("selected") {
				failf("first community not highlighted")
			}
			return true
		}},
		open(1), loaded,
		uiStep{"nothing", func(u *ui) bool {
			expectLabels("nothing", home.root, "Community", "Groups", "No groups in this community yet.")
			// Opening a second community while one is open moves the highlight.
			tab := commTab(u)
			if tab.selected != "c2@g.us" || !tab.order[1].box.HasCSSClass("selected") || tab.order[0].box.HasCSSClass("selected") {
				failf("highlight after opening a second community: %q", tab.selected)
			}
			if home.topMembers.Visible() || home.ann != nil {
				failf("members shown")
			}
			return true
		}},
		open(2), loaded,
		uiStep{"error", func(u *ui) bool {
			if !home.failed || !hasLabel(home.root, "Could not load community details") || home.sections.Visible() || !home.retry.Visible() {
				failf("no error with Retry")
			}
			infos = p.get(func(p *commProbe) int { return p.infoCalls })
			home.retry.Emit("clicked")
			if home.retry.Visible() || !home.loading {
				failf("Retry did not reload")
			}
			return true
		}},
		uiStep{"retried", func(u *ui) bool {
			return !home.loading && p.get(func(p *commProbe) int { return p.infoCalls }) == infos+1
		}},
		uiStep{"retry failed", func(u *ui) bool {
			if !home.failed || !home.retry.Visible() {
				failf("Retry failure not shown")
			}
			// A live update of a failed home retries and fails again.
			home.load(true)
			return true
		}},
		uiStep{"error again", func(u *ui) bool { return !home.loading }},
		uiStep{"still error", func(u *ui) bool {
			if !home.failed || !hasLabel(home.root, "Could not load community details") {
				failf("error state lost")
			}
			// A loaded home keeps its content when a live reload fails.
			tab := commTab(u)
			tab.open(tab.order[0].c)
			home = tab.home
			return true
		}},
		loaded,
		uiStep{"quiet failure", func(u *ui) bool {
			p.mu.Lock()
			p.infoErr = errors.New("offline")
			p.mu.Unlock()
			home.load(true)
			return true
		}},
		uiStep{"settled 2", func(u *ui) bool { return !home.loading }},
		uiStep{"kept", func(u *ui) bool {
			if home.failed || !hasLabel(home.root, "No other groups linked.") {
				failf("quiet failure replaced the home")
			}
			home.close()
			home.close() // idempotent
			home.load(false)
			if home.loading {
				failf("closed home loads")
			}
			return true
		}},
	)...)
}

func TestCommunitiesSearch(t *testing.T) {
	setupCommunities(t)
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{
		{JID: "c1@g.us", Name: "Green Valley", GroupCount: 1},
		{JID: "c2@g.us", Name: "İzmir Gophers"},
		{JID: "c3@g.us", Name: "Garden 🌱 Club"},
	}}}}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"search first", func(u *ui) bool { u.sidebar.search.SetText("GARDEN"); return true }},
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"filtered on show", func(u *ui) bool {
			if got := visibleCommunities(commTab(u)); !slices.Equal(got, []string{"Garden 🌱 Club"}) {
				failf("rows %v", got)
			}
			u.sidebar.search.SetText("izmir")
			if got := visibleCommunities(commTab(u)); !slices.Equal(got, []string{"İzmir Gophers"}) {
				failf("turkish %v", got)
			}
			u.sidebar.search.SetText("🌱")
			if got := visibleCommunities(commTab(u)); !slices.Equal(got, []string{"Garden 🌱 Club"}) {
				failf("emoji %v", got)
			}
			u.sidebar.search.SetText("")
			if got := visibleCommunities(commTab(u)); len(got) != 3 || commTab(u).state != tabStateList {
				failf("cleared %v", got)
			}
			return true
		}},
	)...)
}

func TestCommunitiesHiddenCancels(t *testing.T) {
	setupCommunities(t)
	listGate, infoGate := make(chan struct{}), make(chan struct{})
	p := &commProbe{Backend: newM5(t), listGate: listGate,
		results: []commResult{{cs: []model.Community{{JID: "c1@g.us", Name: "One"}}}},
		details: map[string]model.CommunityDetails{"c1@g.us": {JID: "c1@g.us", Name: "One"}}}
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		uiStep{"loading", func(u *ui) bool { return commTab(u).loading }},
		stepTab(tabChats),
		uiStep{"cancelled", func(u *ui) bool { return p.get(func(p *commProbe) int { return p.listCancel }) == 1 }},
		uiStep{"state", func(u *ui) bool {
			tab := commTab(u)
			if tab.loading || tab.cancel != nil || contentPage(u) != "" || tab.page != "" {
				failf("hidden tab still loading or showing a page (%q)", contentPage(u))
			}
			p.mu.Lock()
			p.listGate, p.infoGate = nil, infoGate
			p.mu.Unlock()
			close(listGate)
			return true
		}},
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"open", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			home = tab.home
			return home != nil && home.loading
		}},
		stepTab(tabChats),
		uiStep{"home cancelled", func(u *ui) bool { return p.get(func(p *commProbe) int { return p.infoCancel }) == 1 }},
		uiStep{"home closed", func(u *ui) bool {
			if !home.closed || home.ctx.Err() == nil || commTab(u).home != nil || contentPage(u) != "" {
				failf("home not closed")
			}
			close(infoGate)
			return true
		}},
	)...)
}

func TestCommunitiesLiveUpdates(t *testing.T) {
	setupCommunities(t)
	fb := newM5(t)
	p := &commProbe{Backend: fb, results: []commResult{{cs: []model.Community{{JID: fake.M5CommunityID, Name: "GV"}}}},
		details: map[string]model.CommunityDetails{fake.M5CommunityID: {JID: fake.M5CommunityID, Name: "GV",
			Groups: []model.CommunityGroup{{JID: "g1@g.us", Name: "G1"}}}}}
	var home *communityHome
	var calls, infos int
	h := func(u *ui) *Host { return u.c.Host() }
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		// Events before the tab was ever shown change nothing.
		uiStep{"early events", func(u *ui) bool {
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventChatListRefresh})
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventGroupUpdate, ChatID: "g1@g.us"})
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventPictureUpdate, JID: fake.M5CommunityID})
			if commTab(u).timer != 0 || p.get(func(p *commProbe) int { return p.listCalls }) != 0 {
				failf("hidden tab reacted")
			}
			return true
		}},
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"open", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			home = tab.home
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return home.loaded && !home.loading }},
		uiStep{"refresh x3", func(u *ui) bool {
			calls = p.get(func(p *commProbe) int { return p.listCalls })
			infos = p.get(func(p *commProbe) int { return p.infoCalls })
			for range 3 {
				dispatchEvent(extensions, h(u), model.Event{Type: model.EventChatListRefresh})
			}
			if commTab(u).timer == 0 {
				failf("no reload scheduled")
			}
			return true
		}},
		uiStep{"one reload", func(u *ui) bool {
			return commTab(u).timer == 0 && !commTab(u).loading && p.get(func(p *commProbe) int { return p.listCalls }) == calls+1
		}},
		uiStep{"group update", func(u *ui) bool {
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventGroupUpdate, ChatID: "g1@g.us"})
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventGroupUpdate, ChatID: "unrelated@g.us"})
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventGroupUpdate})
			return true
		}},
		uiStep{"home reloaded", func(u *ui) bool {
			return !home.loading && p.get(func(p *commProbe) int { return p.infoCalls }) == infos+1
		}},
		uiStep{"community update", func(u *ui) bool {
			calls = p.get(func(p *commProbe) int { return p.listCalls })
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventGroupUpdate, ChatID: fake.M5CommunityID})
			return commTab(u).timer != 0
		}},
		uiStep{"list reloaded", func(u *ui) bool {
			return commTab(u).timer == 0 && p.get(func(p *commProbe) int { return p.listCalls }) == calls+1 &&
				p.get(func(p *commProbe) int { return p.infoCalls }) == infos+2
		}},
		uiStep{"pictures", func(u *ui) bool {
			av := p.get(func(p *commProbe) int { return p.avCalls })
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventPictureUpdate, JID: fake.M5CommunityID})
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventPictureUpdate, JID: "g1@g.us"})
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventPictureUpdate})
			calls = av
			return true
		}},
		uiStep{"pictures reloaded", func(u *ui) bool {
			// row + info avatar + group row
			return p.get(func(p *commProbe) int { return p.avCalls }) >= calls+3
		}},
		uiStep{"logout", func(u *ui) bool {
			dispatchEvent(extensions, h(u), model.Event{Type: model.EventLoggedOut})
			tab := commTab(u)
			if tab.loaded || len(tab.order) != 0 || len(tab.rows) != 0 || tab.state != tabStateLoading {
				failf("logout kept the list")
			}
			tab.Filter("x") // no list: nothing to render
			return true
		}},
	)...)
}

func TestCommunityAvatarsBounded(t *testing.T) {
	setupCommunities(t)
	var cs []model.Community
	for i := range 10 {
		cs = append(cs, model.Community{JID: fmt.Sprintf("c%02d@g.us", i), Name: fmt.Sprintf("C%02d", i)})
	}
	img := writePNG(t, 8, 8, func(x, y int) color.Color { return color.RGBA{0, 128, 0, 255} })
	gate := make(chan struct{})
	only := map[string]bool{}
	for _, c := range cs {
		only[c.JID] = true
	}
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, avGate: gate, avPath: img, avOnly: only}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"4 running", func(u *ui) bool { return p.get(func(p *commProbe) int { return p.avActive }) == maxAvatarWorkers }},
		uiStep{"release", func(u *ui) bool {
			if n := p.get(func(p *commProbe) int { return p.avMax }); n > maxAvatarWorkers {
				failf("%d concurrent avatar loads", n)
			}
			close(gate)
			return true
		}},
		uiStep{"all pictures", func(u *ui) bool {
			for _, r := range commTab(u).order {
				if !r.avatar.hasPicture() {
					return false
				}
			}
			return true
		}},
		uiStep{"max", func(u *ui) bool {
			if n := p.get(func(p *commProbe) int { return p.avMax }); n > maxAvatarWorkers || n == 0 {
				failf("max %d", n)
			}
			// A removed picture falls back to the glyph.
			p.mu.Lock()
			p.avPath = ""
			p.mu.Unlock()
			commTab(u).pictureUpdated(cs[0].JID)
			return true
		}},
		uiStep{"placeholder", func(u *ui) bool { return !commTab(u).order[0].avatar.hasPicture() }},
		uiStep{"broken file", func(u *ui) bool {
			bad := filepath.Join(t.TempDir(), "bad.png")
			if err := os.WriteFile(bad, []byte("not a png"), 0o600); err != nil {
				failf("%v", err)
			}
			p.mu.Lock()
			p.avPath = bad
			p.mu.Unlock()
			commTab(u).pictureUpdated(cs[0].JID)
			return true
		}},
		uiStep{"settled", func(u *ui) bool { return p.get(func(p *commProbe) int { return p.avActive }) == 0 }},
		uiStep{"still placeholder", func(u *ui) bool {
			if commTab(u).order[0].avatar.hasPicture() {
				failf("broken file shown")
			}
			// Hiding the tab ends the pool: further loads do nothing.
			u.sidebar.ShowTab(tabChats)
			calls := p.get(func(p *commProbe) int { return p.avCalls })
			commTab(u).order[0].avatar.hydrate(commTab(u).pool)
			var nilPool *avatarPool
			nilPool.load("x", 40, func(*avatarEntry) {})
			if p.get(func(p *commProbe) int { return p.avCalls }) != calls {
				failf("hidden tab loaded avatars")
			}
			return true
		}},
	)...)
}

func TestCommunityPicturesReloadOnShow(t *testing.T) {
	setupCommunities(t)
	cs := []model.Community{{JID: "c1@g.us", Name: "One"}, {JID: "c2@g.us", Name: "Two"}}
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: cs}}, avOnly: map[string]bool{"c1@g.us": true, "c2@g.us": true}}
	calls := func() int { return p.get(func(p *commProbe) int { return p.avCalls }) }
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"first load", func(u *ui) bool { return calls() == 2 }},
		stepTab(tabChats),
		uiStep{"picture changes while hidden", func(u *ui) bool {
			img := writePNG(t, 4, 4, func(x, y int) color.Color { return color.RGBA{200, 0, 0, 255} })
			p.mu.Lock()
			p.avPath = img
			p.mu.Unlock()
			// The tab is hidden: the event is not acted on.
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventPictureUpdate, JID: "c1@g.us"})
			return true
		}},
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"reloaded", func(u *ui) bool {
			for _, r := range commTab(u).order {
				if !r.avatar.hasPicture() {
					return false
				}
			}
			return calls() == 4
		}},
	)...)
}

func TestCommunitySidebarNavigation(t *testing.T) {
	setupCommunities(t)
	fb := newM5(t)
	var target string
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"open a group directly from its preview", func(u *ui) bool {
			tab := commTab(u)
			preview := tab.order[0].previews[1]
			target = preview.g.JID
			preview.button.Emit("clicked")
			if u.chatView.ChatID() != target || !tab.overview.Visible() || tab.home != nil || u.sidebar.CurrentTab() != communitiesTabID || !u.chatView.communityButton.Visible() {
				failf("preview changed sidebar or failed to open the chat")
			}
			u.chatView.input.buf.SetText("unsent draft")
			u.chatView.communityButton.Emit("clicked")
			return true
		}},
		patient(uiStep{"header opens community", func(u *ui) bool { home := commTab(u).home; return home != nil && home.loaded && !home.loading }}, 3),
		uiStep{"back retains the group and its draft", func(u *ui) bool {
			tab := commTab(u)
			for range 2 {
				tab.home.info()
				if tab.extra == nil || !tab.extra.Visible() || tab.home.root.Visible() {
					failf("community info not visible")
				}
				tab.closeExtra()
			}
			tab.home.back.Emit("clicked")
			if !tab.overview.Visible() || u.chatView.ChatID() != target || u.chatView.input.text() != "unsent draft" {
				failf("back lost chat or draft")
			}
			return true
		}},
	)...)
}

func TestCommunityChatRowReuse(t *testing.T) {
	setupCommunities(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"recycle a community row", func(u *ui) bool {
			r := newChatRow(u.c)
			linked := model.Chat{Kind: model.ChatGroup, ID: "g@g.us", ParentJID: "p@g.us", ParentName: "Parent", Name: "Subgroup", Archived: true}
			for range 2 {
				r.bind(linked, true, false, u.sidebar.now())
				if r.parent.Text() != "Parent" || !r.parentLine.Visible() || r.pair.group.jid != linked.ID || r.pair.parent.jid != linked.ParentJID || !r.time.IsAncestor(r.parentLine) || gtk.BaseWidget(r.avatar.Root).Visible() {
					failf("missing community row metadata")
				}
				r.bind(model.Chat{ID: fake.M5ContactID, Name: "Contact"}, false, false, u.sidebar.now())
				if r.parentLine.Visible() || r.pair.root.Visible() || !gtk.BaseWidget(r.avatar.Root).Visible() || !r.time.IsAncestor(r.top) {
					failf("community row leaked into contact")
				}
			}
			return true
		}},
	)...)
}
