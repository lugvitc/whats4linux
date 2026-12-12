// Screenshot actions of the chat info gallery. TestGalleryShotActions
// runs every action on the fake m5 scenario; TestGalleryShots also writes
// the PNGs (light and dark) into $W4L_SHOTS_DIR:
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestGalleryShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

var galleryShotNames = []string{"m5-gallery-preview", "m5-gallery-media", "m5-gallery-links", "m5-gallery-docs"}

func TestGalleryShotActions(t *testing.T) {
	setupGallery(t)
	for _, name := range galleryShotNames {
		if !slices.Contains(ScreenshotActions(), name) {
			t.Fatalf("%s not registered", name)
		}
	}
	tabs := map[string]model.GalleryKind{"m5-gallery-media": model.GalleryMedia,
		"m5-gallery-links": model.GalleryLinks, "m5-gallery-docs": model.GalleryDocs}
	for _, name := range galleryShotNames {
		t.Run(name, func(t *testing.T) {
			var finished bool
			var shotErr error
			runUISteps(t, newM5(t), Options{}, steps(
				stepLoaded, stepSelf,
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
					s := galleryOf(u)
					if s == nil || len(s.tiles) != galleryPreviewCount {
						failf("%s: strip", name)
						return true
					}
					k, ok := tabs[name]
					if !ok {
						if s.page != nil {
							failf("preview opened the page")
						}
						return true
					}
					if s.page == nil || !s.page.settled(k) {
						failf("%s: page not settled", name)
					}
					return true
				}},
			)...)
		})
	}
}

func TestGalleryShotErrors(t *testing.T) {
	setupGallery(t)
	var errs []error
	fb := newM5(t)
	// Group details load (GroupService) but there is no MediaGallery: the
	// actions report an error instead of hanging.
	b := struct {
		model.Backend
		model.GroupService
	}{bareBackend{fb}, fb}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"preview", func(u *ui) bool {
			extensions.shots["m5-gallery-preview"](u.c.Host(), func(err error) { errs = append(errs, err) })
			return true
		}},
		uiStep{"preview error", func(u *ui) bool { return len(errs) == 1 }},
		uiStep{"media", func(u *ui) bool {
			extensions.shots["m5-gallery-media"](u.c.Host(), func(err error) { errs = append(errs, err) })
			return true
		}},
		uiStep{"media error", func(u *ui) bool { return len(errs) == 2 }},
		uiStep{"check", func(u *ui) bool {
			for _, err := range errs {
				if err == nil {
					failf("no error")
				}
			}
			return true
		}},
	)...)
}

func TestGalleryShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	setupGallery(t)
	for _, theme := range []string{"light", "dark"} {
		for _, name := range galleryShotNames {
			path := filepath.Join(dir, fmt.Sprintf("%s-%s.png", name, theme))
			fb := newM5(t)
			app := gtk.NewApplication(fmt.Sprintf("%s.shot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
			exit := 0
			var buildErr error
			app.ConnectActivate(func() {
				u, err := newUI(app, fb, Options{Theme: theme, Page: PageMain, Width: shotW, Height: shotH,
					Screenshot: path, Show: name}, &exit)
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
}
