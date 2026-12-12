// Screenshot harness for the media bubbles (M4 Task 2). It runs the real
// UI on the fake "m4" scenario and writes PNGs into $W4L_SHOTS_DIR;
// without it the test skips.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestM4MediaShots
//
// m4-chat-media-*: Leo Park's chat scrolled to the pictures (landscape,
// portrait, tiny image, still and animated stickers) and its bottom (GIF,
// video, audio and document placeholders); m4-group-states-*: the Photo
// Club group with Remote, Downloading 40 %, Failed, Expired and a remote
// image without a preview (auto-download off so Remote stays remote).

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

type mediaShot struct {
	file, theme string
	chat, jump  string // jump: message to scroll to ("" = the bottom)
	autoOff     bool
}

func TestM4MediaShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var shots []mediaShot
	for _, theme := range []string{"light", "dark"} {
		shots = append(shots,
			mediaShot{file: "m4-chat-media-" + theme + ".png", theme: theme, chat: fake.M4ChatID, jump: fake.M4MsgImageTiny},
			mediaShot{file: "m4-chat-media-bottom-" + theme + ".png", theme: theme, chat: fake.M4ChatID},
			mediaShot{file: "m4-group-states-" + theme + ".png", theme: theme, chat: fake.M4GroupID, jump: fake.M4MsgDownloading, autoOff: true},
			mediaShot{file: "m4-group-states-bottom-" + theme + ".png", theme: theme, chat: fake.M4GroupID, autoOff: true},
		)
	}
	for _, sh := range shots {
		runMediaShot(t, filepath.Join(dir, sh.file), sh)
	}
}

func runMediaShot(t *testing.T, path string, sh mediaShot) {
	t.Helper()
	prevAuto := mediaAutoDownload
	mediaAutoDownload = !sh.autoOff
	defer func() { mediaAutoDownload = prevAuto }()
	fb, err := fake.New(fake.Options{Scenario: "m4", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	app := gtk.NewApplication(AppID+".m4shots", gio.ApplicationNonUnique)
	exit := 0
	var shotErr error
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: sh.theme, Page: PageMain, Width: shotW, Height: shotH, SelectChat: sh.chat}, &exit)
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
		deadline := time.Now().Add(20 * time.Second)
		step, streak := 0, 0
		var settle time.Time
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = os.ErrDeadlineExceeded
				app.Quit()
				return false
			case step == 0:
				if !u.chatsLoaded || u.chatView.ChatID() != sh.chat || !u.chatView.Loaded() {
					return true
				}
				if sh.jump != "" {
					h.JumpToMessage(sh.chat, sh.jump, nil)
				}
				step, settle = 1, time.Now().Add(400*time.Millisecond)
				return true
			case step == 1:
				if time.Now().Before(settle) {
					return true
				}
				if mediaReady(h) {
					streak++
				} else {
					streak = 0
				}
				if streak < 3 {
					return true
				}
				// Past the 1.5 s jump highlight; a sticker may still animate.
				step, settle = 2, time.Now().Add(1700*time.Millisecond)
				return true
			case time.Now().Before(settle):
				return true
			}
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
