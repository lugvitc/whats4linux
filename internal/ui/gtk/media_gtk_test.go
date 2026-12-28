// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// registerMediaForTest registers what this task's init() functions
// register, into the isolated registry.
func registerMediaForTest(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerImagePart()
	registerStickerPart()
	registerMediaEvents()
	registerMediaShot()
}

// mediaContext is a Context whose Post runs on the GTK main loop.
func mediaContext(b model.Backend) *Context {
	return &Context{Ctx: context.Background(), Backend: b, Now: time.Now,
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
}

// pumpUntil iterates the main loop until cond holds (5 s at most).
func pumpUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	mc := glibv2.MainContextDefault()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		if !mc.Iteration(false) {
			time.Sleep(time.Millisecond)
		}
	}
}

// pumpFor iterates the main loop for d.
func pumpFor(d time.Duration) {
	mc := glibv2.MainContextDefault()
	for end := time.Now().Add(d); time.Now().Before(end); {
		if !mc.Iteration(false) {
			time.Sleep(time.Millisecond)
		}
	}
}

// showInWindow presents w in a window (so it maps and gets frame ticks).
func showInWindow(t *testing.T, w gtk.Widgetter) *gtk.Window {
	t.Helper()
	win := gtk.NewWindow()
	win.SetDefaultSize(400, 400)
	win.SetChild(w)
	win.Present()
	t.Cleanup(win.Destroy)
	pumpUntil(t, "window mapped", gtk.BaseWidget(w).Mapped)
	return win
}

// showInWidth presents w in a chat row (the bubble's own width cap) of
// at most width px, whatever width the compositor gives the window (a
// tiling one stretches it to its tile). The row sits in a scrolled window
// whose natural width is capped at width; with an external horizontal
// policy its minimum is not the content's, so it keeps that width (with
// PolicyNever a wide window still widened it to the content's natural
// width).
func showInWidth(t *testing.T, w gtk.Widgetter, width int) *gtk.Window {
	t.Helper()
	row := newRowContainer(0)
	row.Append(w)
	sw := gtk.NewScrolledWindow()
	sw.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
	sw.SetPropagateNaturalWidth(true)
	sw.SetPropagateNaturalHeight(true)
	sw.SetMaxContentWidth(width)
	sw.SetHAlign(gtk.AlignStart)
	sw.SetVAlign(gtk.AlignStart)
	sw.SetChild(row)
	return showInWindow(t, sw)
}

// writePNG writes a w×h PNG of colour c and returns its path.
func writeColorPNG(t *testing.T, dir, name string, w, h int, c color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

func readyImage(id, path string, w, h int) model.Message {
	return model.Message{ID: id, ChatID: "c@s.whatsapp.net", Kind: model.KindImage,
		Media: &model.Media{Mime: "image/png", Width: w, Height: h, State: model.MediaReady, LocalPath: path}}
}

func absTestdata(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("testdata", "media", name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImageBoxReserved(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	c := mediaContext(&stubBackend{})
	p := newImagePart(c.host()).(*mediaPart)
	if p.corner.FocusOnClick() {
		t.Fatal("the hover download button takes the focus on click")
	}
	showInWindow(t, p.Root())
	m := readyImage("big", absTestdata(t, "still.webp"), 1600, 1200)
	if !p.Bind(BubbleBinding{Host: c.host(), Msg: m}) {
		t.Fatal("bind refused")
	}
	// Reserved before any pixel arrived.
	if w, h := designBoxSize(p.frame); w != 330 || h != 248 || p.shown != nil || designWidth(p.root) != 330 {
		t.Fatalf("reserved %d×%d (design width %d), shown %v", w, h, designWidth(p.root), p.shown)
	}
	// The frame asks for the box and can get narrower, down to
	// designBoxMinWidth, at the box's ratio (a narrow chat).
	minW, natW, _, _ := p.root.Measure(gtk.OrientationHorizontal, -1)
	_, natH, _, _ := p.root.Measure(gtk.OrientationVertical, -1)
	_, halfH, _, _ := p.root.Measure(gtk.OrientationVertical, natW/2)
	if minW != designBoxMinWidth || natW < 330 || natH < 248 || natW > 334 || natH > 252 || halfH < 124 || halfH > 128 {
		t.Fatalf("box %d..%d px wide, %d px high, %d px high at half the width", minW, natW, natH, halfH)
	}
	pumpUntil(t, "picture", func() bool { return p.shownFull })
	// The box does not change when the picture arrives.
	minW2, natW2, _, _ := p.root.Measure(gtk.OrientationHorizontal, -1)
	_, natH2, _, _ := p.root.Measure(gtk.OrientationVertical, -1)
	if minW2 != minW || natW2 != natW || natH2 != natH {
		t.Fatalf("box changed: %d..%d×%d → %d..%d×%d", minW, natW, natH, minW2, natW2, natH2)
	}
	// Unknown dimensions: the fallback box; a sticker: the fixed square.
	m.Media = &model.Media{State: model.MediaRemote}
	p.Bind(BubbleBinding{Host: c.host(), Msg: m})
	if w, h := designBoxSize(p.frame); w != view.ImageFallbackW || h != view.ImageFallbackH {
		t.Fatalf("fallback %d×%d", w, h)
	}
	s := newStickerPart(c.host()).(*stickerPart)
	s.Bind(BubbleBinding{Host: c.host(), Msg: model.Message{ID: "s", Kind: model.KindSticker, Media: &model.Media{State: model.MediaRemote}}})
	if w, h := designBoxSize(s.frame); w != view.StickerSize || h != view.StickerSize {
		t.Fatalf("sticker %d×%d", w, h)
	}
	// No media: the placeholder text instead.
	if p.Bind(BubbleBinding{Host: c.host(), Msg: model.Message{ID: "x", Kind: model.KindImage}}) {
		t.Fatal("bound without media")
	}
	p.Unbind()
	s.Unbind()
}

func TestImagePartRecycle(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	dir := t.TempDir()
	c := mediaContext(&stubBackend{})
	h := c.host()
	row := newTimelineRow(c)
	showInWindow(t, row.root)

	a := readyImage("a", writeColorPNG(t, dir, "a.png", 64, 48, color.NRGBA{255, 0, 0, 255}), 64, 48)
	b := readyImage("b", writeColorPNG(t, dir, "b.png", 64, 48, color.NRGBA{0, 0, 255, 255}), 64, 48)
	sticker := model.Message{ID: "s", ChatID: a.ChatID, Kind: model.KindSticker,
		Media: &model.Media{Mime: "image/webp", State: model.MediaReady, LocalPath: absTestdata(t, "still.webp")}}
	text := model.Message{ID: "t", ChatID: a.ChatID, Kind: model.KindText, Text: "hi"}

	ps := row.parts.slots[SlotContent]
	img := func() *mediaPart { return ps.parts["media.image"].(*mediaPart) }

	// Bind a, then b before a's decode is delivered: a's result is dropped.
	row.bind(msgRow(a), false)
	genA := img().gen
	row.bind(msgRow(b), false)
	if img().gen == genA {
		t.Fatal("rebind did not bump the generation")
	}
	pumpUntil(t, "b shown", func() bool { return img().shownFull })
	l := mediaLoaderFor(h)
	pumpUntil(t, "loader idle", l.Idle)
	pumpFor(50 * time.Millisecond)
	tb, ok := l.Cached(img().request(b.Media.LocalPath, true))
	if !ok || img().shown == nil || img().shown.Tex != tb.Tex {
		t.Fatal("part does not show b's texture")
	}
	if len(img().tickets) == 0 {
		t.Fatal("tickets not kept while bound")
	}

	if row.metaParent != img().meta || row.body.Visible() || !row.bubble.HasCSSClass("photo") {
		t.Fatal("uncaptioned photo must overlay the message status")
	}
	caption := b
	caption.ID, caption.Text = "with-caption", "photo caption"
	row.bind(msgRow(caption), false)
	if row.metaParent != row.body || !row.body.Visible() || img().meta.Visible() {
		t.Fatal("caption must restore the footer below the picture")
	}
	row.bind(msgRow(b), false)

	// Sticker: the image part is unbound (no texture kept), the sticker
	// part bound with the transparent bubble class.
	row.bind(msgRow(sticker), false)
	if img().bound || img().shown != nil || len(img().tickets) != 0 || img().Root().(*gtk.Overlay).Visible() {
		t.Fatal("image part kept its binding")
	}
	sp := ps.parts["media.sticker"].(*stickerPart)
	if !sp.bound || !row.bubble.HasCSSClass("sticker") || row.text.Visible() {
		t.Fatal("sticker not bound")
	}
	pumpUntil(t, "sticker shown", func() bool { return sp.shownFull })

	// Text: both unbound, class gone.
	row.bind(msgRow(text), false)
	if sp.bound || sp.shown != nil || img().bound || row.bubble.HasCSSClass("sticker") || !row.text.Visible() {
		t.Fatal("parts kept on a text message")
	}
	// Back to a: shown at once from the cache? a was never delivered (its
	// ticket was cancelled while running), but the decode filled the cache.
	row.bind(msgRow(a), false)
	if !img().shownFull {
		pumpUntil(t, "a shown", func() bool { return img().shownFull })
	}
	if ta, ok := l.Cached(img().request(a.Media.LocalPath, true)); !ok || img().shown.Tex != ta.Tex {
		t.Fatal("a not shown from the cache")
	}
	// Release (chat switch) drops the binding.
	row.release()
	if img().bound || img().shown != nil {
		t.Fatal("release kept the picture")
	}
	if len(hostExt(h, "m4.media.parts", func() mediaParts { return nil })) != 0 {
		t.Fatal("released part still tracked")
	}
}

func TestStickerAnimatesThenRests(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	c := mediaContext(&stubBackend{})
	s := newStickerPart(c.host()).(*stickerPart)
	showInWindow(t, s.Root())
	m := model.Message{ID: "anim", ChatID: "c", Kind: model.KindSticker,
		Media: &model.Media{Mime: "image/webp", Width: 96, Height: 96, State: model.MediaReady, LocalPath: absTestdata(t, "anim_lossless.webp")}}
	before := stickerBudget.inUse()
	s.Bind(BubbleBinding{Host: c.host(), Msg: m})
	pumpUntil(t, "animating", s.animating)
	if stickerBudget.inUse() != before+1 || len(s.tex.Frames) != 3 || s.loops != stickerMaxLoops {
		t.Fatalf("budget %d frames %d loops %d", stickerBudget.inUse(), len(s.tex.Frames), s.loops)
	}
	seen := map[int]bool{}
	pumpUntil(t, "animation finished", func() bool { seen[s.cur] = true; return s.done() })
	if !s.done() || s.cur != 0 || stickerBudget.inUse() != before || len(seen) < 2 {
		t.Fatalf("done %v frame %d budget %d seen %v", s.done(), s.cur, stickerBudget.inUse(), seen)
	}
	// Resting: no tick callback, nothing changes.
	pumpFor(300 * time.Millisecond)
	if s.animating() || s.cur != 0 {
		t.Fatal("ticked after the loops")
	}
	// A click replays.
	s.activate()
	if !s.animating() {
		t.Fatal("click did not replay")
	}
	// Unmapping pauses and frees the slot; unbinding forgets it.
	s.Root().(*gtk.Overlay).SetVisible(false)
	pumpUntil(t, "paused", func() bool { return !s.animating() })
	if stickerBudget.inUse() != before {
		t.Fatal("slot kept while unmapped")
	}
	s.Root().(*gtk.Overlay).SetVisible(true)
	pumpUntil(t, "resumed", s.animating)
	s.Unbind()
	if s.animating() || stickerBudget.inUse() != before || s.tex != nil {
		t.Fatal("unbind kept the animation")
	}

	// Over budget: the sticker shows its first frame and does not tick.
	for stickerBudget.acquire() {
	}
	t.Cleanup(func() {
		for stickerBudget.inUse() > before {
			stickerBudget.release()
		}
	})
	m2 := m
	m2.ID = "anim-over-budget"
	s.Bind(BubbleBinding{Host: c.host(), Msg: m2})
	pumpUntil(t, "shown", func() bool { return s.shownFull })
	pumpFor(100 * time.Millisecond)
	if s.animating() || s.cur != 0 {
		t.Fatal("animated over budget")
	}
	// A still sticker opens the viewer on click instead of replaying.
	s.Unbind()
	still := m
	still.Media = &model.Media{Mime: "image/webp", State: model.MediaReady, LocalPath: absTestdata(t, "still.webp")}
	prev := mediaViewer
	t.Cleanup(func() { mediaViewer = prev })
	opened := ""
	mediaViewer = func(_ *Host, _ model.Chat, msg model.Message) { opened = msg.ID }
	s.Bind(BubbleBinding{Host: c.host(), Msg: still})
	pumpUntil(t, "still shown", func() bool { return s.shownFull })
	s.activate()
	if opened != "anim" || s.animating() {
		t.Fatalf("still click: opened %q", opened)
	}
}

func TestTextureCacheCaps(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	dir := t.TempDir()
	c := mediaContext(&stubBackend{})
	p := newImagePart(c.host()).(*mediaPart)
	showInWindow(t, p.Root())
	l := mediaLoaderFor(c.host())
	for i := range 200 {
		path := writeColorPNG(t, dir, fmt.Sprintf("%03d.png", i), 32, 40, color.NRGBA{uint8(i), 100, 50, 255})
		p.Bind(BubbleBinding{Host: c.host(), Msg: readyImage(fmt.Sprint(i), path, 330, 400)})
		pumpUntil(t, "shown", func() bool { return p.shownFull })
		if l.cache.Len() > textureCacheEntries || l.cache.Cost() > textureCacheBytes {
			t.Fatalf("cache over its caps: %d entries, %d bytes", l.cache.Len(), l.cache.Cost())
		}
	}
	if l.cache.Len() != textureCacheEntries {
		t.Fatalf("%d entries", l.cache.Len())
	}
	p.Unbind()
}

// mediaUI runs the real UI on the fake m4 scenario.
func m4Fake(t *testing.T, step time.Duration) *fake.Backend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m4", Seed: 1, MediaDir: t.TempDir(), AvatarDir: t.TempDir(), StatusStep: step})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return fb
}

// partFor is the bound part showing message id.
func partFor(u *ui, id string) *mediaPart {
	for p := range hostExt(u.c.host(), "m4.media.parts", func() mediaParts { return mediaParts{} }) {
		if p.bound && p.msg.ID == id {
			return p
		}
	}
	return nil
}

// stepShowMsg scrolls to message id of chatID and waits for its part.
func stepShowMsg(chatID, id string) []uiStep {
	asked := false
	return []uiStep{{"show " + id, func(u *ui) bool {
		if !asked {
			asked = true
			u.c.host().JumpToMessage(chatID, id, func(found bool) {
				if !found {
					failf("message %s not found", id)
				}
			})
		}
		p := partFor(u, id)
		return p != nil && p.root.Mapped()
	}}}
}

func TestImageDownloadBadgeRecycle(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	h := mediaContext(&stubBackend{}).host()
	p := newImagePart(h).(*mediaPart)
	defer p.Unbind()
	m := readyImage("remote", "", 720, 1280)
	m.Media.State, m.Media.Size = model.MediaRemote, 55*1024
	p.Bind(BubbleBinding{Host: h, Msg: m})
	if p.sizeBadge == nil || p.sizeBadge.Text() != "55 KB" || !p.ov.download.HasCSSClass("photo-download") || p.ov.root.HAlign() != gtk.AlignCenter {
		t.Fatal("missing centred photo size")
	}
	p.Bind(BubbleBinding{Host: h, Msg: m, tileW: 164, tileH: 166})
	if !p.ov.download.HasCSSClass("album-download") || p.ov.root.HAlign() != gtk.AlignStart {
		t.Fatal("album download did not move to the corner")
	}
	m.Media.Size = 0
	p.Bind(BubbleBinding{Host: h, Msg: m})
	if p.sizeBadge != nil || p.ov.download.HasCSSClass("album-download") || p.ov.root.HAlign() != gtk.AlignCenter {
		t.Fatal("size or position leaked from album")
	}
}

func TestImagePartStates(t *testing.T) {
	registerMediaForTest(t)
	prevAuto := mediaAutoDownload
	t.Cleanup(func() { mediaAutoDownload = prevAuto })
	fb := m4Fake(t, 20*time.Millisecond)
	g := fake.M4GroupID
	var expiredLabel string
	finished := false
	runUISteps(t, fb, Options{Page: PageMain}, steps(
		stepLoaded,
		uiStep{"auto off", func(*ui) bool { mediaAutoDownload = false; return true }},
		stepOpen(g),
		// Remote: download button; no auto download while it is off.
		stepShowMsg(g, fake.M4MsgRemote),
		uiStep{"remote button", func(u *ui) bool {
			p := partFor(u, fake.M4MsgRemote)
			if p.ov.ov != view.OverlayDownload || !p.ov.download.Visible() {
				failf("remote overlay %d", p.ov.ov)
			}
			// The embedded thumbnail shows, decoded at its own size (≤ 96 px)
			// and scaled by GtkPicture.
			return p.thumbDone && p.shown != nil && p.shown.W <= 96 && p.shown.H <= 96
		}},
		// Auto download (R-M4-3): on again, the next map downloads.
		uiStep{"auto on", func(u *ui) bool {
			mediaAutoDownload = true
			p := partFor(u, fake.M4MsgRemote)
			p.mapped()
			return true
		}},
		uiStep{"remote ready", func(u *ui) bool {
			p := partFor(u, fake.M4MsgRemote)
			return p != nil && p.msg.Media.State == model.MediaReady && p.shownFull && p.ov.ov == view.OverlayNone
		}},
		// Failed: retry fails once more (toast), then works.
		stepShowMsg(g, fake.M4MsgFailed),
		uiStep{"retry 1", func(u *ui) bool {
			p := partFor(u, fake.M4MsgFailed)
			if p.ov.ov != view.OverlayRetry || !p.ov.retry.Visible() {
				failf("failed overlay %d", p.ov.ov)
			}
			p.ov.retry.Emit("clicked")
			return true
		}},
		uiStep{"retry toast", func(u *ui) bool {
			return u.toastLabel != nil && u.toastLabel.Text() == "Couldn't download media" && mediaDownloadsFor(u.c.host()).Settled()
		}},
		uiStep{"retry 2", func(u *ui) bool {
			p := partFor(u, fake.M4MsgFailed)
			if p.msg.Media.State != model.MediaFailed {
				return false
			}
			p.activate() // a click on the picture retries too
			return true
		}},
		uiStep{"failed ready", func(u *ui) bool {
			p := partFor(u, fake.M4MsgFailed)
			return p != nil && p.msg.Media.State == model.MediaReady && p.shownFull
		}},
		// Expired: the label, no download.
		stepShowMsg(g, fake.M4MsgExpired),
		uiStep{"expired", func(u *ui) bool {
			p := partFor(u, fake.M4MsgExpired)
			if p.ov.ov != view.OverlayExpired || !p.ov.expired.Visible() {
				failf("expired overlay %d", p.ov.ov)
			}
			expiredLabel = p.ov.expired.Text()
			p.activate() // nothing to do
			return p.thumbDone
		}},
		// No embedded preview: the gray placeholder until downloaded.
		stepShowMsg(g, fake.M4MsgImageNoThumb),
		uiStep{"no thumb ready", func(u *ui) bool {
			p := partFor(u, fake.M4MsgImageNoThumb)
			return p != nil && p.msg.Media.State == model.MediaReady && p.shownFull
		}},
		uiStep{"media-ready", func(u *ui) bool { finished = mediaReady(u.c.host()); return finished }},
	)...)
	if !finished {
		t.Fatal("the UI stopped before the last step")
	}
	if expiredLabel != "Media expired" {
		t.Fatalf("expired label %q", expiredLabel)
	}
}

func TestMediaProgressEventRebinds(t *testing.T) {
	registerMediaForTest(t)
	prevAuto := mediaAutoDownload
	mediaAutoDownload = false
	t.Cleanup(func() { mediaAutoDownload = prevAuto })
	fb := m4Fake(t, 250*time.Millisecond)
	g := fake.M4GroupID
	type state struct {
		ov   view.MediaOverlay
		prog int
	}
	var seen []state
	record := func(p *mediaPart) {
		s := state{p.ov.ov, p.ov.progress}
		if len(seen) == 0 || seen[len(seen)-1] != s {
			seen = append(seen, s)
		}
	}
	runUISteps(t, fb, Options{Page: PageMain}, steps(
		stepLoaded,
		stepOpen(g),
		stepShowMsg(g, fake.M4MsgRemote),
		uiStep{"click download", func(u *ui) bool {
			p := partFor(u, fake.M4MsgRemote)
			record(p)
			p.ov.download.Emit("clicked")
			return true
		}},
		uiStep{"progress to ready", func(u *ui) bool {
			p := partFor(u, fake.M4MsgRemote)
			if p == nil {
				return false
			}
			record(p)
			return p.msg.Media.State == model.MediaReady && p.shownFull
		}},
	)...)
	want := []state{{view.OverlayDownload, 0}, {view.OverlaySpinner, 0}, {view.OverlayProgress, 40}, {view.OverlayProgress, 80}, {view.OverlayNone, 0}}
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Fatalf("states %v, want %v", seen, want)
	}
}

// Use the actual stylesheet so padding, margins and transforms participate
// in the widget allocations.
func useAppCSS(t *testing.T, w gtk.Widgetter) {
	t.Helper()
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	provider := gtk.NewCSSProvider()
	if errs, _ := loadCSSChecked(provider, css); len(errs) > 0 {
		t.Fatal(errs)
	}
	display := gtk.BaseWidget(w).Display()
	gtk.StyleContextAddProviderForDisplay(display, provider, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	t.Cleanup(func() { gtk.StyleContextRemoveProviderForDisplay(display, provider) })
}

func TestMediaOverlayCentered(t *testing.T) {
	testUI(t)
	o := newMediaOverlay(nil, nil)
	useAppCSS(t, o.Root())
	o.Set(view.OverlaySpinner, 0)
	showInWindow(t, o.Root())
	for _, progress := range []int{0, 40} {
		if progress > 0 {
			o.Set(view.OverlayProgress, progress)
		}
		pumpFor(80 * time.Millisecond)
		if o.busy.Width() != progressRingSize || o.busy.Height() != progressRingSize ||
			o.ring.HasCSSClass("indeterminate") != (progress == 0) {
			t.Fatalf("progress %d: unexpected ring state or size %dx%d", progress, o.busy.Width(), o.busy.Height())
		}
		for _, w := range []gtk.Widgetter{o.ring, o.ring.NextSibling()} {
			b, ok := gtk.BaseWidget(w).ComputeBounds(o.busy)
			if !ok || math.Abs(float64(b.X()+b.Width()/2)-progressRingSize/2) > 0.5 ||
				math.Abs(float64(b.Y()+b.Height()/2)-progressRingSize/2) > 0.5 {
				t.Fatalf("progress %d: %T off center", progress, w)
			}
		}
	}
}

func TestDownloadCancelFromRing(t *testing.T) {
	registerMediaForTest(t)
	prevAuto := mediaAutoDownload
	mediaAutoDownload = false
	t.Cleanup(func() { mediaAutoDownload = prevAuto })
	fb := m4Fake(t, 300*time.Millisecond)
	g := fake.M4GroupID
	runUISteps(t, fb, Options{Page: PageMain}, steps(
		stepLoaded,
		stepOpen(g),
		stepShowMsg(g, fake.M4MsgRemote),
		uiStep{"start", func(u *ui) bool { partFor(u, fake.M4MsgRemote).download(); return true }},
		uiStep{"downloading", func(u *ui) bool {
			p := partFor(u, fake.M4MsgRemote)
			return p.msg.Media.State == model.MediaDownloading && p.ov.busy.Visible()
		}},
		uiStep{"cancel", func(u *ui) bool { partFor(u, fake.M4MsgRemote).cancel(); return true }},
		uiStep{"restored", func(u *ui) bool {
			p := partFor(u, fake.M4MsgRemote)
			return p.msg.Media.State == model.MediaRemote && p.ov.ov == view.OverlayDownload && mediaDownloadsFor(u.c.host()).Settled()
		}},
	)...)
}

func TestMediaReadyAction(t *testing.T) {
	registerMediaForTest(t)
	fb := m4Fake(t, 20*time.Millisecond)
	var gotErr, firstErr error
	finished := false
	runUISteps(t, fb, Options{Page: PageMain}, steps(
		stepLoaded,
		stepOpen(fake.M4ChatID),
		uiStep{"action", func(u *ui) bool {
			extensions.shots["media-ready"](u.c.host(), func(err error) { gotErr, finished = err, true })
			return true
		}},
		uiStep{"ready", func(u *ui) bool { firstErr = gotErr; return finished }},
		uiStep{"timeout path", func(u *ui) bool {
			// A loader with queued work never gets ready: the action fails.
			l := mediaLoaderFor(u.c.host())
			l.mu.Lock()
			l.running++
			l.mu.Unlock()
			finished = false
			waitMediaReady(u.c.host(), 100*time.Millisecond, func(err error) {
				gotErr, finished = err, true
				l.mu.Lock()
				l.running--
				l.mu.Unlock()
			})
			return true
		}},
		uiStep{"timed out", func(u *ui) bool { return finished }},
	)...)
	if firstErr != nil || gotErr == nil {
		t.Fatalf("media-ready %v, timeout %v", firstErr, gotErr)
	}
}

func TestStickerRebindKeepsPlayback(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	c := mediaContext(&stubBackend{})
	s := newStickerPart(c.host()).(*stickerPart)
	showInWindow(t, s.Root())
	m := model.Message{ID: "keep", ChatID: "c", Kind: model.KindSticker, Status: model.StatusSent,
		Media: &model.Media{Mime: "image/webp", Width: 96, Height: 96, State: model.MediaReady, LocalPath: absTestdata(t, "anim_lossless.webp")}}
	bind := func(st model.MessageStatus) {
		m.Status = st
		s.Bind(BubbleBinding{Host: c.host(), Msg: m})
	}
	bind(model.StatusSent)
	pumpUntil(t, "animating", s.animating)
	pumpUntil(t, "started", func() bool { return s.state.start != 0 })
	state, start := s.state, s.state.start
	// A status change mid-play rebinds: the same run goes on.
	bind(model.StatusDelivered)
	if s.state != state || state.start != start || !s.animating() {
		t.Fatal("mid-play rebind restarted or stopped the animation")
	}
	pumpUntil(t, "finished", s.done)
	// After the loops: a rebind (read receipt) installs no tick callback.
	bind(model.StatusRead)
	if !s.shownFull || !s.done() {
		t.Fatal("rebind lost the finished state")
	}
	pumpFor(200 * time.Millisecond)
	if s.animating() || s.cur != 0 {
		t.Fatal("finished sticker replayed on rebind")
	}
	// Another message with the same file plays on its own.
	other := m
	other.ID = "other"
	s.Bind(BubbleBinding{Host: c.host(), Msg: other})
	pumpUntil(t, "other animating", s.animating)
	s.Unbind()
}
