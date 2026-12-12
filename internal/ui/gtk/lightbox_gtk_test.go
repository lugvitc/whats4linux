// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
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

// testLightbox opens msg in a component lightbox shown in a 900×700
// window (no full UI: Host.ShowPage is a no-op).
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
	win.Present()
	t.Cleanup(win.Destroy)
	pumpUntil(t, "allocated", func() bool { return lb.root.Width() >= 800 && lb.root.Height() >= 600 })
	pumpFor(20 * time.Millisecond) // the idle relayout after the first allocation
	return lb, win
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
	lb, win := testLightboxWin(t, h, fake.M4ChatID, m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage))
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
	win.SetDefaultSize(500, 400)
	pumpUntil(t, "relayout", func() bool { return lb.vw < 600 && lb.fw < 640 })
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
	lightboxLaunch = func(_ *gtk.Window, path string) { launched = path }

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
			open(fake.M4MsgImage), shown,
			uiStep{"Escape", func(u *ui) bool { lb.key(gdk.KEY_Escape, 0); return true }}, gone("Escape"),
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
