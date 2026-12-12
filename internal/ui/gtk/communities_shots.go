package gtkui

import (
	"errors"
	"fmt"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// Screenshot actions of the Communities and Channels tabs (--show). The
// home action opens fake.M5CommunityID of "--fake m5" (a test keeps the
// ID in step), else the first listed community.
const shotCommunityID = "120363025550050100@g.us"

func registerCommunitiesShots() {
	registerScreenshotAction("m5-communities", func(h *Host, done func(error)) {
		shotCommunities(h, nil, done)
	})
	registerScreenshotAction("m5-community-home", func(h *Host, done func(error)) {
		var home *communityHome
		shotCommunities(h, func(t *communitiesTab) (bool, error) {
			if home == nil {
				if len(t.order) == 0 {
					return false, errors.New("no communities listed")
				}
				c := t.order[0].c
				if r := t.rows[shotCommunityID]; r != nil {
					c = r.c
				}
				t.open(c)
				if home = t.home; home == nil {
					return false, errors.New("community home did not open")
				}
			}
			if home.failed {
				return false, errors.New("community details failed to load")
			}
			return home.loaded && !home.loading, nil
		}, done)
	})
}

func registerChannelsShot() {
	registerScreenshotAction("m5-channels", func(h *Host, done func(error)) {
		t := channelTabs[h]
		if t == nil || h.sidebar == nil {
			done(errors.New("no channels tab"))
			return
		}
		h.sidebar.ShowTab(channelsTabID)
		shotPoll(func() (bool, error) {
			switch t.state {
			case tabStateUnavailable, tabStateError:
				return false, fmt.Errorf("channels tab: %s", t.state)
			}
			return t.loaded && !t.loading, nil
		}, done)
	})
}

// shotCommunities selects the Communities tab, waits for the list, then
// polls then (nil = ready once listed) until it reports ready.
func shotCommunities(h *Host, then func(t *communitiesTab) (bool, error), done func(error)) {
	t := communitiesTabOf(h)
	if t == nil || h.sidebar == nil {
		done(errors.New("no communities tab"))
		return
	}
	h.sidebar.ShowTab(communitiesTabID)
	shotPoll(func() (bool, error) {
		switch t.state {
		case tabStateUnavailable, tabStateError:
			return false, fmt.Errorf("communities tab: %s", t.state)
		}
		if !t.loaded || t.loading {
			return false, nil
		}
		if then == nil {
			return true, nil
		}
		return then(t)
	}, done)
}

// shotPoll polls ready every 50 ms until it reports ready (done(nil)),
// an error (done(err)) or shotWait passes.
func shotPoll(ready func() (bool, error), done func(error)) {
	deadline := time.Now().Add(shotWait)
	check := func() bool {
		ok, err := ready()
		switch {
		case err != nil:
			done(err)
			return false
		case ok:
			done(nil)
			return false
		case time.Now().After(deadline):
			done(errors.New("timed out"))
			return false
		}
		return true
	}
	if check() {
		coreglib.TimeoutAdd(50, check)
	}
}
