// Reactions pill and reactor list gallery (M3 Task 9), on the fake "m3"
// scenario through the registered screenshot actions (see
// emoji_shots_gtk_test.go). Without $W4L_SHOTS_DIR it skips:
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestReactionShots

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

func detailsPop(h *Host) *gtk.Popover {
	if d := openDetails(h); d != nil {
		return d.pop
	}
	return nil
}

func TestReactionShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	prev := emojiStatePath
	emojiStatePath = func(*Host) string { return "" }
	defer func() { emojiStatePath = prev }()
	if fake.M3MsgReacted != shotMsgReacted || fake.M3MsgReactedMany != shotMsgReactedMny || fake.M3GroupID != shotM3GroupID {
		t.Fatal("screenshot targets out of step with the fake fixtures")
	}
	shots := []emojiShot{
		{"m3-reactions-light.png", "light", fake.M3GroupID, shotReactions, detailsPop},
		{"m3-reactions-dark.png", "dark", fake.M3GroupID, shotReactions, detailsPop},
		{"m3-reactions-many-light.png", "light", fake.M3GroupID, shotReactionsMany, detailsPop},
	}
	for _, sh := range shots {
		var err error
		for try := 0; try < 3; try++ {
			if err = runReactionShot(t, filepath.Join(dir, sh.file), sh); err == nil {
				break
			}
			t.Logf("%s: %v (retrying)", sh.file, err)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// runReactionShot is runEmojiShot for asynchronous screenshot actions:
// it waits for the action's done, then for the popover to be shown, and
// looks the popover up at capture time, right after a paint.
func runReactionShot(t *testing.T, path string, sh emojiShot) error {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m3", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	app := gtk.NewApplication(fmt.Sprintf("%s.rshot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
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
		step, acted := 0, false
		var actErr error
		var settle time.Time
		coreglib.TimeoutAdd(50, func() bool {
			h := u.c.Host()
			switch {
			case time.Now().After(deadline):
				shotErr = fmt.Errorf("timed out in step %d", step)
			case step == 0:
				if u.chatsLoaded {
					u.sidebar.Select(sh.chat)
					step = 1
				}
				return true
			case step == 1:
				if u.chatView.ChatID() == sh.chat && u.chatView.Loaded() {
					step, settle = 2, time.Now().Add(800*time.Millisecond)
				}
				return true
			case step == 2:
				if time.Now().Before(settle) {
					return true
				}
				extensions.shots[sh.action](h, func(err error) { acted, actErr = true, err })
				step = 3
				return true
			case step == 3:
				if !acted {
					return true
				}
				if actErr != nil {
					shotErr = actErr
					break
				}
				if pop := sh.pop(h); pop == nil || !pop.IsVisible() || !pop.Mapped() || pop.Width() == 0 {
					return true
				}
				step, settle = 4, time.Now().Add(800*time.Millisecond)
				return true
			case time.Now().Before(settle):
				return true
			default:
				// Capture right after a paint, when the render nodes are
				// fresh (the timeline may still repaint while it settles).
				tries, finished := 0, false
				fc := gdk.BaseFrameClock(u.window.FrameClock())
				var sig coreglib.SignalHandle
				sig = fc.ConnectAfterPaint(func() {
					if finished {
						return
					}
					shotErr = captureWithPopover(u, sh.pop(h), path)
					if shotErr != nil && tries < 60 {
						tries++
						u.pages.QueueDraw()
						return
					}
					finished = true
					fc.HandlerDisconnect(sig)
					app.Quit()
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
