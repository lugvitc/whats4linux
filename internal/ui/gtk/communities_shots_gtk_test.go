// Screenshot actions of the Communities and Channels tabs.
// TestCommunitiesShots runs them on the fake m5 scenario; with
// $W4L_SHOTS_DIR set it also writes the PNGs (light and dark):
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCommunitiesShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

var communitiesShotNames = []string{"m5-communities", "m5-community-home", "m5-channels"}

func TestCommunitiesShots(t *testing.T) {
	if shotCommunityID != fake.M5CommunityID {
		t.Fatal("shotCommunityID out of step with fake.M5CommunityID")
	}
	setupCommunities(t)
	for _, name := range communitiesShotNames {
		t.Run(name, func(t *testing.T) {
			var finished bool
			var shotErr error
			runUISteps(t, newM5(t), Options{}, steps(
				patient(stepLoaded, 3),
				uiStep{"run", func(u *ui) bool {
					extensions.shots[name](u.c.Host(), func(err error) { finished, shotErr = true, err })
					return true
				}},
				patient(uiStep{"done", func(u *ui) bool { return finished }}, 3),
				uiStep{"state", func(u *ui) bool {
					if shotErr != nil {
						failf("%s: %v", name, shotErr)
					}
					switch name {
					case "m5-communities":
						if contentPage(u) != communitiesWelcomeID || u.sidebar.CurrentTab() != communitiesTabID {
							failf("welcome not shown")
						}
					case "m5-community-home":
						if commTab(u).home == nil || !commTab(u).home.root.Visible() || commTab(u).home.c.JID != fake.M5CommunityID {
							failf("home not shown")
						}
					case "m5-channels":
						if u.sidebar.CurrentTab() != channelsTabID || len(channelNames(chanTab(u))) != 3 {
							failf("channels not shown")
						}
					}
					return true
				}},
			)...)
		})
	}
	if os.Getenv("W4L_SHOTS_DIR") != "" {
		writeCommunitiesShots(t, os.Getenv("W4L_SHOTS_DIR"))
	}
}

func TestCommunitiesShotErrors(t *testing.T) {
	setupCommunities(t)
	var errs []error
	record := func(err error) { errs = append(errs, err) }
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"run", func(u *ui) bool {
			for _, name := range communitiesShotNames {
				extensions.shots[name](u.c.Host(), record)
			}
			return true
		}},
		uiStep{"done", func(u *ui) bool { return len(errs) == 3 }},
		uiStep{"check", func(u *ui) bool {
			for i, err := range errs {
				if err == nil {
					failf("%s succeeded without the capability", communitiesShotNames[i])
				}
			}
			// Without a tab (a Host of no UI) the actions fail at once.
			errs = nil
			h := &Host{}
			for _, name := range communitiesShotNames {
				extensions.shots[name](h, record)
			}
			if len(errs) != 3 || errs[0] == nil || errs[2] == nil {
				failf("tabless errors %v", errs)
			}
			return true
		}},
	)...)
	// A home without any community listed, or whose details fail.
	errs = nil
	p := &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{}}}}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"run", func(u *ui) bool { extensions.shots["m5-community-home"](u.c.Host(), record); return true }},
		uiStep{"done", func(u *ui) bool { return len(errs) == 1 }},
		uiStep{"run 2", func(u *ui) bool {
			p.mu.Lock()
			p.results = []commResult{{cs: []model.Community{{JID: "c@g.us", Name: "C"}}}}
			p.mu.Unlock()
			u.sidebar.ShowTab(tabChats)
			extensions.shots["m5-community-home"](u.c.Host(), record)
			return true
		}},
		uiStep{"done 2", func(u *ui) bool { return len(errs) == 2 }},
		uiStep{"check", func(u *ui) bool {
			if errs[0] == nil || errs[1] == nil {
				failf("errors %v", errs)
			}
			return true
		}},
	)...)
	// shotPoll times out.
	runUISteps(t, newM5(t), Options{}, steps(
		uiStep{"poll", func(u *ui) bool {
			errs = nil
			start := time.Now()
			shotPoll(func() (bool, error) { return time.Since(start) > shotWait+time.Second, nil }, record)
			return true
		}},
		patient(uiStep{"timeout", func(u *ui) bool { return len(errs) == 1 }}, 3),
		uiStep{"check", func(u *ui) bool {
			if errs[0] == nil {
				failf("no timeout")
			}
			return true
		}},
	)...)
}

func writeCommunitiesShots(t *testing.T, dir string) {
	for _, theme := range []string{"light", "dark"} {
		for _, name := range communitiesShotNames {
			path := filepath.Join(dir, fmt.Sprintf("%s-%s.png", name, theme))
			fb := newM5(t)
			app := gtk.NewApplication(fmt.Sprintf("%s.shot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
			exit := 0
			var buildErr error
			app.ConnectActivate(func() {
				u, err := newUI(app, fb, Options{Theme: theme, Page: PageMain, Width: shotW, Height: shotH,
					Screenshot: path, Show: name}, &exit)
				if err != nil {
					buildErr = err
					app.Quit()
					return
				}
				app.ConnectShutdown(u.shutdown)
			})
			if status := app.Run(nil); status != 0 || exit != 0 || buildErr != nil {
				t.Fatalf("%s: exit %d/%d %v", path, status, exit, buildErr)
			}
			if st, err := os.Stat(path); err != nil || st.Size() == 0 {
				t.Fatalf("%s not written: %v", path, err)
			}
			t.Logf("wrote %s", path)
		}
	}
}
