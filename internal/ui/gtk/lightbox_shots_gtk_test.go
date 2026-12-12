// Screenshot harness of the lightbox (M4 Task 6). TestLightboxShotActions
// runs every action on the fake m4 scenario; TestLightboxShots also
// writes the PNGs into $W4L_SHOTS_DIR (without it the test skips):
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestLightboxShots
//
// m4-lightbox-{light,dark} (M4MsgImage), m4-lightbox-zoom-light (2×),
// m4-lightbox-portrait-light, m4-lightbox-video-dark (the poster).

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
)

func TestLightboxShotActions(t *testing.T) {
	registerLightboxForTest(t)
	for _, name := range []string{"lightbox", "lightbox-zoom", "lightbox-portrait", "lightbox-video"} {
		t.Run(name, func(t *testing.T) {
			var finished bool
			var shotErr error
			runUISteps(t, lbFake(t), Options{SelectChat: shotM4ChatID}, steps(
				stepLoaded,
				uiStep{"run", func(u *ui) bool {
					extensions.shots[name](u.c.Host(), func(err error) { finished, shotErr = true, err })
					return true
				}},
				uiStep{"done", func(u *ui) bool { return finished }},
				uiStep{"state", func(u *ui) bool {
					lb := lightboxSlotOf(u.c.host()).cur
					switch {
					case shotErr != nil:
						failf("%s: %v", name, shotErr)
					case lb == nil || u.fullPages.top() != lightboxPageID:
						failf("%s: no lightbox page", name)
					case name == "lightbox-zoom" && !fnear(lb.z.Scale, 2):
						failf("zoom %v", lb.z.Scale)
					case name == "lightbox-video" && (!lb.play.Visible() || lb.video != nil):
						failf("video poster")
					case name != "lightbox-video" && !lb.full:
						failf("%s: no full picture", name)
					}
					return true
				}},
			)...)
		})
	}
	// An unknown message fails the action.
	var shotErr error
	finished := false
	runUISteps(t, lbFake(t), Options{}, steps(stepLoaded,
		uiStep{"run", func(u *ui) bool {
			shotLightbox(u.c.host(), shotM4ChatID, "missing", 1, func(err error) { finished, shotErr = true, err })
			return true
		}},
		uiStep{"done", func(u *ui) bool { return finished }},
	)...)
	if shotErr == nil {
		t.Fatal("missing message did not fail")
	}
}

func TestLightboxShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	registerLightboxForTest(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct{ file, theme, show string }{
		{"m4-lightbox-light.png", "light", "lightbox"},
		{"m4-lightbox-dark.png", "dark", "lightbox"},
		{"m4-lightbox-zoom-light.png", "light", "lightbox-zoom"},
		{"m4-lightbox-portrait-light.png", "light", "lightbox-portrait"},
		{"m4-lightbox-video-dark.png", "dark", "lightbox-video"},
	} {
		path := filepath.Join(dir, s.file)
		fb := lbFake(t)
		app := gtk.NewApplication(fmt.Sprintf("%s.lbshot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
		exit := 0
		var buildErr error
		app.ConnectActivate(func() {
			u, err := newUI(app, fb, Options{Theme: s.theme, Page: PageMain, Width: shotW, Height: shotH,
				SelectChat: shotM4ChatID, Screenshot: path, Show: s.show}, &exit)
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
