// Screenshot actions of the Status tab. TestStatusShotActions runs every
// action on the fake m5 scenario; TestStatusShots also writes the PNGs
// (light and dark) into $W4L_SHOTS_DIR:
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestStatusShots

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

var statusShotNames = []string{"m5-status-list", "m5-status-text", "m5-status-image"}

func TestStatusShotActions(t *testing.T) {
	setupStatus(t)
	for _, name := range statusShotNames {
		if !slices.Contains(ScreenshotActions(), name) {
			t.Fatalf("%s not registered", name)
		}
	}
	for _, name := range statusShotNames {
		t.Run(name, func(t *testing.T) {
			var finished bool
			var shotErr error
			runUISteps(t, newM5(t), Options{}, steps(
				patient(stepLoaded, 3),
				uiStep{"run", func(u *ui) bool {
					extensions.shots[name](u.c.Host(), func(err error) { finished, shotErr = true, err })
					return true
				}},
				uiStep{"done", func(u *ui) bool { return finished }},
				uiStep{"state", func(u *ui) bool {
					if shotErr != nil {
						failf("%s: %v", name, shotErr)
						return true
					}
					if u.sidebar.CurrentTab() != statusTabID || len(statusTabIn(u).rows) != 3 {
						failf("%s: status list not shown", name)
					}
					v := storyViewerOf(u.c.Host())
					if name == "m5-status-list" {
						if v != nil {
							failf("viewer open")
						}
						return true
					}
					if v == nil || u.fullPages.top() != storyViewerID || !v.p.Paused() || v.p.Fraction(0) != 0.4 || v.tick != 0 {
						failf("%s: viewer not held at 40 %%", name)
						return true
					}
					switch name {
					case "m5-status-text":
						if !v.text.Visible() || v.name.Text() != "Maya Kapoor" {
							failf("text update")
						}
					case "m5-status-image":
						if !v.fullShown || !v.caption.Visible() || v.caption.Text() != "New studio setup" {
							failf("image update")
						}
					}
					return true
				}},
			)...)
		})
	}
}

func TestStatusShotErrors(t *testing.T) {
	setupStatus(t)
	var err error
	shotStatus(nil, "", func(e error) { err = e })
	if err == nil {
		t.Fatal("no error without a host")
	}
	var errs []error
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"unknown sender", func(u *ui) bool {
			shotStatus(u.c.Host(), "000@s.whatsapp.net", func(e error) { errs = append(errs, e) })
			return true
		}},
		uiStep{"error", func(u *ui) bool { return len(errs) == 1 }},
		uiStep{"check", func(u *ui) bool {
			if errs[0] == nil {
				failf("no error for an unknown sender")
			}
			return true
		}},
	)...)
}

func TestStatusShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	setupStatus(t)
	for _, theme := range []string{"light", "dark"} {
		for _, name := range statusShotNames {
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
