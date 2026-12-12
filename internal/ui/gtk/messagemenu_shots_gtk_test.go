// Screenshot actions of the message menu, the delete dialog and the
// message info panel. TestMessageMenuShotActions runs every action on the
// fake m3 scenario; TestMessageMenuShots also writes the PNGs into
// $W4L_SHOTS_DIR (the menu popover is composited, see captureWithPopover):
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestMessageMenuShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

func TestMessageMenuShotActions(t *testing.T) {
	setupMenu(t)
	for _, name := range []string{"m3-menu", "m3-delete", "m3-msginfo", "m3-msginfo-direct"} {
		t.Run(name, func(t *testing.T) {
			var finished bool
			var shotErr error
			runUISteps(t, newM3(t), Options{}, steps(
				stepLoaded,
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
					switch name {
					case "m3-menu":
						w := boundRowOf(u.c.Host(), fake.M3MsgOwnRecent)
						if w == nil || !w.menu.shown || w.menu.popover == nil {
							failf("menu not open")
						}
					case "m3-delete":
						if u.fullPages.top() != deletePageID || dialogOf(u) == nil {
							failf("no delete dialog")
						}
					default:
						if p := infoPanelOf(u); p == nil || !p.loaded {
							failf("no message info")
						}
					}
					return true
				}},
			)...)
		})
	}
}

func TestMessageMenuShotErrors(t *testing.T) {
	setupMenu(t)
	var errs []error
	run := func(name string, n int) []uiStep {
		return []uiStep{
			{"run " + name, func(u *ui) bool {
				extensions.shots[name](u.c.Host(), func(err error) { errs = append(errs, err) })
				return true
			}},
			{"error " + name, func(u *ui) bool { return len(errs) == n }},
		}
	}
	runUISteps(t, bareBackend{newM3(t)}, Options{}, steps(
		stepLoaded,
		run("m3-delete", 1),
		run("m3-msginfo", 2),
		uiStep{"unknown message", func(u *ui) bool {
			shotMessage(u.c.Host(), shotM3DirectID, "no-such-message", nil, func(err error) { errs = append(errs, err) })
			return true
		}},
		uiStep{"error unknown", func(u *ui) bool { return len(errs) == 3 }},
		uiStep{"check", func(u *ui) bool {
			for _, err := range errs {
				if err == nil {
					failf("no error without MessageActions")
				}
			}
			return true
		}},
	)...)
}

// menuShot is one gallery image of the message menu features.
type menuShot struct{ file, action, theme string }

func TestMessageMenuShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	setupMenu(t)
	var shots []menuShot
	for _, theme := range []string{"light", "dark"} {
		shots = append(shots,
			menuShot{"m3-menu-" + theme + ".png", "m3-menu", theme},
			menuShot{"m3-delete-dialog-" + theme + ".png", "m3-delete", theme},
			menuShot{"m3-msginfo-group-" + theme + ".png", "m3-msginfo", theme},
			menuShot{"m3-msginfo-direct-" + theme + ".png", "m3-msginfo-direct", theme},
		)
	}
	for _, sh := range shots {
		runMenuShot(t, filepath.Join(dir, sh.file), sh)
	}
}

// runMenuShot runs sh.action on the m3 fake and captures the window (with
// the open message menu composited).
func runMenuShot(t *testing.T, path string, sh menuShot) {
	t.Helper()
	fb := newM3(t)
	app := gtk.NewApplication(fmt.Sprintf("%s.menushot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
	exit := 0
	var shotErr error
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: sh.theme, Page: PageMain, Width: shotW, Height: shotH}, &exit)
		if err != nil {
			shotErr = err
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(shotW, shotH)
		deadline := time.Now().Add(30 * time.Second)
		started, finished := false, false
		var settle time.Time
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = os.ErrDeadlineExceeded
			case shotErr != nil:
			case !u.chatsLoaded:
				return true
			case !started:
				started = true
				extensions.shots[sh.action](u.c.Host(), func(err error) {
					finished, shotErr = true, err
					settle = time.Now().Add(700 * time.Millisecond)
				})
				return true
			case !finished || time.Now().Before(settle):
				return true
			default:
				// The menu is composited onto the pages; the other states
				// (dialog page, side panel) are on the window surface.
				capture := func() error { return saveWidgetPNG(u.surface, shotW, shotH, path) }
				if w := boundRowOf(u.c.Host(), fake.M3MsgOwnRecent); sh.action == "m3-menu" && w != nil {
					capture = func() error { return captureWithPopover(u, w.menu.popover, path) }
				}
				tries := 0
				u.pages.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
					shotErr = capture()
					if shotErr != nil && tries < 30 {
						tries++
						u.pages.QueueDraw()
						return true
					}
					app.Quit()
					return false
				})
				u.pages.QueueDraw()
				return false
			}
			app.Quit()
			return false
		})
	})
	if status := app.Run(nil); status != 0 || exit != 0 {
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if shotErr != nil {
		t.Fatalf("%s: %v", path, shotErr)
	}
	t.Logf("wrote %s", path)
}
