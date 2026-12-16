// GTK display tests of the story viewer (see sidebar_gtk_test.go for why
// they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// storyMediaStub serves FetchMedia/MediaThumbnail from fixed answers.
type storyMediaStub struct {
	*sidebarBackend
	fetch   func(id string) (model.Media, error)
	thumb   string
	fetches atomic.Int32
}

func (s *storyMediaStub) FetchMedia(_ context.Context, _, id string) (model.Media, error) {
	s.fetches.Add(1)
	return s.fetch(id)
}
func (s *storyMediaStub) MediaThumbnail(context.Context, string, string) (string, error) {
	return s.thumb, nil
}
func (s *storyMediaStub) SaveMediaAs(context.Context, string, string, string) error { return nil }
func (s *storyMediaStub) MediaFileName(context.Context, string, string) (string, error) {
	return "", nil
}
func (s *storyMediaStub) SendMedia(context.Context, string, model.Attachment, model.SendOptions) (model.Message, error) {
	return model.Message{}, errors.New("no")
}

func testPNG() string { return filepath.Join("testdata", "media", "alpha.png") }

func storyImage(id, caption string, md *model.Media) model.Message {
	m := stMsgAt(id, "s@s.whatsapp.net", time.Now())
	m.Kind, m.Text, m.Media = model.KindImage, caption, md
	return m
}

func storyGroup(ms ...model.Message) model.StatusGroup {
	return model.StatusGroup{SenderID: "s@s.whatsapp.net", Name: "Sam", Updates: ms}
}

func TestStatusViewerKeys(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	now := time.Now()
	g := storyGroup(stMsgAt("t1", "s", now), stMsgAt("t2", "s", now), stMsgAt("t3", "s", now))
	v := openStoryViewer(h, g) // no window: ShowPage is a no-op
	if v == nil || storyViewerOf(h) != v || v.name.Text() != "Sam" || !v.text.Visible() || v.text.Text() != "t1" {
		t.Fatal("viewer not shown")
	}
	if !v.key(storyKeyFor("Right")) || v.p.Index() != 1 || v.text.Text() != "t2" {
		t.Fatalf("→ idx %d", v.p.Index())
	}
	if !v.key(storyKeyFor("Left")) || v.p.Index() != 0 {
		t.Fatal("←")
	}
	v.advance(time.Second)
	v.key(storyKeyFor("Left")) // first: restart
	if v.p.Index() != 0 || v.p.Fraction(0) != 0 {
		t.Fatal("restart")
	}
	if !v.key(storyKeyFor("space")) || !v.p.Paused() || !v.root.HasCSSClass("paused") {
		t.Fatal("space did not pause")
	}
	v.advance(time.Hour)
	if v.p.Index() != 0 {
		t.Fatal("advanced while paused")
	}
	v.key(storyKeyPause)
	if v.p.Paused() || v.root.HasCSSClass("paused") {
		t.Fatal("space did not resume")
	}
	if v.key(storyKeyFor("a")) {
		t.Fatal("unrelated key used")
	}
	// Click zones.
	v.clickAt(250, 300)
	v.clickAt(150, 300) // middle: nothing
	if v.p.Index() != 1 {
		t.Fatalf("right third idx %d", v.p.Index())
	}
	v.clickAt(10, 300)
	if v.p.Index() != 0 {
		t.Fatal("left third")
	}
	if !v.key(storyKeyFor("Escape")) || !v.closed || storyViewerOf(h) != nil {
		t.Fatal("Esc did not close")
	}
	// Everything after close is inert.
	v.next()
	v.prev()
	v.togglePause()
	v.advance(time.Hour)
	v.showItem()
	v.close()
	if v.tick != 0 {
		t.Fatal("timer after close")
	}
	if openStoryViewer(h, model.StatusGroup{}) != nil {
		t.Fatal("empty group opened")
	}
}

func TestStatusViewerAutoAdvance(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	now := time.Now()
	v := openStoryViewer(h, storyGroup(stMsgAt("t1", "s", now), stMsgAt("t2", "s", now)))
	clock := now
	v.now = func() time.Time { return clock }
	v.last = clock
	// Fake clock-driven ticks of 50 ms.
	for i := 0; i < 1000 && !v.closed; i++ {
		clock = clock.Add(storyTick)
		v.onTick()
		if want := min((i+1)/100, 1); v.p.Index() != want {
			t.Fatalf("tick %d: update %d, want %d", i, v.p.Index(), want)
		}
		if v.closed && i != 199 {
			t.Fatalf("closed at tick %d", i)
		}
	}
	if !v.closed || v.p.Index() != 1 {
		t.Fatalf("closed %v idx %d", v.closed, v.p.Index())
	}
	// Next past the last closes too; unsupported and video kinds.
	m := stMsgAt("u", "s", now)
	m.Kind = model.KindAudio
	vid := stMsgAt("v", "s", now)
	vid.Kind, vid.Text, vid.Media = model.KindVideo, "clip", &model.Media{State: model.MediaReady, LocalPath: "/clip.webm", ThumbPath: testPNG()}
	stubStreams(t, nil)
	v = openStoryViewer(h, storyGroup(m, vid))
	if !v.notice.Visible() || v.text.Visible() || v.pic.Visible() || !v.p.Running() {
		t.Fatal("unsupported update")
	}
	v.next()
	if !v.play.Visible() || !v.pic.Visible() || !v.caption.Visible() || v.caption.Text() != "clip" || v.p.Running() || !v.p.Video() {
		t.Fatal("video update: thumbnail, play hint and caption; the clock waits for the video")
	}
	v.next()
	if !v.closed {
		t.Fatal("next on the last did not close")
	}
}

func TestStatusViewerMediaFailure(t *testing.T) {
	testUI(t)
	stub := &storyMediaStub{sidebarBackend: newSidebarBackend(), thumb: testPNG(), fetch: func(id string) (model.Media, error) {
		if id == "bad" {
			return model.Media{}, model.ErrExpired
		}
		return model.Media{State: model.MediaReady, LocalPath: testPNG()}, nil
	}}
	h, q := loneHost(stub)
	bad := storyImage("bad", "", &model.Media{State: model.MediaRemote})
	good := storyImage("good", "New studio setup", &model.Media{State: model.MediaReady, LocalPath: testPNG()})
	v := openStoryViewer(h, storyGroup(bad, good))
	if !v.p.Loading() || !v.spinner.Visible() || !v.spinner.Spinning() || v.p.Running() {
		t.Fatal("not loading")
	}
	drainUntil(t, q, func() bool { return v.failure.Visible() })
	if v.p.Loading() || v.spinner.Visible() || !v.p.Running() || v.pic.Visible() {
		t.Fatal("failure: spinner off, clock runs")
	}
	v.advance(view.StoryDuration)
	if v.p.Index() != 1 || v.failure.Visible() || !v.caption.Visible() || v.caption.Text() != "New studio setup" {
		t.Fatalf("second update idx %d caption %q", v.p.Index(), v.caption.Text())
	}
	drainUntil(t, q, func() bool { return v.fullShown })
	if v.p.Loading() || v.pic.Paintable() == nil || stub.fetches.Load() != 2 {
		t.Fatalf("picture not shown (fetches %d)", stub.fetches.Load())
	}
	// Going back cancels nothing it should not: the failed one fails again.
	v.prev()
	drainUntil(t, q, func() bool { return v.failure.Visible() })
	v.close()

	// Without media at all.
	v = openStoryViewer(h, storyGroup(storyImage("none", "", nil)))
	if !v.failure.Visible() || !v.p.Running() {
		t.Fatal("no media")
	}
	v.close()

	// A late result after close is dropped.
	slow := make(chan struct{})
	stub.fetch = func(string) (model.Media, error) {
		<-slow
		return model.Media{State: model.MediaReady, LocalPath: testPNG()}, nil
	}
	v = openStoryViewer(h, storyGroup(storyImage("late", "", &model.Media{State: model.MediaRemote})))
	v.close()
	close(slow)
	time.Sleep(50 * time.Millisecond)
	drainUntil(t, q, func() bool { return len(q) == 0 })
	if v.fullShown || v.failure.Visible() {
		t.Fatal("late result applied")
	}
}

func TestStatusViewerNoMediaService(t *testing.T) {
	testUI(t)
	h, q := loneHost(newSidebarBackend())
	ready := storyImage("r", "", &model.Media{State: model.MediaReady, LocalPath: testPNG(), ThumbPath: "/nonexistent/thumb.png"})
	remote := storyImage("x", "", &model.Media{State: model.MediaRemote})
	v := openStoryViewer(h, storyGroup(ready, remote))
	drainUntil(t, q, func() bool { return v.fullShown })
	v.next()
	if !v.failure.Visible() {
		t.Fatal("remote media without a MediaService")
	}
	v.close()
	// A broken file fails the decode.
	broken := storyImage("b", "", &model.Media{State: model.MediaReady, LocalPath: filepath.Join(t.TempDir(), "missing.png")})
	v = openStoryViewer(h, storyGroup(broken))
	drainUntil(t, q, func() bool { return v.failure.Visible() })
	v.close()
}

func TestStatusViewerTimersStop(t *testing.T) {
	setupStatus(t)
	fb := newM5(t)
	var v *storyViewer
	// still reports whether the timer fired since the last mark (a removed
	// source never runs again).
	var mark int
	var markAt time.Time
	setMark := func() { mark, markAt = v.ticks, time.Now() }
	quiet := func() bool { return time.Since(markAt) > 300*time.Millisecond }
	still := func() bool { return v.ticks == mark }
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"tab", func(u *ui) bool { u.sidebar.ShowTab(statusTabID); return true }},
		uiStep{"loaded", func(u *ui) bool { t := statusTabIn(u); return t.loaded && !t.loading }},
		uiStep{"open", func(u *ui) bool {
			g, ok := statusGroupOf(statusTabIn(u).groups, fake.M5StatusIDs[2]) // text + image
			if !ok {
				failf("no group")
				return true
			}
			v = openStoryViewer(u.c.Host(), g)
			return true
		}},
		uiStep{"ticking", func(u *ui) bool { return v.tick != 0 && v.mapped && v.ticks > 2 }},
		uiStep{"pause", func(u *ui) bool {
			v.key(storyKeyPause)
			if v.tick != 0 {
				failf("timer kept while paused")
			}
			setMark()
			return true
		}},
		uiStep{"paused quiet", func(u *ui) bool { return quiet() }},
		uiStep{"resume", func(u *ui) bool {
			if !still() {
				failf("paused timer fired")
			}
			v.key(storyKeyPause)
			if v.tick == 0 {
				failf("timer not restarted")
			}
			return true
		}},
		uiStep{"ticking after resume", func(u *ui) bool { return v.ticks > mark+2 }},
		uiStep{"escape", func(u *ui) bool {
			// Escape (the window's shortcut path) closes the page.
			if !u.escape() || u.fullPages.top() != "" || !v.closed || v.tick != 0 || v.spinner.Spinning() {
				failf("escape left the viewer running")
			}
			setMark()
			return true
		}},
		uiStep{"closed quiet", func(u *ui) bool { return quiet() }},
		uiStep{"stopped", func(u *ui) bool {
			if !still() {
				failf("timer fired after close")
			}
			return true
		}},
		// Unmapping (logout closes every page) also stops it.
		uiStep{"reopen", func(u *ui) bool {
			g, _ := statusGroupOf(statusTabIn(u).groups, fake.M5StatusIDs[0])
			v = openStoryViewer(u.c.Host(), g)
			return true
		}},
		uiStep{"ticking again", func(u *ui) bool { return v.tick != 0 && v.ticks > 2 }},
		uiStep{"cover", func(u *ui) bool {
			// Another full page on top unmaps the viewer: no timer.
			u.c.Host().ShowPage(FullPage{ID: "cover", Body: gtk.NewLabel("cover")})
			return !v.mapped
		}},
		uiStep{"covered", func(u *ui) bool {
			if v.tick != 0 {
				failf("timer kept while covered")
			}
			setMark()
			return true
		}},
		uiStep{"covered quiet", func(u *ui) bool { return quiet() }},
		uiStep{"uncover", func(u *ui) bool {
			if !still() {
				failf("timer fired while covered")
			}
			u.c.Host().ClosePage("cover")
			return true
		}},
		uiStep{"uncovered", func(u *ui) bool { return v.mapped && v.tick != 0 }},
		uiStep{"close all", func(u *ui) bool {
			u.fullPages.closeAll() // logout
			if v.tick != 0 || !v.closed {
				failf("timer left after closing every page")
			}
			setMark()
			return true
		}},
		uiStep{"all quiet", func(u *ui) bool { return quiet() }},
		uiStep{"all stopped", func(u *ui) bool {
			if !still() {
				failf("timer fired after closing every page")
			}
			return true
		}},
	)...)
}

func TestStatusViewerDrawing(t *testing.T) {
	testUI(t)
	surf := cairo.CreateImageSurface(cairo.FormatARGB32, 80, 80)
	cr := cairo.Create(surf)
	drawStoryPlay(nil, cr, 80, 80)
	roundedBar(cr, 0, 0, 2) // zero width: a plain rectangle
	h, _ := loneHost(newSidebarBackend())
	v := newStoryViewer(h, storyGroup(stMsgAt("t", "s", time.Now()), stMsgAt("u", "s", time.Now())))
	v.p.Next()
	v.bars.draw(nil, cr, 300, 2)
	v.bars.player = func() *view.StoryPlayer { return nil }
	v.bars.draw(nil, cr, 300, 2)
	if n, ok := v.names("x@s.whatsapp.net"); ok || n != "" {
		t.Fatal("name without a chat view")
	}
	surf.Flush()
	if surf.Data()[80*4*40+40*4+3] == 0 { // the disc's centre is painted
		t.Fatal("play hint not drawn")
	}
}

func storyVideo(id string, md *model.Media) model.Message {
	m := storyImage(id, "", md)
	m.Kind = model.KindVideo
	return m
}

// A video update plays through the M4 stream: the clock is held, the bar
// follows the position, pause pauses it and the end moves on.
func TestStatusViewerVideoPlays(t *testing.T) {
	testUI(t)
	path := sampleWebM(t)
	requireMediaBackend(t, path)
	h, _ := loneHost(newSidebarBackend()) // no media service: the ready file opens
	vid := storyVideo("v1", &model.Media{State: model.MediaReady, LocalPath: path, Mime: "video/webm"})
	v := openStoryViewer(h, storyGroup(vid, stMsgAt("after", "s", time.Now())))
	s := v.video
	if s == nil || !v.p.Video() || !v.play.Visible() || v.p.Running() {
		t.Fatal("video not opened")
	}
	if s.Playing() {
		t.Fatal("plays while unmapped")
	}
	v.mapped = true
	v.sync()
	if v.tick != 0 {
		t.Fatal("clock runs during a video")
	}
	pumpWithin(t, "prepared", 10*time.Second, func() bool { return v.fullShown })
	if v.p.Loading() || v.play.Visible() || v.pic.Paintable() == nil || v.spinner.Visible() {
		t.Fatal("prepared video not shown")
	}
	pumpWithin(t, "playing", 10*time.Second, s.Playing)
	v.togglePause()
	if s.Playing() {
		t.Fatal("pause did not pause the video")
	}
	v.togglePause()
	if !s.Playing() {
		t.Fatal("resume did not play the video")
	}
	pumpWithin(t, "progress", 10*time.Second, func() bool { return v.p.Fraction(0) > 0 || v.p.Index() == 1 })
	pumpWithin(t, "ended", 10*time.Second, func() bool { return v.p.Index() == 1 })
	if v.video != nil || !s.released || !v.text.Visible() || v.p.Video() || v.tick == 0 {
		t.Fatal("after the end: stream released, text shows, clock runs")
	}
	v.close()
}

// A stream that cannot play fails the update and the clock runs on.
func TestStatusViewerVideoError(t *testing.T) {
	testUI(t)
	made := stubStreams(t, errors.New("no codec"))
	h, _ := loneHost(newSidebarBackend())
	v := openStoryViewer(h, storyGroup(storyVideo("v", &model.Media{State: model.MediaReady, LocalPath: "/v.webm"})))
	if len(*made) != 1 || !(*made)[0].released || v.video != nil {
		t.Fatal("failed stream kept")
	}
	if !v.failure.Visible() || v.play.Visible() || v.p.Video() || v.p.Loading() || !v.p.Running() {
		t.Fatal("failure: notice, clock runs")
	}
	v.close()

	// No media at all.
	v = openStoryViewer(h, storyGroup(storyVideo("none", nil)))
	if !v.failure.Visible() || !v.p.Running() {
		t.Fatal("video without media")
	}
	v.close()
}

// The stream follows the viewer: fetched first, released on the next
// update and on close; an error after start hands the update to the clock.
func TestStatusViewerVideoLifecycle(t *testing.T) {
	testUI(t)
	made := stubStreams(t, nil)
	stub := &storyMediaStub{sidebarBackend: newSidebarBackend(), fetch: func(string) (model.Media, error) {
		return model.Media{State: model.MediaReady, LocalPath: "/fetched.webm"}, nil
	}}
	h, q := loneHost(stub)
	remote := &model.Media{State: model.MediaRemote, GIF: true}
	v := openStoryViewer(h, storyGroup(storyVideo("a", remote), storyVideo("b", remote)))
	drainUntil(t, q, func() bool { return v.video != nil })
	if (*made)[0].Path() != "/fetched.webm" || stub.fetches.Load() != 1 || !v.p.Video() || !v.p.Loading() {
		t.Fatal("stream not opened from the fetched file")
	}
	v.prev() // first update: restart (seek) keeps the stream
	if v.video != (*made)[0] || v.p.Fraction(0) != 0 {
		t.Fatal("restart replaced the stream")
	}
	v.next()
	if !(*made)[0].released || v.p.Index() != 1 {
		t.Fatal("next did not release the stream")
	}
	drainUntil(t, q, func() bool { return v.video != nil })
	second := v.video
	second.forced = errors.New("decoder died")
	v.videoChanged()
	if !second.released || v.video != nil || !v.failure.Visible() || v.p.Video() || !v.p.Running() {
		t.Fatal("late error: notice, clock runs")
	}
	v.close()

	// Close releases a playing stream; late callbacks are inert.
	v = openStoryViewer(h, storyGroup(storyVideo("c", remote)))
	drainUntil(t, q, func() bool { return v.video != nil })
	s := v.video
	v.close()
	if !s.released || v.video != nil {
		t.Fatal("close did not release the stream")
	}
	v.videoChanged()
}

// A revoked update is skipped while shown; the viewer closes when nothing
// is left after it.
func TestStatusViewerRevoked(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	now := time.Now()
	revoke := func(chat string, ids ...string) {
		onStatusRemoved(h, model.Event{Type: model.EventMessageDeleted, ChatID: chat, MessageIDs: ids})
	}
	g := storyGroup(stMsgAt("t1", "s", now), stMsgAt("t2", "s", now), stMsgAt("t3", "s", now), stMsgAt("t4", "s", now))
	v := openStoryViewer(h, g)
	v.next()                               // t2
	revoke(model.StatusBroadcastJID, "t4") // later: nothing visible changes
	revoke(model.StatusBroadcastJID, "t1") // earlier: the index follows
	if v.closed || v.p.Len() != 2 || v.p.Index() != 0 || v.text.Text() != "t2" || len(g.Updates) != 4 {
		t.Fatalf("len %d idx %d %q (input len %d)", v.p.Len(), v.p.Index(), v.text.Text(), len(g.Updates))
	}
	revoke("a@s.whatsapp.net", "t2") // another chat
	revoke(model.StatusBroadcastJID, "zz")
	if v.p.Len() != 2 || v.text.Text() != "t2" {
		t.Fatal("unrelated revoke changed the viewer")
	}
	v.advance(time.Second)
	revoke(model.StatusBroadcastJID, "t2") // shown: the next, from the start
	if v.closed || v.text.Text() != "t3" || v.p.Fraction(0) != 0 {
		t.Fatalf("shown revoke %q", v.text.Text())
	}
	revoke(model.StatusBroadcastJID, "t3") // shown and last: closes
	if !v.closed || storyViewerOf(h) != nil {
		t.Fatal("last revoke did not close")
	}
	v.removeUpdates([]string{"t3"}) // closed: inert
}

// seenStub is a media stub with a recording StatusService.
type seenStub struct {
	*storyMediaStub
	st *statusStub
}

func (s *seenStub) StatusUpdates(context.Context) ([]model.StatusGroup, error) { return nil, nil }
func (s *seenStub) MarkStatusViewed(ctx context.Context, poster, id string) error {
	return s.st.MarkStatusViewed(ctx, poster, id)
}

// waitCalls waits until stub has n MarkStatusViewed calls and checks no
// more arrive shortly after.
func waitCalls(t *testing.T, st *statusStub, want ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(st.viewedCalls()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if got := st.viewedCalls(); !slices.Equal(got, want) {
		t.Fatalf("MarkStatusViewed calls %q, want %q", got, want)
	}
}

// A displayed update is reported exactly once per session; opening,
// thumbnails, failures, unsupported kinds and our own never count.
func TestStatusViewerSeenReceipt(t *testing.T) {
	testUI(t)
	st := &statusStub{sidebarBackend: newSidebarBackend()}
	release := make(chan struct{})
	media := &storyMediaStub{sidebarBackend: st.sidebarBackend, thumb: testPNG(), fetch: func(id string) (model.Media, error) {
		if id == "bad" {
			return model.Media{}, model.ErrExpired
		}
		<-release
		return model.Media{State: model.MediaReady, LocalPath: testPNG()}, nil
	}}
	h, q := loneHost(&seenStub{storyMediaStub: media, st: st})
	now := time.Now()
	sender := "s@s.whatsapp.net"

	// Text: shown at once → one call; showing it again (restart, reopen)
	// adds none.
	v := openStoryViewer(h, storyGroup(stMsgAt("t1", sender, now)))
	waitCalls(t, st, sender+"/t1")
	v.prev()
	v.close()
	v = openStoryViewer(h, storyGroup(stMsgAt("t1", sender, now)))
	v.close()
	waitCalls(t, st, sender+"/t1")

	// Image: opened and its thumbnail shown is not a view; the decoded
	// picture is.
	img := storyImage("i1", "", &model.Media{State: model.MediaRemote, ThumbPath: testPNG()})
	v = openStoryViewer(h, storyGroup(img))
	time.Sleep(50 * time.Millisecond)
	drainUntil(t, q, func() bool { return len(q) == 0 })
	waitCalls(t, st, sender+"/t1")
	close(release)
	drainUntil(t, q, func() bool { return v.fullShown })
	waitCalls(t, st, sender+"/t1", sender+"/i1")
	v.close()

	// Failed media, unsupported kinds and our own updates: never.
	v = openStoryViewer(h, storyGroup(storyImage("bad", "", &model.Media{State: model.MediaRemote})))
	drainUntil(t, q, func() bool { return v.failure.Visible() })
	v.close()
	audio := stMsgAt("au", sender, now)
	audio.Kind = model.KindAudio
	own := stMsgAt("own", "me@s.whatsapp.net", now)
	own.FromMe = true
	v = openStoryViewer(h, storyGroup(audio, own))
	v.next()
	v.close()
	waitCalls(t, st, sender+"/t1", sender+"/i1")

	// A failing service is only logged; without a StatusService nothing
	// is called.
	st.viewErr = model.ErrUnsupported
	openStoryViewer(h, storyGroup(stMsgAt("t2", sender, now))).close()
	waitCalls(t, st, sender+"/t1", sender+"/i1", sender+"/t2")
	st.viewErr = errors.New("offline")
	openStoryViewer(h, storyGroup(stMsgAt("t3", sender, now))).close()
	waitCalls(t, st, sender+"/t1", sender+"/i1", sender+"/t2", sender+"/t3")
	h2, _ := loneHost(newSidebarBackend())
	openStoryViewer(h2, storyGroup(stMsgAt("t4", sender, now))).close()
	if !statusViewedOf(h2).ids["t4"] {
		t.Fatal("not recorded without a service")
	}
	// Logout forgets the session's record.
	onStatusLoggedOut(h, model.Event{})
	if len(statusViewedOf(h).ids) != 0 {
		t.Fatal("viewed kept after logout")
	}
}

// A display while offline fails retryably: the next display reports
// again, and once that succeeds no later display does (one receipt).
func TestStatusViewerSeenRetry(t *testing.T) {
	testUI(t)
	st := &statusStub{sidebarBackend: newSidebarBackend()}
	h, q := loneHost(st)
	sender := "s@s.whatsapp.net"
	show := func() { openStoryViewer(h, storyGroup(stMsgAt("t1", sender, time.Now()))).close() }

	st.mu.Lock()
	st.viewErr = errors.New("backend: not ready: status receipt needs a connection")
	st.mu.Unlock()
	show()
	waitCalls(t, st, sender+"/t1")
	drainUntil(t, q, func() bool { return !statusViewedOf(h).reported["t1"] })
	if !statusViewedOf(h).ids["t1"] {
		t.Fatal("the ring forgot the view")
	}
	st.mu.Lock()
	st.viewErr = nil
	st.mu.Unlock()
	show() // online: reported again, succeeds
	waitCalls(t, st, sender+"/t1", sender+"/t1")
	show()
	show()
	time.Sleep(30 * time.Millisecond)
	drainUntil(t, q, func() bool { return len(q) == 0 })
	waitCalls(t, st, sender+"/t1", sender+"/t1")

	// Refusals are not retried.
	for _, err := range []error{model.ErrInvalid, model.ErrNotFound, model.ErrUnsupported} {
		if statusViewRetryable(err) {
			t.Fatalf("%v retryable", err)
		}
	}
	if statusViewRetryable(nil) || !statusViewRetryable(errors.New("x")) {
		t.Fatal("retryable")
	}
}

// A video counts as viewed once its stream is prepared, not when opened.
func TestStatusViewerSeenVideo(t *testing.T) {
	testUI(t)
	path := sampleWebM(t)
	requireMediaBackend(t, path)
	st := &statusStub{sidebarBackend: newSidebarBackend()}
	h, _ := loneHost(st) // no media service: the ready file opens
	sender := "s@s.whatsapp.net"
	vid := storyVideo("v1", &model.Media{State: model.MediaReady, LocalPath: path, Mime: "video/webm"})
	vid.SenderID = sender
	v := openStoryViewer(h, storyGroup(vid))
	if v.video == nil || v.fullShown {
		t.Fatal("video not opening")
	}
	// While the stream prepares (the main loop runs), no call until it is
	// shown.
	v.mapped = true
	v.sync()
	pumpWithin(t, "prepared", 10*time.Second, func() bool {
		if !v.fullShown && len(st.viewedCalls()) != 0 {
			t.Fatal("reported before the video was prepared")
		}
		return v.fullShown
	})
	waitCalls(t, st, sender+"/v1")
	v.close()
}

func TestStatusViewerResumesAtFirstUnseen(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	now := time.Now()
	g := storyGroup(stMsgAt("1", "s", now), stMsgAt("2", "s", now), stMsgAt("3", "s", now))
	g.Viewed = []string{"1"}
	statusViewedOf(h).ids["2"] = true
	v := openStoryViewer(h, g)
	if v.current().ID != "3" {
		t.Fatal("replayed an already viewed update")
	}
	v.close()
	v = openStoryViewer(h, g)
	defer v.close()
	if v.current().ID != "1" {
		t.Fatal("fully viewed group should replay from the start")
	}
}

func TestStatusViewerQueueAndReplyDraft(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	now := time.Now()
	a := storyGroup(stMsgAt("a", "s", now))
	b := storyGroup(stMsgAt("b", "t", now))
	b.SenderID = "t"
	b.Name = "Taylor"
	v := openStoryViewer(h, a)
	defer v.close()
	v.queue = []model.StatusGroup{a, b}
	v.navigation()
	if !v.forward.Visible() || v.previous.Visible() {
		t.Fatal("initial navigation")
	}
	v.reply.SetText("a draft")
	if !v.send.Visible() || v.heart.Visible() {
		t.Fatal("send should replace like")
	}
	v.next()
	if v.current().ID != "b" || v.reply.Text() != "" || !v.previous.Visible() || v.name.Text() != "Taylor" {
		t.Fatal("wrong contact or draft leaked")
	}
	v.prev()
	if v.reply.Text() != "a draft" {
		t.Fatal("lost draft")
	}
	v.next()
	v.next()
	if !v.closed {
		t.Fatal("queue did not end")
	}
}
