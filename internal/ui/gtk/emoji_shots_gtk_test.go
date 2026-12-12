// Emoji tray and reaction picker gallery (M3 Task 10). Like
// sidebar_shots_gtk_test.go it runs the real UI, here on the fake "m3"
// scenario, opens the popover through the registered screenshot actions
// and composites it onto the window image. Without $W4L_SHOTS_DIR it
// skips:
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestEmojiShots
//
// W4L_SHOTS_ONLY=<substring> takes only the matching files.

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// emojiShot is one gallery image: action names the screenshot action
// run once the chat is loaded; pop returns the popover it opened.
type emojiShot struct {
	file, theme, chat, action string
	pop                       func(h *Host) *gtk.Popover
}

func composerPop(h *Host) *gtk.Popover {
	if b := composerEmojiButton(h); b != nil {
		return b.pop
	}
	return nil
}

func reactPop(h *Host) *gtk.Popover { return reactionPickerOf(h).pop }

func TestEmojiShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	prev := emojiStatePath
	emojiStatePath = func(*Host) string { return "" }
	defer func() { emojiStatePath = prev }()
	var shots []emojiShot
	for _, theme := range []string{"light", "dark"} {
		shots = append(shots,
			emojiShot{"m3-emoji-tray-" + theme + ".png", theme, fake.M3DirectID, "m3-emoji", composerPop},
			emojiShot{"m3-reaction-picker-" + theme + ".png", theme, fake.M3GroupID, "m3-react", reactPop},
		)
	}
	shots = append(shots,
		emojiShot{"m3-emoji-search-light.png", "light", fake.M3DirectID, "m3-emoji-search", composerPop},
		emojiShot{"m3-emoji-tones-light.png", "light", fake.M3DirectID, "m3-emoji-tones", composerPop},
		emojiShot{"m3-reaction-picker-full-light.png", "light", fake.M3GroupID, "m3-react-full", reactPop},
	)
	only := os.Getenv("W4L_SHOTS_ONLY") // substring of the file names to take
	for _, sh := range shots {
		if only != "" && !strings.Contains(sh.file, only) {
			continue
		}
		// A busy compositor sometimes hands back an empty popover surface:
		// retry the shot.
		var err error
		for try := 0; try < 3; try++ {
			if err = runEmojiShot(t, filepath.Join(dir, sh.file), sh); err == nil {
				break
			}
			t.Logf("%s: %v (retrying)", sh.file, err)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func runEmojiShot(t *testing.T, path string, sh emojiShot) error {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m3", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	app := gtk.NewApplication(fmt.Sprintf("%s.eshot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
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
		deadline := time.Now().Add(30 * time.Second)
		step := 0
		var pop *gtk.Popover
		var settle time.Time
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = fmt.Errorf("timed out in step %d", step)
			case step == 0:
				if !u.chatsLoaded {
					return true
				}
				u.sidebar.Select(sh.chat)
				step = 1
				return true
			case step == 1:
				if u.chatView.ChatID() != sh.chat || !u.chatView.Loaded() {
					return true
				}
				step, settle = 2, time.Now().Add(800*time.Millisecond)
				return true
			case step == 2:
				if time.Now().Before(settle) {
					return true
				}
				h := u.c.Host()
				var actErr error
				extensions.shots[sh.action](h, func(err error) { actErr = err })
				if actErr != nil {
					shotErr = actErr
					break
				}
				pop = sh.pop(h)
				step, settle = 3, time.Now().Add(800*time.Millisecond)
				return true
			case time.Now().Before(settle):
				return true
			default:
				tries := 0
				u.pages.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
					shotErr = captureWithPopover(u, pop, path)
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
		return fmt.Errorf("app exit %d/%d", status, exit)
	}
	if shotErr != nil {
		return fmt.Errorf("%s: %w", path, shotErr)
	}
	t.Logf("wrote %s", path)
	return nil
}
