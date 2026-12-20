// Screenshot actions of the chat info panel. TestChatInfoShotActions
// runs every action on the fake m5 scenario; TestChatInfoShots also
// writes the PNGs (light and dark) into $W4L_SHOTS_DIR:
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestChatInfoShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

var chatInfoShotNames = []string{"m5-info-contact", "m5-info-group", "m5-info-channel", "m5-info-members",
	"m5-info-blocked", "m5-info-exit-dialog", "m5-info-report-dialog"}

func TestChatInfoShotActions(t *testing.T) {
	setupChatInfo(t)
	for _, name := range chatInfoShotNames {
		if !slices.Contains(ScreenshotActions(), name) {
			t.Fatalf("%s not registered", name)
		}
	}
	for _, name := range chatInfoShotNames {
		t.Run(name, func(t *testing.T) {
			var finished bool
			var shotErr error
			runUISteps(t, newM5(t), Options{}, steps(
				patient(stepLoaded, 3), stepSelf,
				uiStep{"run", func(u *ui) bool {
					extensions.shots[name](u.c.Host(), func(err error) { finished, shotErr = true, err })
					return true
				}},
				uiStep{"done", func(u *ui) bool { return finished }},
				uiStep{"state", func(u *ui) bool {
					if shotErr != nil {
						failf("%s: %v", name, shotErr)
					}
					p := panelOf(u)
					if p == nil || !p.loaded {
						failf("%s: no loaded panel", name)
						return true
					}
					switch name {
					case "m5-info-channel":
						if p.kind != infoChannel || p.chat.ID != shotChannelID || u.panel.title.Text() != "Channel info" {
							failf("channel panel: kind %v of %s, title %q", p.kind, p.chat.ID, u.panel.title.Text())
						}
						// Opened by JID: the capture waits for the channel's name.
						if got := p.profile.name.Text(); got != "Tech Daily \U0001F4F0" {
							failf("channel panel named %q", got)
						}
					case "m5-info-members":
						if p.members.page == nil || p.members.page.entry.Text() != "a" {
							failf("members page")
						}
					case "m5-info-exit-dialog", "m5-info-report-dialog":
						if u.fullPages.top() != confirmPageID {
							failf("no dialog")
						}
					case "m5-info-blocked":
						if !bannerOf(u).root.Visible() {
							failf("no banner")
						}
					}
					return true
				}},
			)...)
		})
	}
}

func TestChatInfoShotErrors(t *testing.T) {
	setupChatInfo(t)
	var errs []error
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		patient(stepLoaded, 3),
		// Without the backend capabilities the actions cannot reach their
		// state.
		uiStep{"exit", func(u *ui) bool {
			extensions.shots["m5-info-exit-dialog"](u.c.Host(), func(err error) { errs = append(errs, err) })
			return true
		}},
		uiStep{"exit error", func(u *ui) bool { return len(errs) == 1 }},
		// The report notice needs no capability.
		uiStep{"report", func(u *ui) bool {
			extensions.shots["m5-info-report-dialog"](u.c.Host(), func(err error) { errs = append(errs, err) })
			return true
		}},
		uiStep{"report done", func(u *ui) bool { return len(errs) == 2 }},
		uiStep{"check", func(u *ui) bool {
			if errs[0] == nil || errs[1] != nil {
				failf("errors %v", errs)
			}
			return true
		}},
	)...)
	if err := shotUntil(func() bool { return false }); err != errShotPending {
		t.Fatal(err)
	}
}

func TestChatInfoShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	setupChatInfo(t)
	for _, theme := range []string{"light", "dark"} {
		for _, name := range chatInfoShotNames {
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
