// GTK display tests of gallery thumbnails with media shaped like a real
// account's history (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// writeGalleryPNG writes a w×h PNG and returns its path.
func writeGalleryPNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	p := filepath.Join(t.TempDir(), "full.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return p
}

// realShapedStub is a gallery like the real account's "whatsapp linux"
// group: no message has an embedded thumbnail (message_media.thumbnail is
// NULL, so MediaThumbnail returns ""), almost nothing is downloaded.
// healed makes "img-neterr" downloadable (a bubble downloaded it).
var healed atomic.Bool

func realShapedStub(t *testing.T, file string) *galleryStub {
	healed.Store(false)
	s := newGalleryStub(newM5(t), fake.M5GroupID, 0, 0, 0)
	at := time.Now().Add(-time.Hour)
	add := func(id string, kind model.MessageKind, md model.Media) {
		at = at.Add(-time.Minute)
		s.items[model.GalleryMedia] = append(s.items[model.GalleryMedia],
			model.Message{ID: id, ChatID: fake.M5GroupID, Kind: kind, At: at, Media: &md})
	}
	add("img-remote", model.KindImage, model.Media{Mime: "image/jpeg", State: model.MediaRemote})
	add("img-ready", model.KindImage, model.Media{Mime: "image/png", State: model.MediaReady, LocalPath: file})
	add("vid-remote", model.KindVideo, model.Media{Mime: "video/mp4", State: model.MediaRemote, Duration: 7 * time.Second})
	add("img-gone", model.KindImage, model.Media{Mime: "image/jpeg", State: model.MediaRemote})
	add("img-neterr", model.KindImage, model.Media{Mime: "image/jpeg", State: model.MediaRemote})
	add("img-expired", model.KindImage, model.Media{Mime: "image/jpeg", State: model.MediaExpired})
	add("img-cancel", model.KindImage, model.Media{Mime: "image/jpeg", State: model.MediaRemote})
	s.fetch = func(id string) (model.Media, error) {
		switch id {
		case "img-neterr":
			if !healed.Load() {
				return model.Media{}, errors.New("stub: network down")
			}
			return model.Media{Mime: "image/png", State: model.MediaReady, LocalPath: file}, nil
		case "img-remote", "img-ready":
			return model.Media{Mime: "image/png", State: model.MediaReady, LocalPath: file}, nil
		case "img-gone":
			return model.Media{}, model.ErrExpired
		case "img-cancel":
			return model.Media{}, context.Canceled
		case "img-nofile":
			return model.Media{State: model.MediaReady}, nil
		}
		return model.Media{}, errors.New("stub: network down")
	}
	return s
}

// tilesSettled waits until every bound tile of v left the loading state.
func tilesSettled(v *galleryTabView, n int) bool {
	tiles := boundTiles(v)
	if len(tiles) < n {
		return false
	}
	for _, tl := range tiles {
		if tl.state == galleryThumbLoading {
			return false
		}
	}
	return true
}

func TestGalleryThumbnailsLikeRealAccount(t *testing.T) {
	setupGallery(t)
	file := writeGalleryPNG(t, 640, 480)
	stub := realShapedStub(t, file)
	n := len(stub.items[model.GalleryMedia])
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPage(model.GalleryMedia),
		uiStep{"tiles settled", func(u *ui) bool { return tilesSettled(pageOf(u).views[model.GalleryMedia], n) }},
		uiStep{"states", func(u *ui) bool {
			tiles := boundTiles(pageOf(u).views[model.GalleryMedia])
			want := map[string]galleryThumbState{
				"img-remote":  galleryThumbShown, // auto-downloaded like its bubble
				"img-ready":   galleryThumbShown, // the downloaded file at tile size
				"vid-remote":  galleryThumbNone,  // no preview exists: the video icon
				"img-gone":    galleryThumbExpired,
				"img-neterr":  galleryThumbFailed,
				"img-expired": galleryThumbExpired,
				"img-cancel":  galleryThumbNone,
			}
			for id, st := range want {
				tl := tiles[id]
				if tl.state != st {
					failf("%s: state %d, want %d", id, tl.state, st)
					return true
				}
				bad := st == galleryThumbFailed || st == galleryThumbExpired
				if tl.hasThumb != (st == galleryThumbShown) || tl.broken.Visible() != bad || tl.root.HasCSSClass("loading") ||
					tl.root.HasCSSClass("failed") != bad {
					failf("%s: thumb %v broken %v", id, tl.hasThumb, tl.broken.Visible())
				}
			}
			if !tiles["vid-remote"].video.Visible() || tiles["vid-remote"].image.Visible() {
				failf("video without a preview: no video icon")
			}
			if tip := tiles["img-gone"].root.TooltipText(); !strings.HasSuffix(tip, "Media expired") {
				failf("expired tooltip %q", tip)
			}
			if tip := tiles["img-neterr"].root.TooltipText(); !strings.HasSuffix(tip, "Couldn't load the preview") {
				failf("failed tooltip %q", tip)
			}
			// Videos are never downloaded for a preview; an expired
			// image is not asked for again.
			got := stub.fetches()
			for _, id := range []string{"vid-remote", "img-expired"} {
				if slices.Contains(got, id) {
					failf("fetched %s", id)
				}
			}
			for _, id := range []string{"img-remote", "img-ready", "img-gone", "img-neterr"} {
				if !slices.Contains(got, id) {
					failf("did not fetch %s (%v)", id, got)
				}
			}
			return true
		}},
		uiStep{"download from a bubble updates the tile", func(u *ui) bool {
			p := pageOf(u)
			v := p.views[model.GalleryMedia]
			md := model.Media{Mime: "image/png", State: model.MediaReady, LocalPath: file}
			healed.Store(true)
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMediaProgress, ChatID: fake.M5GroupID,
				MessageIDs: []string{"img-neterr"}, Media: &model.Media{State: model.MediaDownloading, Progress: 30}})
			if v.rev["img-neterr"] != 0 {
				failf("progress rebound the tile")
			}
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMediaProgress, ChatID: fake.M5GroupID,
				MessageIDs: []string{"img-neterr"}, Media: &md})
			if v.rev["img-neterr"] != 1 {
				failf("ready file not applied")
			}
			return true
		}},
		uiStep{"tile shows the file", func(u *ui) bool {
			tl := boundTiles(pageOf(u).views[model.GalleryMedia])["img-neterr"]
			return tl != nil && tl.state == galleryThumbShown
		}},
	)...)
}

// With auto-download off (screenshot harnesses) and no thumbnail, a
// remote image keeps its kind icon instead of loading forever.
func TestGalleryThumbnailNoAutoDownload(t *testing.T) {
	setupGallery(t)
	prev := mediaAutoDownload
	mediaAutoDownload = false
	t.Cleanup(func() { mediaAutoDownload = prev })
	stub := realShapedStub(t, writeGalleryPNG(t, 8, 8))
	stub.items[model.GalleryMedia] = stub.items[model.GalleryMedia][:1] // img-remote
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPage(model.GalleryMedia),
		uiStep{"settled", func(u *ui) bool { return tilesSettled(pageOf(u).views[model.GalleryMedia], 1) }},
		uiStep{"kind icon", func(u *ui) bool {
			tl := boundTiles(pageOf(u).views[model.GalleryMedia])["img-remote"]
			if tl.state != galleryThumbNone || !tl.image.Visible() || len(stub.fetches()) != 0 {
				failf("state %d, fetches %v", tl.state, stub.fetches())
			}
			return true
		}},
	)...)
}

// TestGalleryGridAdapts: the media grid fits as many tiles as the panel's
// width holds and fills the row (real account: 3 fixed 116 px columns
// left half of a wide panel empty), still virtualised.
func TestGalleryGridAdapts(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 40, 0, 0)
	checkRows := func(v *galleryTabView, cols, side int) {
		for _, c := range v.cells {
			shown := 0
			for _, tl := range c.tiles {
				if tl.bound {
					shown++
					if w, h := tl.pic.SizeRequest(); tl.side != side || w != side || h != side {
						failf("tile %s: side %d (%d×%d), want %d", tl.m.ID, tl.side, w, h, side)
					}
				}
			}
			if shown > cols {
				failf("%d tiles in a %d-column row", shown, cols)
			}
		}
		for _, k := range v.keys {
			if r := v.byKey[k]; r.Header == "" && len(r.Items) > cols {
				failf("row of %d items, %d columns", len(r.Items), cols)
			}
		}
	}
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPage(model.GalleryMedia),
		uiStep{"sensor reported the width", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			return v.width > 0 && !v.fitQueued
		}},
		uiStep{"fits the panel", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			cols, side := galleryGridFit(v.width - 2*galleryCellPad)
			if v.cols != cols || v.side != side {
				failf("width %d: %d × %d, want %d × %d", v.width, v.cols, v.side, cols, side)
			}
			if v.cols*v.side+(v.cols-1)*galleryTileGap > v.width-2*galleryCellPad {
				failf("row overflows %d px", v.width)
			}
			checkRows(v, v.cols, v.side)
			// The tiles never set the page's minimum width (else each fit
			// widened the panel and the next fit the tiles: a loop), and
			// a row fits the list.
			if m := hMin(v.scroll); m >= galleryTileMin {
				failf("tiles set the scroller's minimum width (%d)", m)
			}
			if m := hMin(v.list); m > v.width {
				failf("rows %d px wider than the list (%d)", m, v.width)
			}
			// The panel is its minimum width beside the chat, or spans the
			// content area when it covers the chat (the window size the
			// compositor grants decides which): never wider, and stable.
			pmin := hMin(u.panel.root)
			want := sidePanelSplit(u.panel.area.Width(), hMin(u.content), pmin, true)
			if _, w, _ := boundsIn(u.panel.root, u.panel.area); w != want.PanelW || (!want.Overlay && w != pmin) {
				failf("panel %d px, want %+v (minimum %d)", w, want, pmin)
			}
			return true
		}},
		uiStep{"wider and narrower", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			created := v.created
			for _, w := range []int{700 + 2*galleryCellPad, 250, 1 << 14} {
				v.fit(w)
				cols, side := galleryGridFit(w - 2*galleryCellPad)
				if v.cols != cols || v.side != side {
					failf("fit %d: %d × %d", w, v.cols, v.side)
				}
				checkRows(v, cols, side)
				if len(v.pager.items) != 40 {
					failf("items lost")
				}
			}
			v.fit(0) // not laid out: unchanged
			v.fit(v.width)
			if v.created > created+200 {
				failf("not virtualised: %d cells", v.created)
			}
			return true
		}},
		uiStep{"widen", func(u *ui) bool {
			pageOf(u).views[model.GalleryMedia].fit(1000)
			return true
		}},
		uiStep{"rebound rows show 9 tiles", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			for _, c := range v.cells {
				n := 0
				for _, tl := range c.tiles {
					if tl.bound && tl.root.Visible() {
						n++
					}
				}
				if n == v.cols {
					checkRows(v, v.cols, v.side)
					v.fit(v.width)
					return true
				}
			}
			return false
		}},
	)...)
}

// TestRealAccountFixShots writes the W2-B screenshots (light and dark)
// into $W4L_SHOTS_DIR: the gallery at the default size, the gallery with
// real-account-shaped media (no embedded thumbnails; downloaded, expired,
// failed and video tiles) and group info in a 975 px window (the panel
// overlays the chat instead of being clipped).
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestRealAccountFixShots
func TestRealAccountFixShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	setupGallery(t)
	file := writeGalleryPNG(t, 640, 480)
	shots := []struct {
		file, action string
		width        int
		real         bool
	}{
		{"gallery-media", "m5-gallery-media", shotW, false},
		{"gallery-real-shaped", "m5-gallery-media", shotW, true},
		{"group-info-975px", "m5-gallery-preview", 975, false},
		{"gallery-975px", "m5-gallery-media", 975, false},
	}
	for _, theme := range []string{"light", "dark"} {
		for _, s := range shots {
			path := filepath.Join(dir, fmt.Sprintf("%s-%s.png", s.file, theme))
			var b model.Backend = newM5(t)
			if s.real {
				b = realShapedStub(t, file)
			}
			app := gtk.NewApplication(fmt.Sprintf("%s.shot%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
			exit := 0
			var buildErr error
			app.ConnectActivate(func() {
				u, err := newUI(app, b, Options{Theme: theme, Page: PageMain, Width: s.width, Height: shotH,
					Screenshot: path, Show: s.action}, &exit)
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
			t.Logf("wrote %s", path)
		}
	}
}
