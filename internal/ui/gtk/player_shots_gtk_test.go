// Screenshot harness for the media player (M4 Task 4). It runs the real UI
// on the fake "m4" scenario and writes PNGs into $W4L_SHOTS_DIR; without
// it the test skips.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestM4PlayerShots
//
// m4-player-*: Leo Park's chat scrolled to the GIF, with the GIF rested
// on its first frame (gif-first-frame), the video placeholder, the voice
// note paused half-way (audio-paused-mid) and the audio file.

//go:build !race

package gtkui

import (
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

func TestM4PlayerShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, theme := range []string{"light", "dark"} {
		runPlayerShot(t, filepath.Join(dir, "m4-player-"+theme+".png"), theme)
	}
}

func runPlayerShot(t *testing.T, path, theme string) {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m4", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	app := gtk.NewApplication(AppID+".m4playershots", gio.ApplicationNonUnique)
	exit := 0
	var shotErr error
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: theme, Page: PageMain, Width: shotW, Height: shotH, SelectChat: fake.M4ChatID}, &exit)
		if err != nil {
			shotErr = err
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(shotW, shotH)
		h := u.c.host()
		fail := func(err error) {
			shotErr = err
			app.Quit()
		}
		capture := func() {
			tries := 0
			u.pages.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
				shotErr = saveWidgetPNG(u.pages, shotW, shotH, path)
				if shotErr != nil && tries < 30 {
					tries++
					u.pages.QueueDraw()
					return true
				}
				app.Quit()
				return false
			})
			u.pages.QueueDraw()
		}
		deadline := time.Now().Add(20 * time.Second)
		coreglib.TimeoutAdd(50, func() bool {
			if time.Now().After(deadline) {
				fail(os.ErrDeadlineExceeded)
				return false
			}
			if !u.chatsLoaded || u.chatView.ChatID() != fake.M4ChatID || !u.chatView.Loaded() {
				return true
			}
			h.JumpToMessage(fake.M4ChatID, fake.M4MsgGIF, func(bool) {
				coreglib.TimeoutAdd(1700, func() bool { // past the jump highlight
					extensions.shots["gif-first-frame"](h, func(err error) {
						if err != nil {
							fail(err)
							return
						}
						extensions.shots["audio-paused-mid"](h, func(err error) {
							if err != nil {
								fail(err)
								return
							}
							waitMediaReady(h, 5*time.Second, func(err error) {
								if err != nil {
									fail(err)
									return
								}
								capture()
							})
						})
					})
					return false
				})
			})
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
