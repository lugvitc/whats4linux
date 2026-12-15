// Screenshot actions and gallery of the attachment flow (M4 Task 7).
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestAttachShots
//
// writes m4-attach-menu-{light,dark}.png, m4-attach-image-{light,dark}.png,
// m4-attach-document-light.png and m4-attach-drop-dark.png.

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
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestAttachShotFixtureIDs(t *testing.T) {
	if attachShotChatID != fake.M4ChatID || attachShotImage != fake.M4MsgImage || attachShotDoc != fake.M4MsgDoc {
		t.Fatal("attach shot IDs out of step with the m4 fixtures")
	}
}

func TestAttachShotActions(t *testing.T) {
	withCacheDir(t)
	fb := m4Fake(t, 20*time.Millisecond)
	results := map[string][]error{}
	run := func(name string) uiStep {
		return uiStep{"run " + name, func(u *ui) bool {
			extensions.shots[name](u.c.host(), func(err error) { results[name] = append(results[name], err) })
			return true
		}}
	}
	wait := func(name string, check func(u *ui) bool) uiStep {
		return uiStep{"done " + name, func(u *ui) bool {
			if len(results[name]) == 0 {
				return false
			}
			if err := results[name][0]; err != nil {
				failf("%s: %v", name, err)
			}
			if check != nil && !check(u) {
				failf("%s: state not reached", name)
			}
			return true
		}}
	}
	staged := func(u *ui) (stagedItem, bool) {
		b := attachmentBatchOf(u.c.host()).cur
		if b == nil || len(b.files) == 0 {
			return stagedItem{}, false
		}
		return b.files[b.selected].item, true
	}
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		run("attach-menu"),
		wait("attach-menu", func(u *ui) bool {
			ok := u.chatView.input.attach.Popover().Mapped() && u.chatView.ChatID() == fake.M4ChatID
			u.chatView.input.attach.Popdown()
			return ok
		}),
		run("attach-image"),
		wait("attach-image", func(u *ui) bool {
			it, ok := staged(u)
			return ok && it.Att.Kind == model.KindImage && u.chatView.input.text() == "Look at this"
		}),
		run("attach-document"),
		wait("attach-document", func(u *ui) bool {
			it, ok := staged(u)
			return ok && it.Att.Kind == model.KindDocument && it.Att.FileName != ""
		}),
		run("attach-drop"),
		wait("attach-drop", func(u *ui) bool { return u.c.host().ChatArea().HasCSSClass(dropActiveClass) }),
		// Sending the staged document through the fake echoes a bubble.
		uiStep{"send", func(u *ui) bool { attachmentBatchOf(u.c.host()).cur.sendAll(); return true }},
		uiStep{"sent", func(u *ui) bool {
			_, ok := staged(u)
			return !ok && !u.chatView.input.held && len(u.chatView.ctl.uploads) == 0
		}},
	)...)
}

func TestAttachShotErrors(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerAttachExtensions()
	c := mediaContext(&stubBackend{})
	var errs []error
	extensions.shots["attach-image"](c.host(), func(err error) { errs = append(errs, err) })
	extensions.shots["attach-menu"](c.host(), func(err error) { errs = append(errs, err) })
	if len(errs) != 2 || errs[0] == nil || errs[1] == nil {
		t.Fatalf("errors %v", errs)
	}
}

func TestAttachShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	withCacheDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sh := range []struct{ action, theme string }{
		{"attach-menu", "light"}, {"attach-menu", "dark"},
		{"attach-image", "light"}, {"attach-image", "dark"},
		{"attach-document", "light"}, {"attach-drop", "dark"},
	} {
		runAttachShot(t, filepath.Join(dir, fmt.Sprintf("m4-%s-%s.png", sh.action, sh.theme)), sh.action, sh.theme)
	}
}

// runAttachShot runs action on the m4 fake and captures the window (with
// the attach menu composited when it is open; a popover is its own
// surface).
func runAttachShot(t *testing.T, path, action, theme string) {
	t.Helper()
	fb := m4Fake(t, 50*time.Millisecond)
	app := gtk.NewApplication(fmt.Sprintf("%s.attachshot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
	exit := 0
	var shotErr error
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: theme, Page: PageMain, Width: shotW, Height: shotH}, &exit)
		if err != nil {
			shotErr = err
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(shotW, shotH)
		started, finished := false, false
		var settle time.Time
		deadline := time.Now().Add(20 * time.Second)
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = os.ErrDeadlineExceeded
			case !u.chatsLoaded:
				return true
			case !started:
				started = true
				extensions.shots[action](u.c.host(), func(err error) {
					shotErr, finished = err, true
					settle = time.Now().Add(700 * time.Millisecond)
				})
				return true
			case !finished || time.Now().Before(settle):
				return true
			}
			if shotErr != nil {
				app.Quit()
				return false
			}
			var pop *gtk.Popover
			if k := u.chatView.input; k.attach != nil && k.attach.Popover().IsVisible() {
				pop = k.attach.Popover()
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
