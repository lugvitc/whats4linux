// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// cacheProbe adds a scripted model.CommunityCache to a commProbe.
type cacheProbe struct {
	*commProbe
	cached     map[string]model.CommunityDetails
	cacheErr   error
	cacheGate  chan struct{}
	cacheCalls int // guarded by commProbe.mu
}

func (p *cacheProbe) CachedCommunityInfo(ctx context.Context, jid string) (model.CommunityDetails, error) {
	p.mu.Lock()
	p.cacheCalls++
	gate, err := p.cacheGate, p.cacheErr
	d, ok := p.cached[jid]
	if !ok && err == nil {
		err = model.ErrNotFound
	}
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return model.CommunityDetails{}, ctx.Err()
		}
	}
	return d, err
}

// newCacheProbe serves community c1@g.us: "Cached group" from the cache,
// "Live group" (and a group to join) from CommunityInfo.
func newCacheProbe(t *testing.T) *cacheProbe {
	cached := model.CommunityDetails{JID: "c1@g.us", Name: "Club",
		Groups: []model.CommunityGroup{{JID: "g1@g.us", Name: "Cached group", IsJoined: true}}}
	live := model.CommunityDetails{JID: "c1@g.us", Name: "Club", Topic: "Live topic", MemberCount: 9,
		Groups: []model.CommunityGroup{{JID: "g1@g.us", Name: "Live group", IsJoined: true}, {JID: "g2@g.us", Name: "Open"}}}
	return &cacheProbe{
		commProbe: &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{{JID: "c1@g.us", Name: "Club"}}}},
			details: map[string]model.CommunityDetails{"c1@g.us": live}},
		cached: map[string]model.CommunityDetails{"c1@g.us": cached},
	}
}

// stepOpenProbeHome opens c1@g.us's home from the Communities tab.
func stepOpenProbeHome(home **communityHome) []uiStep {
	return steps(
		patient(stepLoaded, 3),
		stepTab(communitiesTabID),
		stepCommState(tabStateList),
		uiStep{"open home", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			*home = tab.home
			return *home != nil
		}},
	)
}

func TestHomeCachedThenLive(t *testing.T) {
	setupCommunities(t)
	p := newCacheProbe(t)
	p.infoGate = make(chan struct{})
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		stepOpenProbeHome(&home),
		uiStep{"cached shown", func(u *ui) bool { return home.loaded }},
		uiStep{"cached", func(u *ui) bool {
			expectLabels("cached", home.root, "Club", "Cached group", "Groups you're in")
			if !home.loading || hasLabel(home.root, "Loading groups…") || home.status.Visible() || !home.sections.Visible() {
				failf("cached state: loading %v status %v", home.loading, home.status.Visible())
			}
			close(p.infoGate)
			return true
		}},
		uiStep{"live", func(u *ui) bool { return !home.loading }},
		uiStep{"live shown", func(u *ui) bool {
			expectLabels("live", home.root, "Live group", "Groups you can join")
			expectLabels("info", home.hero, "Live topic", "9 members")
			if hasLabel(home.root, "Cached group") || home.status.Visible() {
				failf("cached details left")
			}
			// A live reload asks only the network.
			calls := p.get(func(p *commProbe) int { return p.infoCalls })
			p.mu.Lock()
			cacheCalls := p.cacheCalls
			p.mu.Unlock()
			home.load(true)
			if cacheCalls != 1 || calls != 1 {
				failf("calls cache %d live %d", cacheCalls, calls)
			}
			return true
		}},
		uiStep{"reloaded", func(u *ui) bool { return !home.loading }},
		uiStep{"no cache on reload", func(u *ui) bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.cacheCalls != 1 {
				failf("quiet reload read the cache")
			}
			return true
		}},
	)...)
}

func TestHomeLateCachedIgnored(t *testing.T) {
	setupCommunities(t)
	p := newCacheProbe(t)
	p.cacheGate = make(chan struct{})
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		stepOpenProbeHome(&home),
		uiStep{"live first", func(u *ui) bool { return home.loaded && !home.loading }},
		uiStep{"release cache", func(u *ui) bool {
			expectLabels("live", home.root, "Live group")
			close(p.cacheGate)
			return true
		}},
		stepSettle("cache answered", 150*time.Millisecond), // the cached call returns right away now
		uiStep{"still live", func(u *ui) bool {
			if !hasLabel(home.root, "Live group") || hasLabel(home.root, "Cached group") {
				failf("late cached details replaced the live ones")
			}
			return true
		}},
	)...)
}

func TestHomeLiveFailsKeepsCached(t *testing.T) {
	setupCommunities(t)
	p := newCacheProbe(t)
	p.infoErr = errors.New("offline")
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		stepOpenProbeHome(&home),
		uiStep{"settled", func(u *ui) bool { return home.loaded && !home.loading }},
		uiStep{"kept", func(u *ui) bool {
			expectLabels("kept", home.root, "Cached group", "Could not refresh community details")
			if home.failed || !home.sections.Visible() || !home.retry.Visible() || !home.status.HasCSSClass("error") {
				failf("stale state: failed %v retry %v", home.failed, home.retry.Visible())
			}
			// Retry succeeds: the note goes away.
			p.mu.Lock()
			p.infoErr = nil
			p.mu.Unlock()
			home.retry.Emit("clicked")
			if home.status.Visible() || home.retry.Visible() {
				failf("note kept while retrying")
			}
			return true
		}},
		uiStep{"retried", func(u *ui) bool { return !home.loading }},
		uiStep{"live", func(u *ui) bool {
			expectLabels("live", home.root, "Live group")
			if home.status.Visible() || home.retry.Visible() {
				failf("note after a successful retry")
			}
			return true
		}},
	)...)
}

func TestHomeCachedErrorIgnored(t *testing.T) {
	setupCommunities(t)
	p := newCacheProbe(t)
	p.cacheErr = errors.New("store broken")
	p.infoGate = make(chan struct{})
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		stepOpenProbeHome(&home),
		uiStep{"cache answered", func(u *ui) bool {
			p.mu.Lock()
			n := p.cacheCalls
			p.mu.Unlock()
			return n == 1
		}},
		stepSettle("cache posted", 150*time.Millisecond),
		uiStep{"still loading", func(u *ui) bool {
			if home.loaded || home.failed || !hasLabel(home.root, "Loading groups…") {
				failf("cache error shown")
			}
			close(p.infoGate)
			return true
		}},
		uiStep{"live", func(u *ui) bool { return home.loaded && !home.loading }},
		uiStep{"live shown", func(u *ui) bool {
			expectLabels("live", home.root, "Live group")
			return true
		}},
	)...)
}

func TestHomeLiveFailsBeforeCached(t *testing.T) {
	setupCommunities(t)
	p := newCacheProbe(t)
	p.infoErr = errors.New("offline")
	p.cacheGate = make(chan struct{})
	var home *communityHome
	runUISteps(t, p, Options{}, steps(
		stepOpenProbeHome(&home),
		uiStep{"live failed", func(u *ui) bool { return home.failed }},
		uiStep{"release cache", func(u *ui) bool {
			if !home.retry.Visible() || home.sections.Visible() {
				failf("error state")
			}
			close(p.cacheGate)
			return true
		}},
		uiStep{"cached shown", func(u *ui) bool { return home.loaded }},
		uiStep{"stale", func(u *ui) bool {
			expectLabels("stale", home.root, "Cached group", "Could not refresh community details")
			if home.failed || !home.retry.Visible() || !home.sections.Visible() {
				failf("stale state")
			}
			return true
		}},
	)...)
}
