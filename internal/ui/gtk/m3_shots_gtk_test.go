// M3 integration gallery (T12): the screenshots that need the fake's T6
// fixtures and a popover or a simulated receipt, which the CLI cannot take:
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestM3IntegrationShots

//go:build !race

package gtkui

import (
	"context"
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
	"github.com/lugvitc/whats4linux/internal/model"
)

// m3Shot is one integration gallery image: act starts the state on the
// open chat (done reports when it is ready), pop is the popover to
// composite (nil = none).
type m3Shot struct {
	file, theme, chat string
	act               func(t *testing.T, u *ui, fb *fake.Backend, done func(error))
	pop               func(u *ui) *gtk.Popover
}

func TestM3IntegrationShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	prev := emojiStatePath
	emojiStatePath = func(*Host) string { return "" }
	defer func() { emojiStatePath = prev }()
	mention := func(t *testing.T, u *ui, _ *fake.Backend, done func(error)) {
		u.c.Host().ComposerInsert("@")
		deadline := time.Now().Add(10 * time.Second)
		coreglib.TimeoutAdd(50, func() bool {
			p := u.chatView.input.popup
			for _, m := range p.members {
				if m.JID == fake.M3LIDMemberJID && p.visible() {
					done(nil)
					return false
				}
			}
			if time.Now().After(deadline) {
				done(fmt.Errorf("mention popup without the LID member (%d members)", len(p.members)))
				return false
			}
			return true
		})
	}
	ticks := func(t *testing.T, u *ui, fb *fake.Backend, done func(error)) {
		info, err := fb.GroupDetails(context.Background(), fake.M3GroupID)
		if err != nil {
			done(err)
			return
		}
		for _, mb := range info.Members {
			fb.SimulateReceipt(fake.M3GroupID, fake.M3MsgReceipts, mb.JID, model.StatusRead)
		}
		shotMessage(u.c.Host(), fake.M3GroupID, fake.M3MsgReceipts, func(model.Chat, model.Message) (func() bool, error) {
			return func() bool {
				m, ok := u.c.Host().Message(fake.M3GroupID, fake.M3MsgReceipts)
				return ok && m.Status == model.StatusRead
			}, nil
		}, done)
	}
	popup := func(u *ui) *gtk.Popover { return u.chatView.input.popup.popover }
	shots := []m3Shot{
		{"m3-mention-lid-light.png", "light", fake.M3GroupID, mention, popup},
		{"m3-group-ticks-light.png", "light", fake.M3GroupID, ticks, nil},
	}
	for _, sh := range shots {
		var err error
		for try := 0; try < 3; try++ {
			if err = runM3Shot(t, filepath.Join(dir, sh.file), sh); err == nil {
				break
			}
			t.Logf("%s: %v (retrying)", sh.file, err)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func runM3Shot(t *testing.T, path string, sh m3Shot) error {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m3", Seed: 1, AvatarDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	app := gtk.NewApplication(fmt.Sprintf("%s.m3shot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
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
		deadline := time.Now().Add(40 * time.Second)
		step := 0
		var settle time.Time
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = fmt.Errorf("timed out in step %d", step)
			case shotErr != nil:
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
				step = 3
				sh.act(t, u, fb, func(err error) {
					if err != nil {
						shotErr = err
						return
					}
					step, settle = 4, time.Now().Add(800*time.Millisecond)
				})
				return true
			case step == 3, time.Now().Before(settle):
				return true
			default:
				var pop *gtk.Popover
				if sh.pop != nil {
					pop = sh.pop(u)
				}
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
