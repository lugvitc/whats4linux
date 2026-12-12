// Screenshot harness for the states that need interaction (menus, the
// archived list, the mention popup). It runs the real UI on the fake
// backend and writes PNGs into $W4L_SHOTS_DIR; without it the test skips.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestSidebarShots
//
// It writes the milestone 2 gallery: the main list with the archived entry,
// the chat menu, the header menu (Log out) and the @mention popup in light
// and dark, and the archived list.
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

// shot is one gallery image: prepare runs once the chat list is shown,
// ready (optional) is polled until the state is on screen, and the
// returned popover (if any) is composited onto the window.
type shot struct {
	file, theme string
	prepare     func(u *ui)
	ready       func(u *ui) (*gtk.Popover, bool)
}

func TestSidebarShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	var shots []shot
	for _, theme := range []string{"light", "dark"} {
		shots = append(shots,
			shot{file: "m2-final-chatlist-archived-" + theme + ".png", theme: theme},
			shot{file: "m2-final-chatmenu-" + theme + ".png", theme: theme,
				ready: func(u *ui) (*gtk.Popover, bool) {
					u.sidebar.menu.popover.SetAutohide(false) // no input serial for a grab
					if !u.sidebar.OpenMenu(fake.GroupChatID) {
						t.Fatal("menu did not open")
					}
					return &u.sidebar.menu.popover.Popover, true
				}},
			shot{file: "m2-final-header-menu-" + theme + ".png", theme: theme,
				ready: func(u *ui) (*gtk.Popover, bool) {
					pop := u.sidebar.headerMenu.Popover()
					pop.SetAutohide(false)
					u.sidebar.headerMenu.Popup()
					return pop, pop.IsVisible()
				}},
			shot{file: "m2-final-mention-popup-" + theme + ".png", theme: theme,
				prepare: func(u *ui) { u.sidebar.Select(fake.GroupChatID) },
				ready: func(u *ui) (*gtk.Popover, bool) {
					k := u.chatView.input
					if !u.chatView.Loaded() {
						return nil, false
					}
					if k.text() == "" {
						k.buf.InsertAtCursor("Hi @")
					}
					return k.popup.popover, k.popup.visible()
				}},
		)
	}
	shots = append(shots, shot{file: "m2-final-archived-dark.png", theme: "dark",
		prepare: func(u *ui) {
			u.sidebar.ShowArchived(true)
			if !u.sidebar.Archived() {
				t.Fatal("archived view did not open")
			}
		}})
	for _, sh := range shots {
		runShot(t, filepath.Join(dir, sh.file), sh)
	}
}

func runShot(t *testing.T, path string, sh shot) {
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
				if sh.prepare != nil {
					sh.prepare(u)
				}
				step = 2
				return true
			case step == 2:
				if sh.ready != nil {
					p, ok := sh.ready(u)
					if !ok {
						return true
					}
					pop = p
				}
				step, settle = 3, time.Now().Add(600*time.Millisecond)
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
