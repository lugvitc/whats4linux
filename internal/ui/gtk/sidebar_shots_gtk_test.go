// Screenshot harness for the chat list states that need interaction (the
// chat context menu, the archived list). It runs the real UI on the fake
// backend and writes PNGs into $W4L_SHOTS_DIR; without it the test skips.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestSidebarShots
//
// A popover is a separate surface, so the capture composites the open menu
// onto the window image at the popup's position.

//go:build !race

package gtkui

import (
	"image"
	"image/draw"
	"image/png"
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

const shotW, shotH = 1280, 800

func TestSidebarShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	shots := []struct {
		file, theme string
		prepare     func(u *ui) *gtk.Popover // returns the popover to composite
	}{
		{"m2-chatmenu-light.png", "light", func(u *ui) *gtk.Popover {
			u.sidebar.menu.popover.SetAutohide(false) // no input serial for a grab
			if !u.sidebar.OpenMenu(fake.GroupChatID) {
				t.Fatal("menu did not open")
			}
			return &u.sidebar.menu.popover.Popover
		}},
		{"m2-chatlist-archived-entry-light.png", "light", func(u *ui) *gtk.Popover { return nil }},
		{"m2-archived-dark.png", "dark", func(u *ui) *gtk.Popover {
			u.sidebar.ShowArchived(true)
			if !u.sidebar.Archived() {
				t.Fatal("archived view did not open")
			}
			return nil
		}},
	}
	for _, sh := range shots {
		runShot(t, filepath.Join(dir, sh.file), sh.theme, sh.prepare)
	}
}

func runShot(t *testing.T, path, theme string, prepare func(*ui) *gtk.Popover) {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	app := gtk.NewApplication(AppID+".shots", gio.ApplicationNonUnique)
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
		deadline := time.Now().Add(20 * time.Second)
		step := 0
		var pop *gtk.Popover
		var settle time.Time
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = os.ErrDeadlineExceeded
			case step == 0:
				if !u.chatsLoaded || len(boundRows(u.sidebar)) < 8 {
					return true
				}
				step, settle = 1, time.Now().Add(400*time.Millisecond)
				return true
			case step == 1:
				if time.Now().Before(settle) {
					return true
				}
				pop = prepare(u)
				step, settle = 2, time.Now().Add(600*time.Millisecond)
				return true
			case time.Now().Before(settle):
				return true
			default:
				// Capture right after a frame's layout pass (a pending
				// resize makes the widget paintable empty); retry a few
				// frames.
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
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if shotErr != nil {
		t.Fatalf("%s: %v", path, shotErr)
	}
	t.Logf("wrote %s", path)
}

// captureWithPopover renders the window, then pop (if any) at its popup
// position, into one PNG.
func captureWithPopover(u *ui, pop *gtk.Popover, path string) error {
	tmp := filepath.Dir(path)
	base := filepath.Join(tmp, ".base.png")
	defer os.Remove(base)
	if err := saveWidgetPNG(u.pages, shotW, shotH, base); err != nil {
		return err
	}
	img, err := readShotPNG(base)
	if err != nil {
		return err
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, image.Point{}, draw.Src)
	if pop != nil && pop.IsVisible() {
		popPath := filepath.Join(tmp, ".popover.png")
		defer os.Remove(popPath)
		if err := saveWidgetPNG(pop, pop.Width(), pop.Height(), popPath); err != nil {
			return err
		}
		pimg, err := readShotPNG(popPath)
		if err != nil {
			return err
		}
		popup := &gdk.Popup{Surface: *gdk.BaseSurface(pop.NativeSurface.Surface())}
		px, py := pop.NativeSurface.SurfaceTransform()
		wx, wy := u.window.NativeSurface.SurfaceTransform()
		at := image.Pt(popup.PositionX()+int(px-wx), popup.PositionY()+int(py-wy))
		draw.Draw(out, pimg.Bounds().Add(at), pimg, image.Point{}, draw.Over)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, out); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func readShotPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}
