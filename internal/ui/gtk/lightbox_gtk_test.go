// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// registerLightboxForTest registers the media parts and the lightbox into
// an isolated registry.
func registerLightboxForTest(t *testing.T) {
	t.Helper()
	registerMediaForTest(t)
	registerLightbox()
}

// lbFake is the fake backend on the m4 scenario (fast downloads).
func lbFake(t *testing.T) *fake.Backend { return m4Fake(t, 20*time.Millisecond) }

// m4Message is message id of chatID from fb.
func m4Message(t *testing.T, fb *fake.Backend, chatID, id string) model.Message {
	t.Helper()
	msgs, err := fb.FetchMessages(context.Background(), chatID, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no message %s in %s", id, chatID)
	return model.Message{}
}

// testLightbox opens msg in a component lightbox with a 900×700 stage
// (no full UI: Host.ShowPage is a no-op). The stage is sized by its own
// size request, not by the window: a tiling compositor gives the window
// whatever tile it likes.
func testLightbox(t *testing.T, h *Host, chatID string, msg model.Message) *lightbox {
	t.Helper()
	lb, _ := testLightboxWin(t, h, chatID, msg)
	return lb
}

func testLightboxWin(t *testing.T, h *Host, chatID string, msg model.Message) (*lightbox, *gtk.Window) {
	t.Helper()
	openLightbox(h, model.Chat{ID: chatID}, msg)
	lb := lightboxSlotOf(h).cur
	if lb == nil {
		t.Fatal("lightbox not opened")
	}
	t.Cleanup(lb.release)
	win := gtk.NewWindow()
	win.SetDefaultSize(900, 700)
	win.SetChild(lb.root)
	sizeLightbox(t, lb, testStageW, testStageH)
	win.Present()
	t.Cleanup(win.Destroy)
	waitStage(t, lb, testStageW, testStageH)
	return lb, win
}

// The component lightbox's stage size.
const testStageW, testStageH = 900, 700

// sizeLightbox makes lb's stage exactly w×h whatever the window's size:
// the root asks for w×h and is placed at the top-left instead of filling
// the window.
func sizeLightbox(t *testing.T, lb *lightbox, w, h int) {
	t.Helper()
	lb.root.SetHAlign(gtk.AlignStart)
	lb.root.SetVAlign(gtk.AlignStart)
	lb.root.SetHExpand(false)
	lb.root.SetVExpand(false)
	lb.root.SetSizeRequest(w, h)
}

// waitStage waits until lb is w×h and its picture laid out on it (an
// inline video hides the picture stage).
func waitStage(t *testing.T, lb *lightbox, w, h int) {
	t.Helper()
	pumpUntil(t, fmt.Sprintf("a %d×%d stage", w, h), func() bool {
		if lb.root.Width() != w || lb.root.Height() != h {
			return false
		}
		return !lb.sw.Visible() || (lb.vw == w && lb.vh == h && lb.relayout == 0)
	})
}

func TestLightboxOpensAndCloses(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	msg := m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage)

	// Escape.
	lb := testLightbox(t, h, fake.M4ChatID, msg)
	closes := 0
	lb.onClosed = func() { closes++ }
	if !lb.key(gdk.KEY_Escape, 0) || !lb.closed || closes != 1 || lightboxSlotOf(h).cur != nil {
		t.Fatalf("Escape: closed %v closes %d", lb.closed, closes)
	}
	lb.close()
	lb.release()
	if closes != 1 {
		t.Fatalf("closed twice: %d", closes)
	}
	if lb.key(gdk.KEY_Escape, 0) {
		t.Fatal("a closed lightbox handled a key")
	}

	// ×.
	lb = testLightbox(t, h, fake.M4ChatID, msg)
	lb.closeBtn.Activate() // a GtkButton emits clicked after its activate animation
	pumpUntil(t, "× closes", func() bool { return lb.closed })

	// A click on the picture zooms; on the backdrop it closes.
	lb = testLightbox(t, h, fake.M4ChatID, msg)
	pumpUntil(t, "full picture", func() bool { return lb.full })
	lb.clicked(float64(lb.vw)/2, float64(lb.vh)/2)
	if lb.closed || !lb.z.Zoomed() {
		t.Fatalf("picture click: closed %v zoom %+v", lb.closed, lb.z)
	}
	lb.clicked(float64(lb.vw)/2, float64(lb.vh)/2)
	if lb.z.Zoomed() {
		t.Fatal("second click did not unzoom")
	}
	lb.clicked(3, 3)
	if !lb.closed {
		t.Fatal("backdrop click did not close")
	}

	// Opening another replaces (and releases) the open one.
	a := testLightbox(t, h, fake.M4ChatID, msg)
	b := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImagePortrait))
	if !a.closed || b.closed || lightboxSlotOf(h).cur != b {
		t.Fatal("second open did not replace the first")
	}

	// Without media nothing opens.
	b.close()
	openLightbox(h, model.Chat{}, model.Message{ID: "x"})
	openLightbox(nil, model.Chat{}, msg)
	if lightboxSlotOf(h).cur != nil {
		t.Fatal("opened a message without media")
	}
}

func TestLightboxShowsSenderTimeCaption(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	msg := m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage)
	lb := testLightbox(t, h, fake.M4ChatID, msg)
	if lb.name.Text() == "" || lb.when.Text() == "" {
		t.Fatalf("bar %q %q", lb.name.Text(), lb.when.Text())
	}
	if !lb.caption.Visible() || lb.caption.Text() != msg.Text {
		t.Fatalf("caption %q visible %v", lb.caption.Text(), lb.caption.Visible())
	}
	if lb.save.Visible() != (mediaSaver != nil) {
		t.Fatal("save button visibility does not follow the saver hook")
	}
	mine := m4Message(t, fb, fake.M4ChatID, fake.M4MsgImagePortrait)
	lb.show(mine)
	if lb.name.Text() != "You" || lb.caption.Visible() {
		t.Fatalf("own message: %q caption %v", lb.name.Text(), lb.caption.Visible())
	}
	// Unknown sender in a direct chat: the chat name; in a group: the phone.
	lb.chat = model.Chat{ID: "x@s.whatsapp.net", Name: "Chat Name"}
	lb.show(model.Message{ID: "u", ChatID: "x@s.whatsapp.net", SenderID: "15551234567@s.whatsapp.net", Kind: model.KindImage, Media: &model.Media{}})
	if lb.name.Text() != "Chat Name" || lb.when.Text() != "" {
		t.Fatalf("unknown sender %q when %q", lb.name.Text(), lb.when.Text())
	}
	lb.chat = model.Chat{ID: "g@g.us", Name: "Group", Kind: model.ChatGroup}
	lb.show(model.Message{ID: "u2", ChatID: "g@g.us", SenderID: "15551234567@s.whatsapp.net", Kind: model.KindImage, Media: &model.Media{}})
	if lb.name.Text() == "Group" || lb.name.Text() == "" {
		t.Fatalf("group sender fallback %q", lb.name.Text())
	}
}

func TestLightboxKeyboardNav(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	// Gallery (newest → oldest): video, gif, tiny, portrait, image.
	lb := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImagePortrait))
	navIdle := func() bool { return !lb.olderBusy && !lb.newerBusy }
	pumpUntil(t, "neighbours", func() bool { return navIdle() && lb.nav.Len() == 5 })
	if !lb.prev.Visible() || !lb.next.Visible() {
		t.Fatal("side buttons hidden with neighbours")
	}
	for _, want := range []string{fake.M4MsgImageTiny, fake.M4MsgGIF, fake.M4MsgVideo, fake.M4MsgVideo} {
		lb.key(gdk.KEY_Right, 0)
		pumpUntil(t, "nav idle", navIdle)
		if lb.msg.ID != want {
			t.Fatalf("→ shows %s want %s", lb.msg.ID, want)
		}
	}
	if lb.next.Visible() {
		t.Fatal("→ button shown at the newest")
	}
	for _, want := range []string{fake.M4MsgGIF, fake.M4MsgImageTiny, fake.M4MsgImagePortrait, fake.M4MsgImage, fake.M4MsgImage} {
		lb.key(gdk.KEY_Left, 0)
		pumpUntil(t, "nav idle", navIdle)
		if lb.msg.ID != want {
			t.Fatalf("← shows %s want %s", lb.msg.ID, want)
		}
	}
	if lb.prev.Visible() || !lb.next.Visible() {
		t.Fatal("buttons at the oldest")
	}
	lb.next.Activate()
	pumpUntil(t, "→ button", func() bool { return lb.msg.ID == fake.M4MsgImagePortrait })
	lb.prev.Activate()
	pumpUntil(t, "← button", func() bool { return lb.msg.ID == fake.M4MsgImage })
	// Alt+arrow is not ours; unknown keys pass.
	if lb.key(gdk.KEY_Right, gdk.AltMask) || lb.key(gdk.KEY_a, 0) {
		t.Fatal("Alt+Right or a handled")
	}

	// Without MediaGallery: no buttons, arrows do nothing.
	h2 := mediaContext(&stubBackend{}).host()
	img := readyImage("solo", absTestdata(t, "still.webp"), 64, 64)
	lb2 := testLightbox(t, h2, "c@s.whatsapp.net", img)
	if lb2.prev.Visible() || lb2.next.Visible() || lb2.gal != nil {
		t.Fatal("side buttons without a gallery")
	}
	lb2.key(gdk.KEY_Left, 0)
	lb2.key(gdk.KEY_Right, 0)
	if lb2.msg.ID != "solo" {
		t.Fatal("moved without a gallery")
	}
	pumpUntil(t, "picture without a media service", func() bool { return lb2.full && lb2.settled() })
}

func TestLightboxZoomKeys(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
	pumpUntil(t, "full picture", func() bool { return lb.full && lb.settled() })
	// 640×360 fits unscaled.
	if lb.fw != 640 || lb.fh != 360 {
		t.Fatalf("fitted %d×%d", lb.fw, lb.fh)
	}
	size := func() (int, int) { return lb.pic.SizeRequest() }
	lb.key(gdk.KEY_plus, 0)
	if w, h := size(); w != 800 || h != 450 || !fnear(lb.z.Scale, zoomStep) {
		t.Fatalf("+ → %d×%d scale %v", w, h, lb.z.Scale)
	}
	lb.key(gdk.KEY_minus, 0)
	if w, _ := size(); w != 640 || lb.z.Zoomed() {
		t.Fatalf("− → %d", w)
	}
	for range 12 {
		lb.key(gdk.KEY_KP_Add, 0)
	}
	if !fnear(lb.z.Scale, maxZoom) {
		t.Fatalf("clamped at %v", lb.z.Scale)
	}
	// Wheel pans the zoomed picture; the adjustments follow.
	before := lb.z
	if !lb.scrolled(0, 1, 0, gdk.ScrollUnitWheel) || lb.z.OffY <= before.OffY {
		t.Fatalf("wheel pan %+v → %+v", before, lb.z)
	}
	pumpUntil(t, "scrolled", func() bool { return fnear(lb.sw.VAdjustment().Value(), lb.z.OffY) })
	// Touchpad pixels pan as they are.
	before = lb.z
	lb.scrolled(-30, 0, 0, gdk.ScrollUnitSurface)
	if !fnear(lb.z.OffX, before.OffX-30) {
		t.Fatalf("touchpad pan %v → %v", before.OffX, lb.z.OffX)
	}
	lb.key(gdk.KEY_0, 0)
	if lb.z.Zoomed() {
		t.Fatal("0 did not fit")
	}
	if lb.scrolled(0, 1, 0, gdk.ScrollUnitWheel) {
		t.Fatal("wheel at fit handled")
	}
	// Ctrl+scroll zooms at the pointer.
	lb.px, lb.py = float64(lb.vw)/2, float64(lb.vh)/2
	if !lb.scrolled(0, -1, gdk.ControlMask, gdk.ScrollUnitWheel) || !fnear(lb.z.Scale, zoomStep) {
		t.Fatalf("ctrl+wheel %v", lb.z.Scale)
	}
	lb.scrolled(0, 50, gdk.ControlMask, gdk.ScrollUnitSurface)
	if lb.z.Zoomed() {
		t.Fatalf("ctrl+touchpad out %v", lb.z.Scale)
	}
	// A resize lays the picture out again.
	lb.root.SetSizeRequest(500, 400)
	waitStage(t, lb, 500, 400)
	if lb.fw > 460 { // 92 % of 500
		t.Fatalf("relayout: fitted %d×%d on 500×400", lb.fw, lb.fh)
	}
}

func TestLightboxRemoteDownloads(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := m4Fake(t, 150*time.Millisecond) // slow enough to see the progress
	h := mediaContext(fb).host()
	// Remote: the thumbnail shows at once, then the downloaded picture.
	lb := testLightbox(t, h, fake.M4GroupID, m4Message(t, fb, fake.M4GroupID, fake.M4MsgRemote))
	sawThumb, sawBusy := false, lb.busy.Visible()
	pumpUntil(t, "full picture", func() bool {
		if lb.tex != nil && !lb.full {
			sawThumb = true
		}
		if lb.busy.Visible() {
			sawBusy = true
		}
		return lb.full
	})
	if !sawThumb || !sawBusy || lb.busy.Visible() || lb.spinner.Spinning() {
		t.Fatalf("thumb %v busy %v (still busy %v)", sawThumb, sawBusy, lb.busy.Visible())
	}
	if lb.tex.W != 800 || lb.tex.H != 600 {
		t.Fatalf("full texture %d×%d", lb.tex.W, lb.tex.H)
	}

	// Expired: the label, no download.
	lb = testLightbox(t, h, fake.M4GroupID, m4Message(t, fb, fake.M4GroupID, fake.M4MsgExpired))
	if !lb.status.Visible() || lb.statusMsg.Text() != "Media expired" || lb.retry.Visible() || lb.save.Visible() {
		t.Fatalf("expired: %v %q", lb.status.Visible(), lb.statusMsg.Text())
	}

	// Failed: the next fetch fails once more (Retry shows), then works.
	lb = testLightbox(t, h, fake.M4GroupID, m4Message(t, fb, fake.M4GroupID, fake.M4MsgFailed))
	pumpUntil(t, "retry", func() bool { return lb.status.Visible() && lb.retry.Visible() })
	lb.retry.Activate()
	pumpUntil(t, "retried picture", func() bool { return lb.full && !lb.status.Visible() })
	if lb.status.Visible() {
		t.Fatal("status kept after the retry")
	}

	// Closing mid-download cancels the download the lightbox started.
	lb = testLightbox(t, h, fake.M4GroupID, m4Message(t, fb, fake.M4GroupID, fake.M4MsgImageNoThumb))
	d := mediaDownloadsFor(h)
	pumpUntil(t, "downloading", func() bool { return d.Downloading(fake.M4GroupID, fake.M4MsgImageNoThumb) })
	lb.close()
	if d.Downloading(fake.M4GroupID, fake.M4MsgImageNoThumb) {
		t.Fatal("download kept after close")
	}
}

// fakeVideo records the lightbox's use of an inline player.
type fakeVideo struct {
	w                 *gtk.Box
	toggles, releases int
	path              string
	gif               bool
}

func (v *fakeVideo) Widget() gtk.Widgetter { return v.w }
func (v *fakeVideo) TogglePlay()           { v.toggles++ }
func (v *fakeVideo) Release()              { v.releases++ }

func TestLightboxCloseReleasesStream(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	video := m4Message(t, fb, fake.M4ChatID, fake.M4MsgVideo)

	var made []*fakeVideo
	prevPlayer, prevLaunch := lightboxPlayer, lightboxLaunch
	t.Cleanup(func() { lightboxPlayer, lightboxLaunch = prevPlayer, prevLaunch })
	lightboxPlayer = func(_ *Host, path string, gif bool) lightboxVideo {
		v := &fakeVideo{w: gtk.NewBox(gtk.OrientationVertical, 0), path: path, gif: gif}
		made = append(made, v)
		return v
	}
	launched := ""
	lightboxLaunch = func(_ *Host, _ model.Chat, _ model.Message, path string) { launched = path }

	// With a player: autoplay inline; Space toggles; closing releases.
	lb := testLightbox(t, h, fake.M4ChatID, video)
	pumpUntil(t, "player", func() bool { return lb.video != nil })
	v := made[0]
	if v.path == "" || v.gif || lb.sw.Visible() || !lb.videoSlot.Visible() || lb.play.Visible() {
		t.Fatalf("player %+v stage %v slot %v", v, lb.sw.Visible(), lb.videoSlot.Visible())
	}
	if !lb.key(gdk.KEY_space, 0) || v.toggles != 1 {
		t.Fatalf("space toggles %d", v.toggles)
	}
	lb.close()
	if v.releases != 1 || lb.video != nil || lb.videoSlot.FirstChild() != nil || lb.loader != nil || lb.pic.Paintable() != nil || lb.spinner.Spinning() {
		t.Fatalf("after close: releases %d video %v loader %v", v.releases, lb.video, lb.loader)
	}

	// Moving to another item releases the player too.
	lb = testLightbox(t, h, fake.M4ChatID, video)
	pumpUntil(t, "player", func() bool { return lb.video != nil && !lb.olderBusy && !lb.newerBusy })
	lb.step(true) // the GIF (older)
	if made[1].releases != 1 || lb.msg.ID != fake.M4MsgGIF {
		t.Fatalf("step: releases %d shows %s", made[1].releases, lb.msg.ID)
	}
	pumpUntil(t, "gif player", func() bool { return lb.video != nil })
	if !made[2].gif {
		t.Fatal("GIF not flagged")
	}
	lb.close()
	if made[2].releases != 1 {
		t.Fatal("GIF player not released")
	}

	// A player that fails falls back to the external player.
	lightboxPlayer = func(*Host, string, bool) lightboxVideo { panic("no media backend") }
	lb = testLightbox(t, h, fake.M4ChatID, video)
	pumpUntil(t, "launched", func() bool { return launched != "" })
	if lb.video != nil || !lb.play.Visible() {
		t.Fatal("failed player left state behind")
	}

	// No player: the poster with a play button; play opens externally.
	lightboxPlayer = nil
	launched = ""
	lb = testLightbox(t, h, fake.M4ChatID, video)
	pumpUntil(t, "poster", func() bool { return lb.thumbDone })
	if !lb.play.Visible() || lb.tex == nil || launched != "" {
		t.Fatalf("poster: play %v tex %v launched %q", lb.play.Visible(), lb.tex, launched)
	}
	lb.play.GrabFocus()
	if lb.key(gdk.KEY_space, 0) {
		t.Fatal("Space stolen from the focused play button")
	}
	lb.root.GrabFocus()
	lb.key(gdk.KEY_space, 0)
	pumpUntil(t, "launched", func() bool { return launched != "" })
	if !lb.play.Visible() || lb.video != nil {
		t.Fatal("external launch changed the poster")
	}
	// A poster does not zoom; a click on it plays.
	lb.key(gdk.KEY_plus, 0)
	if lb.z.Zoomed() || lb.scrolled(0, -1, gdk.ControlMask, gdk.ScrollUnitWheel) {
		t.Fatal("zoomed a video poster")
	}
	launched = ""
	lb.clicked(float64(lb.vw)/2, float64(lb.vh)/2)
	pumpUntil(t, "launched by click", func() bool { return launched != "" })
	if lb.closed {
		t.Fatal("poster click closed")
	}
}

func TestLightboxEvents(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImagePortrait))
	pumpUntil(t, "neighbours", func() bool { return !lb.olderBusy && !lb.newerBusy && lb.nav.Len() == 5 })

	// Progress of the shown item: the percentage.
	md := *lb.msg.Media
	md.State, md.Progress = model.MediaDownloading, 42
	lb.full = false
	onLightboxProgress(h, model.Event{Type: model.EventMediaProgress, ChatID: fake.M4ChatID, MessageIDs: []string{lb.msg.ID}, Media: &md})
	if !lb.busy.Visible() || lb.progress.Text() != "42 %" || lb.msg.Media.Progress != 42 {
		t.Fatalf("progress %v %q", lb.busy.Visible(), lb.progress.Text())
	}
	// Of a neighbour: kept for when it is shown.
	md2 := model.Media{State: model.MediaFailed}
	onLightboxProgress(h, model.Event{ChatID: fake.M4ChatID, MessageIDs: []string{fake.M4MsgImage}, Media: &md2})
	if i := lb.nav.index(fake.M4MsgImage); lb.nav.items[i].Media.State != model.MediaFailed {
		t.Fatal("neighbour media not updated")
	}
	// Other chats, missing fields: ignored.
	onLightboxProgress(h, model.Event{ChatID: "other", MessageIDs: []string{lb.msg.ID}, Media: &md2})
	onLightboxProgress(h, model.Event{ChatID: fake.M4ChatID, Media: &md2})
	onLightboxRemoved(h, model.Event{ChatID: "other", MessageIDs: []string{lb.msg.ID}})
	if lb.closed {
		t.Fatal("closed by another chat's delete")
	}
	// A deleted neighbour disappears; the deleted shown item closes.
	onLightboxRemoved(h, model.Event{ChatID: fake.M4ChatID, MessageIDs: []string{fake.M4MsgImage}})
	if lb.nav.index(fake.M4MsgImage) >= 0 || lb.prev.Visible() {
		t.Fatal("deleted neighbour kept")
	}
	onLightboxRemoved(h, model.Event{ChatID: fake.M4ChatID, MessageIDs: []string{lb.msg.ID}})
	if !lb.closed {
		t.Fatal("deleting the shown message did not close")
	}
	onLightboxProgress(h, model.Event{ChatID: fake.M4ChatID, MessageIDs: []string{"x"}, Media: &md2})
	onLightboxRemoved(h, model.Event{ChatID: fake.M4ChatID, MessageIDs: []string{"x"}})
}

func TestOpenLightboxByID(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	var got []bool
	done := func(ok bool) { got = append(got, ok) }
	// Not loaded in a chat view: found through the gallery.
	openLightboxByID(h, fake.M4ChatID, fake.M4MsgVideo, done)
	pumpUntil(t, "found", func() bool { return len(got) == 1 })
	lb := lightboxSlotOf(h).cur
	if !got[0] || lb == nil || lb.msg.ID != fake.M4MsgVideo {
		t.Fatalf("by id: %v", got)
	}
	t.Cleanup(lb.release)
	openLightboxByID(h, fake.M4ChatID, "nope", done)
	pumpUntil(t, "not found", func() bool { return len(got) == 2 })
	openLightboxByID(h, "", "x", done)
	openLightboxByID(nil, "c", "x", nil)
	h2 := mediaContext(&stubBackend{}).host()
	openLightboxByID(h2, "c", "x", done)
	if len(got) != 4 || got[1] || got[2] || got[3] {
		t.Fatalf("results %v", got)
	}
	// openLightboxFor (the gallery's entry point).
	openLightboxFor(h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
	if cur := lightboxSlotOf(h).cur; cur == nil || cur.msg.ID != fake.M4MsgImage || cur.chat.ID != fake.M4ChatID {
		t.Fatal("openLightboxFor")
	}
	lightboxSlotOf(h).cur.release()
}

// TestLightboxPageGTK runs the real UI: the bubble's viewer hook opens
// the lightbox as a full page; Escape, the app's Escape rule, a chat
// switch and logout close it, its OnClose running each time.
func TestLightboxPageGTK(t *testing.T) {
	registerLightboxForTest(t)
	fb := lbFake(t)
	var lb *lightbox
	open := func(id string) uiStep {
		return uiStep{"open " + id, func(u *ui) bool {
			h := u.c.host()
			m, ok := h.Message(fake.M4ChatID, id)
			if !ok {
				return false
			}
			if !openMediaViewer(h, mustOpenChat(h), m) {
				failf("no media viewer")
			}
			lb = lightboxSlotOf(h).cur
			return true
		}}
	}
	shown := uiStep{"shown", func(u *ui) bool {
		return u.fullPages.top() == lightboxPageID && lb != nil && lb.root.Mapped() && lb.root.IsFocus() && lb.layer != nil
	}}
	gone := func(what string) uiStep {
		return uiStep{"closed by " + what, func(u *ui) bool {
			if u.fullPages.top() == lightboxPageID || !lb.closed || lightboxSlotOf(u.c.host()).cur != nil || lb.layer != nil {
				failf("%s: page %q closed %v", what, u.fullPages.top(), lb.closed)
			}
			return true
		}}
	}
	runUISteps(t, fb, Options{SelectChat: fake.M4ChatID},
		steps(stepLoaded, stepOpen(fake.M4ChatID),
			uiStep{"focus the composer", func(u *ui) bool {
				u.chatView.input.focus()
				return u.chatView.input.view.IsFocus()
			}},
			open(fake.M4MsgImage), shown,
			uiStep{"Escape", func(u *ui) bool { lb.key(gdk.KEY_Escape, 0); return true }}, gone("Escape"),
			uiStep{"focus given back", func(u *ui) bool {
				if !u.chatView.input.view.IsFocus() {
					failf("focus not given back to the composer: %T", u.window.Focus())
				}
				return true
			}},
			open(fake.M4MsgImage), shown,
			uiStep{"app escape", func(u *ui) bool { return u.escape() }}, gone("app Escape"),
			open(fake.M4MsgImagePortrait), shown,
			uiStep{"switch chat", func(u *ui) bool { u.sidebar.Select(fake.M4GroupID); return true }}, gone("chat switch"),
			stepOpen(fake.M4ChatID),
			open(fake.M4MsgImage), shown,
			uiStep{"logout", func(u *ui) bool { u.loggedOut(); return true }}, gone("logout"),
		)...)
}

// mustOpenChat is the open chat (zero without one).
func mustOpenChat(h *Host) model.Chat {
	c, _ := h.OpenChat()
	return c
}

func TestLightboxBrokenAndExpired(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	h := mediaContext(&stubBackend{}).host()
	// A corrupt file without a thumbnail: the status says so.
	bad := filepath.Join(t.TempDir(), "bad.png")
	if err := os.WriteFile(bad, []byte("not a picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	lb := testLightbox(t, h, "c@s.whatsapp.net", readyImage("bad", bad, 64, 64))
	pumpUntil(t, "decode failure", func() bool { return lb.fullDone })
	if !lb.status.Visible() || lb.statusMsg.Text() != "Couldn't open this picture" || lb.busy.Visible() || !lb.settled() {
		t.Fatalf("broken: %v %q", lb.status.Visible(), lb.statusMsg.Text())
	}
	// A remote picture without a media service: nothing to load.
	remote := readyImage("remote", "", 64, 64)
	remote.Media.State = model.MediaRemote
	lb = testLightbox(t, h, "c@s.whatsapp.net", remote)
	if !lb.fullDone || lb.tex != nil {
		t.Fatal("remote without a service")
	}
	// An expired video: the label, no play button.
	video := model.Message{ID: "v", ChatID: "c@s.whatsapp.net", Kind: model.KindVideo, Media: &model.Media{State: model.MediaExpired}}
	lb = testLightbox(t, h, "c@s.whatsapp.net", video)
	if !lb.status.Visible() || lb.play.Visible() || lb.statusMsg.Text() != "Media expired" {
		t.Fatal("expired video")
	}
	lb.togglePlay() // nothing to play
	if lb.video != nil {
		t.Fatal("played an expired video")
	}
}

func TestLightboxButtonsKeepKeyboardFocus(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImagePortrait))
	navIdle := func() bool { return !lb.olderBusy && !lb.newerBusy }
	pumpUntil(t, "neighbours", func() bool { return navIdle() && lb.nav.Len() == 5 })
	// A click never moves the focus off the lightbox.
	for _, b := range []*gtk.Button{lb.prev, lb.next, lb.closeBtn, lb.save, lb.retry, lb.play} {
		if b.FocusOnClick() {
			t.Fatalf("%s takes the focus on click", b.TooltipText())
		}
	}
	// A side button reached with Tab and pressed to the end hides: the
	// focus goes back to the lightbox, whose keys work on.
	lb.next.GrabFocus()
	for lb.next.Visible() {
		lb.step(false)
		pumpUntil(t, "nav idle", navIdle)
	}
	if lb.msg.ID != fake.M4MsgVideo || !lb.root.IsFocus() {
		t.Fatalf("at %s, root focus %v", lb.msg.ID, lb.root.IsFocus())
	}
	lb.prev.GrabFocus()
	for lb.prev.Visible() {
		lb.step(true)
		pumpUntil(t, "nav idle", navIdle)
	}
	if lb.msg.ID != fake.M4MsgImage || !lb.root.IsFocus() {
		t.Fatalf("at %s, root focus %v", lb.msg.ID, lb.root.IsFocus())
	}
	// A visible focused button keeps the focus.
	lb.next.GrabFocus()
	lb.updateNav()
	if !lb.next.IsFocus() {
		t.Fatal("visible button lost the focus")
	}
}

func TestLightboxGestures(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
	pumpUntil(t, "full picture", func() bool { return lb.full && lb.settled() })
	cx, cy := float64(lb.vw)/2, float64(lb.vh)/2

	// Drag: nothing at fit; pans from where a zoomed drag began.
	lb.dragZ = lb.z
	lb.dragged(40, 40)
	if lb.z.Zoomed() || lb.z.OffX != 0 {
		t.Fatalf("drag at fit %+v", lb.z)
	}
	lb.setZoom(zoomState{Scale: 2})
	lb.dragZ = lb.z
	start := lb.z
	lb.dragged(-50, -5) // the content is 1280×720: 20 px to pan vertically
	if !fnear(lb.z.OffX, start.OffX+50) || !fnear(lb.z.OffY, start.OffY+5) {
		t.Fatalf("drag %+v → %+v", start, lb.z)
	}

	// Pinch: relative to the zoom when it began, clamped, bad scales ignored.
	lb.setZoom(fitZoom())
	lb.pinchZ = lb.z
	lb.pinched(1.5, cx, cy)
	if !fnear(lb.z.Scale, 1.5) {
		t.Fatalf("pinch 1.5 → %v", lb.z.Scale)
	}
	lb.pinched(3, cx, cy)
	if !fnear(lb.z.Scale, 3) {
		t.Fatalf("pinch 3 → %v", lb.z.Scale)
	}
	lb.pinched(100, cx, cy)
	if !fnear(lb.z.Scale, maxZoom) {
		t.Fatalf("pinch clamps %v", lb.z.Scale)
	}
	for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		lb.pinched(bad, cx, cy)
		if !fnear(lb.z.Scale, maxZoom) {
			t.Fatalf("pinch %v changed the zoom: %v", bad, lb.z.Scale)
		}
	}
	lb.pinched(0.1, cx, cy)
	if lb.z.Zoomed() {
		t.Fatalf("pinch out %v", lb.z.Scale)
	}

	// Scroll without Ctrl at fit, or on a closed lightbox: not handled.
	if lb.scrolled(0, 1, 0, gdk.ScrollUnitWheel) {
		t.Fatal("scroll at fit handled")
	}
	// Clicks: backdrop closes; a closed lightbox ignores everything.
	lb.clicked(2, 2)
	if !lb.closed {
		t.Fatal("backdrop click")
	}
	z := lb.z
	lb.dragged(10, 10)
	lb.pinched(2, cx, cy)
	lb.clicked(cx, cy)
	if lb.scrolled(0, -1, gdk.ControlMask, gdk.ScrollUnitWheel) || lb.z != z {
		t.Fatal("closed lightbox reacted")
	}
}

func TestLightboxRedecodesOnGrowth(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb, _ := testLightboxWin(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
	pumpUntil(t, "full picture", func() bool { return lb.full && lb.settled() })
	// A tiny stage: decoded again (Retry) at a small box (the stage at
	// the window's scale), the picture (640×360) is limited by it.
	lb.root.SetSizeRequest(40, 40)
	waitStage(t, lb, 40, 40)
	lb.reload()
	pumpUntil(t, "small decode", func() bool { return lb.full && lb.settled() })
	bw, bh := lightboxDecodeBox(40, 40, lb.scale(), lb.z.Scale)
	if bw >= 640 {
		t.Skipf("scale %d: the smallest box does not limit the picture", lb.scale())
	}
	if lb.tex.W != bw || lb.fullBox != [2]int{bw, bh} {
		t.Fatalf("small decode %d×%d box %v want %d", lb.tex.W, lb.tex.H, lb.fullBox, bw)
	}
	// Grown a little (< 25 %): kept.
	lb.root.SetSizeRequest(48, 48)
	waitStage(t, lb, 48, 48)
	if !lb.fullDone || lb.fullBox != [2]int{bw, bh} {
		t.Fatalf("redecoded on small growth: %v", lb.fullBox)
	}
	// Grown a lot: decoded again; the old picture stays shown meanwhile.
	lb.root.SetSizeRequest(testStageW, testStageH)
	waitStage(t, lb, testStageW, testStageH)
	if lb.tex == nil {
		t.Fatal("picture dropped while decoding again")
	}
	pumpUntil(t, "large decode", func() bool { return lb.full && lb.settled() && lb.tex.W == 640 })
	// Not limited any more (the file is smaller than the box): growing
	// further does not decode again.
	box := lb.fullBox
	lb.maybeRedecode(4000, 4000)
	if !lb.fullDone || lb.fullBox != box {
		t.Fatal("redecoded a picture its box did not limit")
	}
}

// The full picture is decoded for the fitted view first; zooming in
// decodes it again at the size the zoom shows (the fitted texture stays
// shown meanwhile).
func TestLightboxZoomRedecodes(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb, _ := testLightboxWin(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
	pumpUntil(t, "full picture", func() bool { return lb.full && lb.settled() })
	lb.root.SetSizeRequest(160, 160)
	waitStage(t, lb, 160, 160)
	lb.reload()
	pumpUntil(t, "fitted decode", func() bool { return lb.full && lb.settled() })
	if s := lb.scale(); 160*s >= 640 {
		t.Skipf("scale %d: the fitted box does not limit the picture", s)
	}
	if fit := lb.tex.W; fit >= 640 {
		t.Fatalf("fitted decode %d wide: decoded for the largest zoom up front", fit)
	}
	// Zooming in step by step (keys, wheel notches) decodes once the zoom
	// rests, not at every 25 % step.
	var decodes atomic.Int32
	orig := lb.loader.decode
	lb.loader.decode = func(ctx context.Context, k textureKey) (decodeResult, error) {
		decodes.Add(1)
		return orig(ctx, k)
	}
	for lb.z.Scale < maxZoom {
		lb.zoomCentre(zoomStep)
		pumpFor(20 * time.Millisecond)
	}
	if lb.tex == nil {
		t.Fatal("picture dropped while zooming")
	}
	pumpUntil(t, "zoomed decode", func() bool { return lb.full && lb.settled() && lb.tex.W == 640 })
	if n := decodes.Load(); n != 1 {
		t.Errorf("zooming 1× → 4× decoded %d times, want once", n)
	}
	// Zoomed back out, the picture is decoded at the shown size again (after
	// a pause): the full-resolution one is not kept.
	lb.setZoom(fitZoom())
	pumpUntil(t, "fitted again", func() bool { return lb.full && lb.settled() && lb.tex.W < 640 })
	if lb.loader.cache != nil && lb.loader.cache.Len() != 0 {
		t.Error("the zoomed decode stays cached after zooming out")
	}
}

func TestLightboxVideoWithoutFile(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	prevPlayer, prevLaunch := lightboxPlayer, lightboxLaunch
	t.Cleanup(func() { lightboxPlayer, lightboxLaunch = prevPlayer, prevLaunch })
	lightboxPlayer = nil
	launched := ""
	lightboxLaunch = func(_ *Host, _ model.Chat, _ model.Message, path string) { launched = path }

	// No media service and no downloaded file: it says so.
	h := mediaContext(&stubBackend{}).host()
	video := model.Message{ID: "v", ChatID: "c@s.whatsapp.net", Kind: model.KindVideo, Media: &model.Media{State: model.MediaRemote}}
	lb := testLightbox(t, h, "c@s.whatsapp.net", video)
	if !lb.play.Visible() {
		t.Fatal("no play button")
	}
	lb.togglePlay()
	if lb.play.Visible() || !lb.status.Visible() || lb.statusMsg.Text() != "Media unavailable" || lb.retry.Visible() || launched != "" {
		t.Fatalf("no service: play %v status %q", lb.play.Visible(), lb.statusMsg.Text())
	}

	// A download cancelled under it: the play button comes back.
	fb := m4Fake(t, 300*time.Millisecond)
	h2 := mediaContext(fb).host()
	remote := m4Message(t, fb, fake.M4GroupID, fake.M4MsgRemote)
	remote.Kind = model.KindVideo
	lb = testLightbox(t, h2, fake.M4GroupID, remote)
	lb.play.GrabFocus()
	lb.togglePlay()
	d := mediaDownloadsFor(h2)
	pumpUntil(t, "downloading", func() bool { return d.Downloading(fake.M4GroupID, fake.M4MsgRemote) })
	if lb.play.Visible() || !lb.root.IsFocus() {
		t.Fatal("play button kept while downloading (or the focus lost)")
	}
	d.Cancel(fake.M4GroupID, fake.M4MsgRemote)
	pumpUntil(t, "play again", func() bool { return lb.play.Visible() })
	if lb.status.Visible() || launched != "" {
		t.Fatalf("cancelled: status %q launched %q", lb.statusMsg.Text(), launched)
	}
}

func TestLightboxLoadEdgeCases(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := m4Fake(t, 80*time.Millisecond)
	h := mediaContext(fb).host()
	image := m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage)
	lb := testLightbox(t, h, fake.M4ChatID, image)
	pumpUntil(t, "full picture", func() bool { return lb.settled() })

	// No media (a stale item): the status, nothing to load.
	lb.show(model.Message{ID: "none", ChatID: fake.M4ChatID, Kind: model.KindImage})
	if !lb.status.Visible() || lb.statusMsg.Text() != "Media unavailable" || !lb.settled() {
		t.Fatalf("no media: %q", lb.statusMsg.Text())
	}

	// A thumbnail file evicted from its cache: asked from the backend again.
	evicted := image
	md := *image.Media
	md.ThumbPath = filepath.Join(t.TempDir(), "gone.jpg")
	evicted.Media = &md
	lb.show(evicted)
	pumpUntil(t, "thumbnail recreated", func() bool { return lb.thumbDone && lb.settled() })
	if lb.tex == nil || !lb.full {
		t.Fatal("picture missing after a recreated thumbnail")
	}

	// Moving on while the item still loads: its late results are ignored.
	lb.show(m4Message(t, fb, fake.M4GroupID, fake.M4MsgRemote))
	lb.show(image)
	pumpUntil(t, "settled after a quick move", func() bool { return lb.settled() })
	if lb.msg.ID != fake.M4MsgImage || !lb.full || lb.status.Visible() {
		t.Fatalf("late results leaked: %s full %v", lb.msg.ID, lb.full)
	}
	pumpFor(200 * time.Millisecond) // the abandoned download finishes or is cancelled
	if lb.msg.ID != fake.M4MsgImage || lb.status.Visible() {
		t.Fatal("abandoned item changed the shown one")
	}

	// The server says expired only when asked.
	expired := m4Message(t, fb, fake.M4GroupID, fake.M4MsgExpired)
	emd := *expired.Media
	emd.State = model.MediaRemote
	expired.Media = &emd
	lb.chat = model.Chat{ID: fake.M4GroupID}
	lb.show(expired)
	pumpUntil(t, "expired on fetch", func() bool { return lb.fullDone && lb.status.Visible() })
	if lb.statusMsg.Text() != "Media expired" || lb.retry.Visible() {
		t.Fatalf("expired on fetch: %q", lb.statusMsg.Text())
	}

	// A closed lightbox decodes nothing.
	lb.close()
	lb.decodeFull(md.LocalPath)
	if lb.tex != nil {
		t.Fatal("decoded after close")
	}
}

// TestLightboxGestureSignals drives the stage's controllers through their
// signals (the handlers the gestures call).
func TestLightboxGestureSignals(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	lb := testLightbox(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
	pumpUntil(t, "full picture", func() bool { return lb.full && lb.settled() })
	cx, cy := float64(lb.vw)/2, float64(lb.vh)/2
	ctrls := lb.sw.ObserveControllers()
	emit := func(want string, signal string, args ...any) {
		t.Helper()
		for i := range ctrls.NItems() {
			obj := ctrls.Item(i)
			if obj == nil || obj.TypeFromInstance().Name() != want {
				continue
			}
			obj.Emit(signal, args...)
			return
		}
		t.Fatalf("no %s on the stage", want)
	}
	emit("GtkEventControllerMotion", "enter", cx, cy)
	emit("GtkEventControllerMotion", "motion", cx+1, cy+1)
	if lb.px != cx+1 || lb.py != cy+1 {
		t.Fatalf("pointer %v,%v", lb.px, lb.py)
	}
	emit("GtkGestureClick", "released", 1, cx, cy) // on the picture: zoom
	if !lb.z.Zoomed() {
		t.Fatal("click did not zoom")
	}
	emit("GtkGestureClick", "released", 2, cx, cy) // a double click's second press: ignored
	emit("GtkGestureDrag", "drag-begin", cx, cy)
	start := lb.z
	emit("GtkGestureDrag", "drag-update", -10.0, 0.0)
	if !fnear(lb.z.OffX, start.OffX+10) {
		t.Fatalf("drag %v → %v", start.OffX, lb.z.OffX)
	}
	lb.setZoom(zoomState{Scale: 2}) // 1280×720 on 900×700: room to pan both ways
	before := lb.z
	emit("GtkEventControllerScroll", "scroll", 0.0, 1.0)
	if lb.z.OffY <= before.OffY {
		t.Fatalf("wheel pan %+v → %+v", before, lb.z)
	}
	lb.pinchZ = lb.z                             // "begin" takes a GdkEventSequence, which cannot be emitted
	emit("GtkGestureZoom", "scale-changed", 2.0) // no touch points: no centre, ignored
	if !lb.z.Zoomed() || lb.closed {
		t.Fatal("pinch without points changed the zoom")
	}
}

func TestLightboxDropsFullTextures(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	msg := m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage)
	before := livePictureBuffers()
	lb := testLightbox(t, h, fake.M4ChatID, msg)
	waitPicture := func() {
		t.Helper()
		pumpUntil(t, "one full picture", func() bool {
			return lb.full && lb.settled() && livePictureBuffers() == before+1
		})
		if lb.loader.cache != nil {
			t.Fatal("full-size pictures should not be cached")
		}
	}
	waitPicture()
	// Keep the viewer alive while replacing the first picture. The frame
	// clock may keep the old texture through the next paint.
	lb.show(m4Message(t, fb, fake.M4ChatID, fake.M4MsgImagePortrait))
	waitPicture()
	lb.close()
	if lb.tex != nil || lb.pic.Paintable() != nil || lb.loader != nil {
		t.Fatal("viewer retained display or decoder after close")
	}
	pumpUntil(t, "full-size pixels freed", func() bool { return livePictureBuffers() == before })
}

func TestLightboxCancelDownloadFromSpinner(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := m4Fake(t, 2*time.Second)
	h := mediaContext(fb).host()
	msg := m4Message(t, fb, fake.M4GroupID, fake.M4MsgRemote)
	lb := testLightbox(t, h, fake.M4GroupID, msg)
	defer lb.close()
	pumpUntil(t, "cancel button", func() bool { return lb.fetching && lb.transfer.busy.Visible() })
	if !lb.transfer.ring.Visible() || !lb.transfer.busy.Activate() {
		t.Fatal("missing transfer control")
	}
	pumpUntil(t, "cancelled", func() bool { return !lb.fetching && lb.retry.Visible() && lb.status.Visible() })
	if lb.full || mediaDownloadsFor(h).Downloading(fake.M4GroupID, msg.ID) {
		t.Fatal("download continued")
	}
}

// TestLightboxFadesWithPicture runs the real UI: a closed lightbox keeps
// its picture while its page fades out and drops it once the page has
// left (at once without animations); a video's player is released at
// the close, its poster showing for the fade; a lightbox reopened during
// the fade keeps its own picture.
func TestLightboxFadesWithPicture(t *testing.T) {
	registerLightboxForTest(t)
	fb := lbFake(t)
	var made []*fakeVideo
	prevPlayer := lightboxPlayer
	t.Cleanup(func() { lightboxPlayer = prevPlayer })
	lightboxPlayer = func(_ *Host, path string, gif bool) lightboxVideo {
		v := &fakeVideo{w: gtk.NewBox(gtk.OrientationVertical, 0), path: path, gif: gif}
		made = append(made, v)
		return v
	}
	var lb, old *lightbox
	layer := func(u *ui) *gtk.Stack { return u.fullPages.layer }
	open := func(id string) uiStep {
		return uiStep{"open " + id, func(u *ui) bool {
			h := u.c.host()
			m, ok := h.Message(fake.M4ChatID, id)
			if !ok {
				return false
			}
			openLightbox(h, mustOpenChat(h), m)
			lb = lightboxSlotOf(h).cur
			return true
		}}
	}
	pictured := uiStep{"picture shown", func(u *ui) bool {
		return lb.root.Mapped() && lb.pic.Paintable() != nil && !layer(u).TransitionRunning()
	}}
	closing := func(what string) uiStep {
		return uiStep{what, func(u *ui) bool {
			lb.close()
			if !lb.closed || lb.pic.Paintable() == nil || !inStack(layer(u), lb.root) || !layer(u).TransitionRunning() {
				failf("%s: picture %v in layer %v fading %v", what, lb.pic.Paintable() != nil, inStack(layer(u), lb.root), layer(u).TransitionRunning())
			}
			return true
		}}
	}
	removed := func(what string, l func() *lightbox) uiStep {
		return uiStep{what, func(u *ui) bool {
			if inStack(layer(u), l().root) {
				return false
			}
			if l().pic.Paintable() != nil || l().tex != nil {
				failf("%s: picture kept after the page left", what)
			}
			return true
		}}
	}
	runUISteps(t, fb, Options{SelectChat: fake.M4ChatID},
		steps(stepLoaded, stepOpen(fake.M4ChatID),
			open(fake.M4MsgImage), patient(pictured, 3),
			closing("close an image"),
			patient(removed("image faded out", func() *lightbox { return lb }), 3),

			// A video: the player goes at the close, the poster stays.
			open(fake.M4MsgVideo),
			patient(uiStep{"playing", func(*ui) bool { return lb.video != nil && lb.thumbDone && !lb.olderBusy && !lb.newerBusy }}, 3),
			stepSettle("video page shown", 300*time.Millisecond),
			uiStep{"close the video", func(u *ui) bool {
				v := made[len(made)-1]
				lb.close()
				if v.releases != 1 || lb.video != nil || lb.videoSlot.FirstChild() != nil || !lb.sw.Visible() || lb.pic.Paintable() == nil {
					failf("video close: releases %d slot %v poster %v %v", v.releases, lb.videoSlot.FirstChild() != nil, lb.sw.Visible(), lb.pic.Paintable() != nil)
				}
				return true
			}},
			patient(removed("video faded out", func() *lightbox { return lb }), 3),

			// Reopened while the closed one fades: each keeps its own.
			open(fake.M4MsgImage), patient(pictured, 3),
			uiStep{"close and reopen", func(u *ui) bool {
				old = lb
				old.close()
				return true
			}},
			open(fake.M4MsgImagePortrait),
			uiStep{"old still fading", func(u *ui) bool {
				if old.pic.Paintable() == nil || !inStack(layer(u), old.root) || lb == old {
					failf("reopen: old picture %v in layer %v", old.pic.Paintable() != nil, inStack(layer(u), old.root))
				}
				return true
			}},
			patient(removed("old faded out", func() *lightbox { return old }), 3),
			patient(pictured, 3),
			uiStep{"new kept its picture", func(u *ui) bool {
				if lb.closed || u.fullPages.top() != lightboxPageID {
					failf("reopened lightbox closed")
				}
				return true
			}},

			// Without animations the page and its picture go at once.
			uiStep{"no animations", func(u *ui) bool {
				was := setAnimations(false)
				defer setAnimations(was)
				lb.close()
				if inStack(layer(u), lb.root) || lb.pic.Paintable() != nil || lb.tex != nil {
					failf("without animations: in layer %v picture %v", inStack(layer(u), lb.root), lb.pic.Paintable() != nil)
				}
				return true
			}},
		)...)
}
