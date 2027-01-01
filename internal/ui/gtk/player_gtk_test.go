// GTK display tests of the media player (see sidebar_gtk_test.go for why
// they skip -race). Tests that need real playback skip with a logged
// reason when GTK has no working media backend (GStreamer).

//go:build !race

package gtkui

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func registerPlayerForTest(t *testing.T) {
	t.Helper()
	registerMediaForTest(t)
	registerVideoPart()
	registerAudioPart()
	registerPlayerShots()
	registerPlayerStartup()
}

// pumpWithin iterates the main loop until cond holds (at most d).
func pumpWithin(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	mc := glibv2.MainContextDefault()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		if !mc.Iteration(false) {
			time.Sleep(time.Millisecond)
		}
	}
}

// sampleWebM is the fake's 1 s VP8 test pattern.
func sampleWebM(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "fake", "testdata", "sample.webm"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// writeWAV writes d of 8 kHz mono 16-bit silence.
func writeWAV(t *testing.T, dir, name string, d time.Duration) string {
	t.Helper()
	const rate = 8000
	n := int(d.Seconds() * rate)
	buf := make([]byte, 44+2*n)
	copy(buf, "RIFF")
	binary.LittleEndian.PutUint32(buf[4:], uint32(36+2*n))
	copy(buf[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(buf[16:], 16)
	binary.LittleEndian.PutUint16(buf[20:], 1)
	binary.LittleEndian.PutUint16(buf[22:], 1)
	binary.LittleEndian.PutUint32(buf[24:], rate)
	binary.LittleEndian.PutUint32(buf[28:], rate*2)
	binary.LittleEndian.PutUint16(buf[32:], 2)
	binary.LittleEndian.PutUint16(buf[34:], 16)
	copy(buf[36:], "data")
	binary.LittleEndian.PutUint32(buf[40:], uint32(2*n))
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// requireMediaBackend skips unless GTK can prepare path.
func requireMediaBackend(t *testing.T, path string) {
	t.Helper()
	s := newMediaStream(path, true, false)
	defer s.Release()
	mc := glibv2.MainContextDefault()
	deadline := time.Now().Add(5 * time.Second)
	for !s.Prepared() && s.Error() == nil {
		if time.Now().After(deadline) {
			t.Skip("media backend did not prepare the stream in 5 s")
		}
		if !mc.Iteration(false) {
			time.Sleep(time.Millisecond)
		}
	}
	if err := s.Error(); err != nil {
		t.Skipf("no working GTK media backend: %v", err)
	}
}

// stubStreams makes newPlayerStream return inert streams (err != nil:
// streams that report err).
func stubStreams(t *testing.T, err error) *[]*mediaStream {
	t.Helper()
	var made []*mediaStream
	prev := newPlayerStream
	newPlayerStream = func(path string, muted, loop bool) *mediaStream {
		s := &mediaStream{path: path, forced: err}
		made = append(made, s)
		return s
	}
	t.Cleanup(func() { newPlayerStream = prev })
	return &made
}

// stubLaunch records what reaches the desktop launcher (after the
// executable guard of launchMediaFile / checkAndLaunch).
func stubLaunch(t *testing.T) *[]string {
	t.Helper()
	var got []string
	prev := launchFileFn
	launchFileFn = func(_ *gtk.Window, path string, done func(error)) {
		got = append(got, path)
		done(nil)
	}
	t.Cleanup(func() { launchFileFn = prev })
	return &got
}

// resetActive forgets the process-wide playing stream after a test.
func resetActive(t *testing.T) {
	t.Helper()
	prev := activeStream
	t.Cleanup(func() { activeStream = prev })
}

func videoMsg(id, path string, gif bool, st model.MediaState) model.Message {
	md := &model.Media{Mime: "video/webm", Width: 320, Height: 240, Duration: 7 * time.Second, GIF: gif, State: st}
	if st == model.MediaReady {
		md.LocalPath = path
	}
	return model.Message{ID: id, ChatID: "c@s.whatsapp.net", Kind: model.KindVideo, Media: md}
}

func audioMsg(id, path string, voice bool, d time.Duration, st model.MediaState) model.Message {
	md := &model.Media{Mime: "audio/wav", Duration: d, Voice: voice, State: st}
	if st == model.MediaReady {
		md.LocalPath = path
	}
	return model.Message{ID: id, ChatID: "c@s.whatsapp.net", Kind: model.KindAudio, Media: md}
}

func TestPlayerCSSParses(t *testing.T) {
	testUI(t)
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), css)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("css errors %v warnings %v", errs, warns)
	}
	data, err := cssFS.ReadFile("css/media-player.css")
	if err != nil || !strings.Contains(css, string(data)) {
		t.Fatal("media-player.css not embedded")
	}
}

func TestPlayerPartsInTimeline(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	stubStreams(t, nil)
	c := mediaContext(&stubBackend{})
	row := newTimelineRow(c)
	showInWindow(t, row.root)
	ps := row.parts.slots[SlotContent]

	vm := videoMsg("v", sampleWebM(t), false, model.MediaReady)
	vm.Text = "caption"
	row.bind(msgRow(vm), false)
	v, ok := ps.parts["media.video"].(*videoPart)
	if !ok || !v.bound || !row.text.Visible() {
		t.Fatal("video part not bound with its caption")
	}
	if row.metaParent != row.body || !row.body.Visible() || !v.length.Visible() {
		t.Fatal("captioned video needs a duration overlay and a footer below the caption")
	}
	vm.Text = ""
	vm.Media.Width, vm.Media.Height = 576, 1024
	row.bind(msgRow(vm), false)
	if row.metaParent != v.meta || row.body.Visible() || !row.bubble.HasCSSClass("photo") ||
		!v.length.Visible() || !v.play.Visible() || v.boxW != 240 || v.boxH != 338 {
		t.Fatal("portrait video needs a narrow rim, play button, duration and overlaid timestamp")
	}
	vm.Text = "new caption"
	row.bind(msgRow(vm), false)
	if row.metaParent != row.body || !row.body.Visible() {
		t.Fatal("caption did not recover the footer after recycling the video")
	}
	am := audioMsg("a", "/nonexistent.wav", true, 7*time.Second, model.MediaReady)
	row.bind(msgRow(am), false)
	a, ok := ps.parts["media.audio"].(*audioPart)
	if !ok || !a.bound || v.bound || row.text.Visible() {
		t.Fatal("audio part not bound / caption shown / video still bound")
	}
	if len(playerPartsFor(c.host()).audio) != 1 || len(playerPartsFor(c.host()).video) != 0 {
		t.Fatal("tracked parts wrong")
	}
	row.release()
	if a.bound || len(playerPartsFor(c.host()).audio) != 0 {
		t.Fatal("release kept the audio part bound")
	}
}

func TestVoiceNoteLayoutRecycles(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	row := newTimelineRow(mediaContext(&stubBackend{}))
	defer row.release()
	m := audioMsg("sent", "/a.wav", true, 4*time.Second, model.MediaReady)
	m.FromMe, m.SenderID, m.Starred = true, "me@s.whatsapp.net", true
	row.bind(msgRow(m), false)
	a := row.parts.slots[SlotContent].parts["media.audio"].(*audioPart)
	if !a.portrait.Visible() || a.speed.Visible() || a.avatar.id != m.SenderID || !sameObject(a.root.FirstChild(), a.face) {
		t.Fatal("sent voice note should start with the sender portrait")
	}
	if row.metaParent != a.details || row.body.Visible() || !row.star.Visible() || !row.ticks.Visible() {
		t.Fatal("voice note should share the duration row with the message metadata")
	}
	m.ID, m.FromMe, m.SenderID = "received", false, "other@s.whatsapp.net"
	row.bind(msgRow(m), true)
	if a.avatar.id != m.SenderID || !sameObject(a.root.LastChild(), a.face) || row.ticks.Visible() {
		t.Fatal("received voice note should end with the sender portrait")
	}
	row.bind(msgRow(audioMsg("file", "/b.wav", false, time.Second, model.MediaReady)), false)
	if a.face.Visible() || a.portrait.Visible() || a.speed.Visible() || a.avatar.id != "" || row.metaParent != row.body || !row.body.Visible() {
		t.Fatal("ordinary audio must restore the normal footer and clear the portrait")
	}
}

// TestVoiceNoteSpeedKept: a voice note that plays at 2× goes on at 2× when
// its message changes (a receipt, a reaction); the next one starts at 1×.
func TestVoiceNoteSpeedKept(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	path := writeWAV(t, mediaTempDir(t), "note.wav", 30*time.Second)
	requireMediaBackend(t, path)
	row := newTimelineRow(mediaContext(&stubBackend{}))
	defer row.release()
	m := audioMsg("v", path, true, 30*time.Second, model.MediaReady)
	row.bind(msgRow(m), false)
	a := row.parts.slots[SlotContent].parts["media.audio"].(*audioPart)
	play := func() {
		t.Helper()
		a.toggle()
		pumpWithin(t, "voice note playing", 5*time.Second, func() bool { return a.stream != nil && a.stream.Playing() && a.stream.Prepared() })
	}
	play()
	s := a.stream
	a.cycleRate()
	a.cycleRate()
	for _, change := range []struct {
		what string
		do   func()
	}{
		{"receipt", func() { m.Status = model.StatusPlayed }},
		{"reaction", func() { m.Reactions = &model.ReactionSet{} }},
	} {
		change.do()
		row.bind(msgRow(m), false)
		if a.stream != s || mediaFileRate(s.mf) != 2 || a.speed.Label() != "2×" {
			t.Errorf("%s: same stream %v, speed %g, button %q; want 2", change.what, a.stream == s, mediaFileRate(s.mf), a.speed.Label())
		}
	}
	m.ID = "next"
	row.bind(msgRow(m), false)
	if got := a.speed.Label(); got != "1×" {
		t.Errorf("another voice note starts at %q, want 1×", got)
	}
	play()
	if got := mediaFileRate(a.stream.mf); got != 1 || a.stream.speed != 0 {
		t.Errorf("another voice note plays at %g×", got)
	}
}

func TestVideoPartOpensViewer(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	launched := stubLaunch(t)
	sample := sampleWebM(t)
	// A media service: the system player only gets a file from FetchMedia.
	svc := &saveSvc{fetch: model.Media{State: model.MediaReady, LocalPath: sample, Mime: "video/webm"}}
	c := mediaContext(saveBackend{&stubBackend{}, svc})
	h := c.host()
	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	m := videoMsg("v", sample, false, model.MediaReady)
	if !v.Bind(BubbleBinding{Host: h, Msg: m}) {
		t.Fatal("bind refused")
	}
	if w, hh := designBoxSize(v.frame); w != 330 || hh != 248 {
		t.Fatalf("video box %d×%d", w, hh)
	}
	if !v.play.Visible() || !v.dur.Visible() || v.dur.Text() != "0:07" || v.ov.ov != view.OverlayNone {
		t.Fatalf("placeholder: play %v dur %v %q", v.play.Visible(), v.dur.Visible(), v.dur.Text())
	}

	prev := mediaViewer
	defer func() { mediaViewer = prev }()
	var opened []string
	mediaViewer = func(_ *Host, chat model.Chat, msg model.Message) { opened = append(opened, chat.ID+"/"+msg.ID) }
	v.activate()
	if len(opened) != 1 || opened[0] != "c@s.whatsapp.net/v" || len(*launched) != 0 {
		t.Fatalf("viewer %v launched %v", opened, *launched)
	}
	// A remote video opens the viewer too (the lightbox downloads it).
	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("r", "", false, model.MediaRemote)})
	if !v.play.Visible() || v.ov.ov != view.OverlayNone {
		t.Fatal("remote video lost its play button")
	}
	v.activate()
	if len(opened) != 2 {
		t.Fatal("remote video did not open the viewer")
	}

	// No viewer: the system player gets the file.
	mediaViewer = nil
	v.Bind(BubbleBinding{Host: h, Msg: m})
	v.activate()
	pumpWithin(t, "launch", 5*time.Second, func() bool { return len(*launched) == 1 })
	if len(*launched) != 1 || (*launched)[0] != sample {
		t.Fatalf("launched %v", *launched)
	}
	// States with the overlay: downloading, failed, expired.
	for st, want := range map[model.MediaState]view.MediaOverlay{
		model.MediaDownloading: view.OverlaySpinner, model.MediaFailed: view.OverlayRetry, model.MediaExpired: view.OverlayExpired,
	} {
		v.Bind(BubbleBinding{Host: h, Msg: videoMsg("s", "", false, st)})
		if v.ov.ov != want || v.play.Visible() {
			t.Fatalf("state %v: overlay %v play %v", st, v.ov.ov, v.play.Visible())
		}
		v.activate() // failed: retry (no service: no-op); others nothing
	}
	v.download()
	v.cancel()
	// No duration: no badge; no media: placeholder text.
	nd := videoMsg("nd", sample, false, model.MediaReady)
	nd.Media.Duration = 0
	v.Bind(BubbleBinding{Host: h, Msg: nd})
	if v.dur.Visible() {
		t.Fatal("duration badge without a duration")
	}
	if v.Bind(BubbleBinding{Host: h, Msg: model.Message{ID: "x", Kind: model.KindVideo}}) {
		t.Fatal("bound without media")
	}
	v.activate() // unbound: nothing
	v.Unbind()
}

// TestVideoPartDownloadsAndLaunches uses the fake backend: without a
// viewer a click on a remote video downloads it and opens the file.
func TestVideoPartDownloadsAndLaunches(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	launched := stubLaunch(t)
	prev := mediaViewer
	mediaViewer = nil
	defer func() { mediaViewer = prev }()
	fb := m4Fake(t, 5*time.Millisecond)
	c := mediaContext(fb)
	h := c.host()
	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	m := videoMsg("m4-group-video", "", false, model.MediaRemote)
	m.ChatID = fake.M4GroupID
	v.Bind(BubbleBinding{Host: h, Msg: m})
	pumpWithin(t, "thumbnail", 5*time.Second, func() bool { return v.thumbDone })
	if v.thumb == nil || !v.frame.HasCSSClass("loaded") {
		t.Fatal("video thumbnail not shown")
	}
	v.activate()
	pumpWithin(t, "launch", 10*time.Second, func() bool { return len(*launched) == 1 })
	if !strings.HasSuffix((*launched)[0], ".webm") {
		t.Fatalf("launched %v", *launched)
	}
	v.Unbind()
}

func TestGIFPlaysAndStops(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	sample := sampleWebM(t)
	requireMediaBackend(t, sample)
	c := mediaContext(&stubBackend{})
	h := c.host()
	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	before := gifBudget.InUse()
	m := videoMsg("g", sample, true, model.MediaReady)
	v.Bind(BubbleBinding{Host: h, Msg: m})
	if w, hh := designBoxSize(v.frame); w != 320 || hh != 240 {
		t.Fatalf("GIF box %d×%d", w, hh)
	}
	if v.play.Visible() || v.dur.Visible() {
		t.Fatal("GIF shows the video play button or duration")
	}
	pumpWithin(t, "GIF playing", 5*time.Second, func() bool { return v.pb.stream != nil && v.pb.stream.Playing() })
	s := v.pb.stream
	started := time.Now()
	if gifBudget.InUse() != before+1 || activeStream == s {
		t.Fatal("GIF did not take a budget slot or claimed audio playback")
	}
	// The 1 s sample plays 3 loops, then rests.
	loops := 0
	pumpWithin(t, "3 loops", 15*time.Second, func() bool {
		loops = max(loops, v.pb.loops.done)
		return v.pb.done
	})
	if loops != gifMaxLoops-1 || time.Since(started) < 2500*time.Millisecond {
		t.Fatalf("rested after %d replays, %v", loops, time.Since(started))
	}
	// At rest: no stream (no paused pipeline), the slot back, a still
	// of the first frame on the picture.
	if v.pb.stream != nil || !s.released || gifBudget.InUse() != before {
		t.Fatalf("after the loops: stream %v released %v budget %d", v.pb.stream, s.released, gifBudget.InUse())
	}
	if v.restFrame == nil || v.pic.Paintable() == nil {
		t.Fatal("no rest frame shown")
	}
	// A click recreates the stream and replays.
	v.activate()
	pumpWithin(t, "replay", 5*time.Second, func() bool { return v.pb.stream != nil && v.pb.stream.Playing() })
	s = v.pb.stream
	if v.pb.done || gifBudget.InUse() != before+1 {
		t.Fatal("replay did not restart the count or take a slot")
	}
	// Recycling releases the stream (at the next idle: wait for it, a
	// frame can take longer than any fixed pump) and the slot.
	v.Unbind()
	pumpWithin(t, "unbound GIF released", 5*time.Second, func() bool { return s.released })
	if !s.released || gifBudget.InUse() != before {
		t.Fatalf("unbind: released %v, budget %d", s.released, gifBudget.InUse())
	}
}

// TestGIFStopsAfterLoops checks the stream lifecycle with inert streams:
// the budget, unmap, rebind of the same message, recycling.
func TestGIFStopsAfterLoops(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	made := stubStreams(t, nil)
	c := mediaContext(&stubBackend{})
	h := c.host()
	before := gifBudget.InUse()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	var parts []*videoPart
	for i := 0; i < 4; i++ {
		v := newVideoPart(h).(*videoPart)
		parts = append(parts, v)
		box.Append(v.Root())
	}
	win := showInWindow(t, box)
	free := gifMaxStreams - before
	if free < 3 {
		t.Fatalf("budget already in use: %d", before)
	}
	for i, v := range parts {
		v.Bind(BubbleBinding{Host: h, Msg: videoMsg(string(rune('a'+i)), "/g.webm", true, model.MediaReady)})
	}
	playing := 0
	for _, v := range parts {
		if v.pb.stream != nil {
			playing++
		}
	}
	if playing != 3 || gifBudget.InUse() != before+3 || len(*made) != 3 {
		t.Fatalf("%d streams, budget %d, made %d", playing, gifBudget.InUse(), len(*made))
	}
	if parts[3].pb.stream != nil {
		t.Fatal("the fourth GIF got a stream over budget")
	}
	// A click plays the waiting one anyway (no slot taken).
	parts[3].activate()
	if parts[3].pb.stream == nil || parts[3].pb.slot || gifBudget.InUse() != before+3 {
		t.Fatal("click did not force-play the waiting GIF")
	}

	// Unmap releases the stream and the slot.
	s0 := parts[0].pb.stream
	parts[0].Root().(*gtk.Overlay).SetVisible(false)
	if !s0.released || parts[0].pb.stream != nil || gifBudget.InUse() != before+2 {
		t.Fatalf("unmap: released %v budget %d", s0.released, gifBudget.InUse())
	}
	// Mapped again: plays again (its loops were not done).
	parts[0].Root().(*gtk.Overlay).SetVisible(true)
	pumpWithin(t, "remapped", 2*time.Second, func() bool { return parts[0].pb.stream != nil })

	// Loops done: rests (slot freed), remap does not restart.
	s1 := parts[1].pb.stream
	parts[1].rest()
	if gifBudget.InUse() != before+2 || !parts[1].pb.done || parts[1].pb.stream != nil || !s1.released {
		t.Fatal("a rested GIF kept its stream or its slot")
	}
	// A receipt rebind of the rested GIF keeps it at rest, stream-less.
	m1 := parts[1].msg
	m1.Status = model.StatusRead
	parts[1].Bind(BubbleBinding{Host: h, Msg: m1})
	pumpFor(20 * time.Millisecond)
	if !parts[1].pb.done || parts[1].pb.stream != nil {
		t.Fatal("same-message rebind restarted a rested GIF")
	}
	parts[1].Root().(*gtk.Overlay).SetVisible(false)
	parts[1].Root().(*gtk.Overlay).SetVisible(true)
	pumpFor(20 * time.Millisecond)
	if parts[1].pb.stream != nil {
		t.Fatal("a finished GIF restarted on remap")
	}
	parts[1].activate() // click: replay from a fresh stream
	if parts[1].pb.stream == nil || parts[1].pb.done || !parts[1].pb.slot {
		t.Fatal("click did not replay the finished GIF")
	}

	// Rebinding the same message (a receipt changed) keeps the stream.
	s2 := parts[2].pb.stream
	m := parts[2].msg
	m.Status = model.StatusRead
	parts[2].Bind(BubbleBinding{Host: h, Msg: m})
	pumpFor(20 * time.Millisecond)
	if parts[2].pb.stream != s2 || s2.released {
		t.Fatal("same-message rebind lost the stream")
	}
	// Another message: released at once.
	parts[2].Bind(BubbleBinding{Host: h, Msg: videoMsg("z", "/z.webm", true, model.MediaRemote)})
	if !s2.released {
		t.Fatal("rebind to another message kept the stream")
	}
	// A parked stream whose media changed state is dropped.
	s3 := parts[3].pb.stream
	m3 := parts[3].msg
	m3.Media = &model.Media{GIF: true, State: model.MediaExpired}
	parts[3].Bind(BubbleBinding{Host: h, Msg: m3})
	if !s3.released {
		t.Fatal("parked stream kept for expired media")
	}

	// Recycling everything: nothing left playing, every slot back. Parked
	// streams are dropped from an idle callback, which runs after pending
	// redraws: one slow frame outlasted the fixed 50 ms pump this waited
	// before (the remapped GIF's stream "survived"). Only this test's GIFs
	// count: newPlayerStream is process-wide.
	for _, v := range parts {
		v.Unbind()
	}
	ours := func(s *mediaStream) bool { return s.Path() == "/g.webm" }
	pumpWithin(t, "unbound streams released", 5*time.Second, func() bool {
		for _, s := range *made {
			if ours(s) && !s.released {
				return false
			}
		}
		return true
	})
	for _, s := range *made {
		if !ours(s) {
			t.Logf("a stream for %s started during the test (not ours)", s.Path())
		}
	}
	if gifBudget.InUse() != before {
		t.Fatalf("budget %d after unbind, want %d", gifBudget.InUse(), before)
	}
	// Nothing parked: Bind of a message without media flushes cleanly.
	if parts[0].Bind(BubbleBinding{Host: h, Msg: model.Message{ID: "n", Kind: model.KindVideo}}) {
		t.Fatal("bound without media")
	}
	_ = win
}

// TestGIFAutoDownload: a remote GIF arms the auto-download when mapped,
// a ready one fetches its file through the service first.
func TestGIFAutoDownload(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	made := stubStreams(t, nil)
	fb := m4Fake(t, 5*time.Millisecond)
	c := mediaContext(fb)
	h := c.host()
	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	m := videoMsg(fake.M4MsgGIF, "", true, model.MediaReady)
	m.ChatID = fake.M4ChatID
	m.Media.LocalPath = "/stale/path.webm" // FetchMedia's path wins
	v.Bind(BubbleBinding{Host: h, Msg: m})
	pumpWithin(t, "GIF fetched", 5*time.Second, func() bool { return v.path != "" && len(*made) == 1 })
	if v.path == "/stale/path.webm" || !strings.HasSuffix(v.path, ".webm") {
		t.Fatalf("played %q", v.path)
	}
	v.Unbind()

	// Remote GIF: auto-download armed while mapped; unmapped disarms.
	r := videoMsg("rg", "", true, model.MediaRemote)
	r.ChatID = fake.M4ChatID
	v.Bind(BubbleBinding{Host: h, Msg: r})
	if v.autoStop == nil || v.ov.ov != view.OverlayDownload {
		t.Fatal("remote GIF: no auto-download / download button")
	}
	v.Root().(*gtk.Overlay).SetVisible(false)
	if v.autoStop != nil {
		t.Fatal("unmap kept the auto-download timer")
	}
	v.activate() // remote GIF click: download (fake: unknown message, error logged)
	v.Unbind()
	pumpFor(50 * time.Millisecond)
}

func TestAudioPartStates(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	stubStreams(t, nil)
	c := mediaContext(&stubBackend{})
	h := c.host()
	a := newAudioPart(h).(*audioPart)
	showInWindow(t, a.Root())
	// Made for the width of the pill with its padding; only the height is
	// a minimum (the seek bar gets shorter in a narrow chat).
	_, hh := a.root.SizeRequest()
	minW, natW, _, _ := gtk.BaseWidget(a.Root()).Measure(gtk.OrientationHorizontal, -1)
	if designWidth(a.Root()) != view.AudioW+20 || natW != view.AudioW+20 || minW >= natW || hh != view.AudioH {
		t.Fatalf("audio box made for %d px, asks for %d..%d px, %d px high at least", designWidth(a.Root()), minW, natW, hh)
	}
	cases := []struct {
		st       model.MediaState
		progress int
		ov       view.MediaOverlay
		play     bool
	}{
		{model.MediaRemote, 0, view.OverlayDownload, false},
		{model.MediaDownloading, 0, view.OverlaySpinner, false},
		{model.MediaDownloading, 40, view.OverlayProgress, false},
		{model.MediaReady, 0, view.OverlayNone, true},
		{model.MediaFailed, 0, view.OverlayRetry, false},
		{model.MediaExpired, 0, view.OverlayExpired, false},
	}
	for _, cs := range cases {
		m := audioMsg("a", "/a.wav", true, 7*time.Second, cs.st)
		m.Media.Progress = cs.progress
		if !a.Bind(BubbleBinding{Host: h, Msg: m}) {
			t.Fatal("bind refused")
		}
		if a.ov.ov != cs.ov || a.ov.progress != cs.progress || a.play.Visible() != cs.play || a.seek.Sensitive() != cs.play {
			t.Fatalf("state %v/%d: overlay %v/%d play %v seek %v", cs.st, cs.progress, a.ov.ov, a.ov.progress, a.play.Visible(), a.seek.Sensitive())
		}
		if a.time.Text() != "0:07" || !a.mic.Visible() || !a.portrait.Visible() || a.speed.Visible() || !a.root.HasCSSClass("voice") {
			t.Fatalf("state %v: voice note state wrong", cs.st)
		}
		a.download() // remote: fetch (no service: opens the path; not ready: nothing); failed: retry
		a.cancel()
	}
	// An audio file (not a voice note) with an unknown duration.
	a.Bind(BubbleBinding{Host: h, Msg: audioMsg("f", "/f.wav", false, 0, model.MediaRemote)})
	if a.mic.Visible() || a.portrait.Visible() || a.speed.Visible() || a.root.HasCSSClass("voice") || a.time.Text() != "--:--" {
		t.Fatalf("audio file: label %q", a.time.Text())
	}
	// Not ready: no stream on toggle or seek.
	a.toggle()
	a.seekTo(0.5)
	if a.stream != nil {
		t.Fatal("stream for remote media")
	}
	if a.Bind(BubbleBinding{Host: h, Msg: model.Message{ID: "x", Kind: model.KindAudio}}) {
		t.Fatal("bound without media")
	}
	a.download()
	a.refresh()
	a.Unbind()
}

func TestAudioPartRecycle(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	made := stubStreams(t, nil)
	c := mediaContext(&stubBackend{})
	row := newTimelineRow(c)
	showInWindow(t, row.root)
	ps := row.parts.slots[SlotContent]

	m := audioMsg("a", "/a.wav", true, 7*time.Second, model.MediaReady)
	row.bind(msgRow(m), false)
	a := ps.parts["media.audio"].(*audioPart)
	a.toggle()
	s := a.stream
	if s == nil || len(*made) != 1 || activeStream != s || (*made)[0].path != "/a.wav" {
		t.Fatal("toggle did not open and claim a stream")
	}
	// The message changed (a receipt): the stream survives the rebind.
	m2 := m
	m2.Status = model.StatusRead
	row.bind(msgRow(m2), false)
	pumpFor(30 * time.Millisecond)
	if a.stream != s || s.released {
		t.Fatal("same-message rebind lost the stream")
	}
	// Recycled for another message: released at once.
	row.bind(msgRow(audioMsg("b", "/b.wav", false, time.Second, model.MediaReady)), false)
	if !s.released || a.stream != nil || activeStream != nil {
		t.Fatal("recycled row kept the stream")
	}
	// Chat switch (row released): released at the next idle.
	a.toggle()
	s2 := a.stream
	row.release()
	if s2.released {
		t.Fatal("released before the idle")
	}
	pumpWithin(t, "chat switch released the stream", 5*time.Second, func() bool { return s2.released })
	// Seeking before prepared keeps the position for later.
	row.bind(msgRow(m), false)
	a.seekTo(0.25)
	if a.stream == nil || a.pending != 0.25 || a.seek.Value() != 0.25 {
		t.Fatalf("pending seek %v value %v", a.pending, a.seek.Value())
	}
	row.release()
	pumpFor(30 * time.Millisecond)
}

func TestAudioSingleActive(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	dir := mediaTempDir(t)
	p1 := writeWAV(t, dir, "one.wav", 2*time.Second)
	requireMediaBackend(t, p1)
	p2 := writeWAV(t, dir, "two.wav", 600*time.Millisecond)
	c := mediaContext(&stubBackend{})
	h := c.host()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	a := newAudioPart(h).(*audioPart)
	b := newAudioPart(h).(*audioPart)
	box.Append(a.Root())
	box.Append(b.Root())
	showInWindow(t, box)
	a.Bind(BubbleBinding{Host: h, Msg: audioMsg("a", p1, true, 0, model.MediaReady)})
	b.Bind(BubbleBinding{Host: h, Msg: audioMsg("b", p2, false, 0, model.MediaReady)})
	if a.time.Text() != "--:--" {
		t.Fatalf("unknown duration label %q", a.time.Text())
	}

	a.toggle()
	pumpWithin(t, "a playing", 5*time.Second, func() bool { return a.stream != nil && a.stream.Playing() })
	pumpWithin(t, "a label", 5*time.Second, func() bool { return strings.HasSuffix(a.time.Text(), " / 0:02") })
	if !a.pauseIcon.Visible() || a.playIcon.Visible() {
		t.Fatal("playing shows the play icon")
	}
	b.toggle()
	pumpWithin(t, "b playing, a paused", 5*time.Second, func() bool {
		return b.stream != nil && b.stream.Playing() && !a.stream.Playing()
	})
	if activeStream != b.stream {
		t.Fatal("b is not the active stream")
	}
	// b ends: back to 0, paused, the total shown.
	pumpWithin(t, "b ended", 5*time.Second, func() bool { return b.sawEnd && !b.stream.Playing() })
	pumpWithin(t, "b reset", 2*time.Second, func() bool { return b.time.Text() == "0:00" || b.time.Text() == "0:01" })
	if b.seek.Value() != 0 {
		t.Fatalf("ended seek value %v", b.seek.Value())
	}
	// Pause a, seek it to the middle while paused.
	a.toggle()
	pumpWithin(t, "a resumed", 5*time.Second, a.stream.Playing)
	a.toggle()
	pumpWithin(t, "a paused", 5*time.Second, func() bool { return !a.stream.Playing() })
	a.seekTo(0.5)
	pumpWithin(t, "a seeked", 5*time.Second, func() bool {
		pos, _ := a.stream.Position()
		return pos >= 900*time.Millisecond && pos <= 1100*time.Millisecond
	})
	pumpWithin(t, "a label mid", 2*time.Second, func() bool { return a.time.Text() == "0:01 / 0:02" })
	a.Unbind()
	b.Unbind()
	pumpFor(30 * time.Millisecond)
}

func TestPlayerFallbackWithoutBackend(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	launched := stubLaunch(t)
	made := stubStreams(t, errors.New("no media backend"))
	// "Open externally" needs a media service (no playback backend here).
	svc := &saveSvc{}
	serve := func(path, mime string) {
		svc.mu.Lock()
		svc.fetch = model.Media{State: model.MediaReady, LocalPath: path, Mime: mime}
		svc.mu.Unlock()
	}
	c := mediaContext(saveBackend{&stubBackend{}, svc})
	h := c.host()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	a := newAudioPart(h).(*audioPart)
	v := newVideoPart(h).(*videoPart)
	box.Append(a.Root())
	box.Append(v.Root())
	showInWindow(t, box)
	before := gifBudget.InUse()
	dir := mediaTempDir(t)
	wav := writeWAV(t, dir, "a.wav", 100*time.Millisecond)
	gifPath := sampleWebM(t)
	serve(wav, "audio/wav")

	a.Bind(BubbleBinding{Host: h, Msg: audioMsg("a", wav, true, 7*time.Second, model.MediaReady)})
	a.toggle()
	pumpWithin(t, "stream failed", 2*time.Second, func() bool { return a.failed != "" }) // after FetchMedia
	if a.failed != wav || !a.open.Visible() || a.play.Visible() || a.seek.Visible() || a.stream != nil || !(*made)[0].released {
		t.Fatalf("audio fallback: failed %q open %v play %v", a.failed, a.open.Visible(), a.play.Visible())
	}
	a.open.Activate() // GtkButton emits "clicked" after its activate animation
	pumpWithin(t, "open clicked", 2*time.Second, func() bool { return len(*launched) == 1 })
	if len(*launched) != 1 || (*launched)[0] != wav {
		t.Fatalf("launched %v", *launched)
	}
	a.toggle() // failed: nothing
	if len(*made) != 1 {
		t.Fatal("retried a failed stream")
	}

	serve(gifPath, "video/webm")
	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("g", gifPath, true, model.MediaReady)})
	pumpWithin(t, "GIF failed", 2*time.Second, func() bool { return v.failed != "" }) // after FetchMedia
	if v.failed != gifPath || !v.open.Visible() || v.pb.stream != nil || gifBudget.InUse() != before {
		t.Fatalf("GIF fallback: failed %q open %v budget %d", v.failed, v.open.Visible(), gifBudget.InUse())
	}
	v.activate()
	pumpWithin(t, "GIF launch", 5*time.Second, func() bool { return len(*launched) == 2 })
	if len(*launched) != 2 || (*launched)[1] != gifPath {
		t.Fatalf("launched %v", *launched)
	}
	v.restAtStart() // failed: nothing
	a.Unbind()
	v.Unbind()
}

// TestPlayerFallbackBrokenFile uses the real media backend: a file that is
// not audio reports an error and the part offers "Open externally".
func TestPlayerFallbackBrokenFile(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	dir := mediaTempDir(t)
	broken := filepath.Join(dir, "broken.wav")
	if err := os.WriteFile(broken, []byte("this is not audio at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := mediaContext(&stubBackend{})
	h := c.host()
	a := newAudioPart(h).(*audioPart)
	showInWindow(t, a.Root())
	a.Bind(BubbleBinding{Host: h, Msg: audioMsg("a", broken, true, 0, model.MediaReady)})
	a.toggle()
	pumpWithin(t, "stream error", 10*time.Second, func() bool { return a.failed != "" })
	if !a.open.Visible() || a.play.Visible() {
		t.Fatal("broken file: no fallback")
	}
	a.Unbind()
}

func TestPlayerShotActions(t *testing.T) {
	registerPlayerForTest(t)
	resetActive(t)
	fb := m4Fake(t, 5*time.Millisecond)
	var audioErr, gifErr, timeoutErr, condErr error
	audioDone, gifDone, timeoutDone, condDone := false, false, false, false
	runUISteps(t, fb, Options{Page: PageMain}, steps(
		stepLoaded,
		stepOpen(fake.M4ChatID),
		uiStep{"gif action", func(u *ui) bool {
			extensions.shots["gif-first-frame"](u.c.host(), func(err error) { gifErr, gifDone = err, true })
			return true
		}},
		uiStep{"gif done", func(u *ui) bool { return gifDone }},
		uiStep{"audio action", func(u *ui) bool {
			extensions.shots["audio-paused-mid"](u.c.host(), func(err error) { audioErr, audioDone = err, true })
			return true
		}},
		uiStep{"audio done", func(u *ui) bool { return audioDone }},
		uiStep{"timeout and error paths", func(u *ui) bool {
			waitPlayer(u.c.host(), 100*time.Millisecond, func() (bool, error) { return false, nil }, func(err error) { timeoutErr, timeoutDone = err, true })
			waitPlayer(u.c.host(), time.Second, func() (bool, error) { return false, errors.New("boom") }, func(err error) { condErr, condDone = err, true })
			return true
		}},
		uiStep{"paths done", func(u *ui) bool { return timeoutDone && condDone }},
		uiStep{"cleanup", func(u *ui) bool {
			for a := range playerPartsFor(u.c.host()).audio {
				if a.stream != nil && a.stream.Playing() {
					failf("audio still playing after the action")
				}
			}
			return true
		}},
	)...)
	if timeoutErr == nil || condErr == nil || condErr.Error() != "boom" {
		t.Fatalf("timeout %v cond %v", timeoutErr, condErr)
	}
	for name, err := range map[string]error{"gif-first-frame": gifErr, "audio-paused-mid": audioErr} {
		if err != nil {
			if strings.Contains(err.Error(), "cannot play here") {
				t.Skipf("%s: no media backend: %v", name, err)
			}
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestVideoKeyboardActivation(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	stubStreams(t, nil)
	c := mediaContext(&stubBackend{})
	h := c.host()
	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	if !v.act.Focusable() || v.pic.Focusable() {
		t.Fatal("the video activator button (not the picture) must hold the focus")
	}
	prev := mediaViewer
	defer func() { mediaViewer = prev }()
	opened := 0
	mediaViewer = func(*Host, model.Chat, model.Message) { opened++ }
	v.act.Emit("clicked")
	if opened != 0 {
		t.Fatal("unbound part activated")
	}
	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("v", sampleWebM(t), false, model.MediaReady)})
	v.act.Emit("clicked")
	if opened != 1 {
		t.Fatalf("opened %d", opened)
	}
	// A rested GIF: activating replays it.
	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("g", "/g.webm", true, model.MediaReady)})
	v.rest()
	if v.pb.stream != nil {
		t.Fatal("GIF not rested")
	}
	v.act.Emit("clicked")
	if v.pb.stream == nil || v.pb.done {
		t.Fatal("activation did not replay the rested GIF")
	}
	v.Unbind()
	pumpFor(20 * time.Millisecond)
}

// TestVideoThumbFallbackAsksBackend: a thumbnail file that is gone (cache
// evicted) is recreated through MediaThumbnail.
func TestVideoThumbFallbackAsksBackend(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	fb := m4Fake(t, 5*time.Millisecond)
	c := mediaContext(fb)
	h := c.host()
	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	m := videoMsg("m4-group-video", "", false, model.MediaRemote)
	m.ChatID = fake.M4GroupID
	m.Media.ThumbPath = filepath.Join(t.TempDir(), "evicted-thumb.png")
	v.Bind(BubbleBinding{Host: h, Msg: m})
	pumpWithin(t, "thumbnail", 5*time.Second, func() bool { return v.thumbDone })
	if !v.thumbAsked || v.thumb == nil || v.thumb.Tex == nil || !v.frame.HasCSSClass("loaded") {
		t.Fatalf("asked %v thumb %v", v.thumbAsked, v.thumb)
	}
	// Bound again with the (now cached) recreated thumbnail: shown at once.
	v.Bind(BubbleBinding{Host: h, Msg: m})
	v.Unbind()
}

func TestAudioSeekDragAndLabels(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	made := stubStreams(t, nil)
	c := mediaContext(&stubBackend{})
	h := c.host()
	a := newAudioPart(h).(*audioPart)
	showInWindow(t, a.Root())
	if a.play.TooltipText() != "Play" {
		t.Fatalf("play label %q", a.play.TooltipText())
	}
	a.setPlayLabel(true)
	if a.play.TooltipText() != "Pause" {
		t.Fatal("pause label")
	}
	a.setPlayLabel(false)
	a.dragStart() // unbound: ignored
	if a.dragging {
		t.Fatal("drag on an unbound part")
	}
	a.Bind(BubbleBinding{Host: h, Msg: audioMsg("a", "/a.wav", true, 7*time.Second, model.MediaReady)})
	a.dragStart()
	a.changeValue(0.3)
	a.changeValue(0.6)
	a.refresh()
	if len(*made) != 0 || a.dragTo != 0.6 || a.pending != -1 {
		t.Fatalf("drag sought: made %d to %v pending %v", len(*made), a.dragTo, a.pending)
	}
	a.dragEnd()
	if len(*made) != 1 || a.pending != 0.6 || a.dragging {
		t.Fatalf("release: made %d pending %v", len(*made), a.pending)
	}
	a.dragEnd() // not dragging: nothing
	a.dragStart()
	a.dragEnd() // pressed without moving: no seek
	if a.pending != 0.6 {
		t.Fatal("a click without a move sought")
	}
	a.changeValue(0.1) // keyboard: seeks at once
	if a.pending != 0.1 {
		t.Fatalf("key seek pending %v", a.pending)
	}
	a.Unbind()
	pumpFor(20 * time.Millisecond)
}

// TestHidePausesPlayback: closing the window to the tray (hiding it)
// pauses the playing voice note.
func TestHidePausesPlayback(t *testing.T) {
	registerPlayerForTest(t)
	resetActive(t)
	fb := m4Fake(t, 5*time.Millisecond)
	voice := m4Message(t, fb, fake.M4ChatID, fake.M4MsgVoice)
	var a *audioPart
	runUISteps(t, fb, Options{Page: PageMain}, steps(
		stepLoaded,
		uiStep{"play", func(u *ui) bool {
			a = newAudioPart(u.c.host()).(*audioPart)
			a.Bind(BubbleBinding{Host: u.c.host(), Msg: voice})
			a.toggle()
			return true
		}},
		uiStep{"playing", func(u *ui) bool {
			if a.failed != "" {
				failf("no media backend: %s", a.failed)
			}
			return a.stream != nil && a.stream.Playing()
		}},
		uiStep{"hide", func(u *ui) bool {
			u.window.SetVisible(false)
			return true
		}},
		uiStep{"paused", func(u *ui) bool { return !a.stream.Playing() }},
		uiStep{"cleanup", func(u *ui) bool {
			a.Unbind()
			u.window.SetVisible(true)
			return true
		}},
	)...)
}

// openTestLightbox opens msg in the lightbox inside a window sized by
// request (no minimum window size assumed).
func openTestLightbox(t *testing.T, h *Host, chatID string, msg model.Message) *lightbox {
	t.Helper()
	openLightbox(h, model.Chat{ID: chatID}, msg)
	lb := lightboxSlotOf(h).cur
	if lb == nil {
		t.Fatal("lightbox not opened")
	}
	t.Cleanup(lb.release)
	lb.root.SetSizeRequest(640, 480)
	win := gtk.NewWindow()
	win.SetChild(lb.root)
	win.Present()
	t.Cleanup(win.Destroy)
	pumpWithin(t, "lightbox mapped", 5*time.Second, lb.root.Mapped)
	return lb
}

// TestLightboxRealPlayer wires the production player into the lightbox:
// a playing lightbox video pauses a voice note and the other way round;
// GIFs take a budget slot; moving on and closing release the streams.
func TestLightboxRealPlayer(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	registerAudioPart()
	resetActive(t)
	prevPlayer := lightboxPlayer
	t.Cleanup(func() { lightboxPlayer = prevPlayer })
	lightboxPlayer = newLightboxPlayer
	sample := sampleWebM(t)
	requireMediaBackend(t, sample)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	note := newAudioPart(h).(*audioPart)
	showInWindow(t, note.Root())
	note.Bind(BubbleBinding{Host: h, Msg: m4Message(t, fb, fake.M4ChatID, fake.M4MsgVoice)})
	note.toggle()
	pumpWithin(t, "voice note playing", 5*time.Second, func() bool { return note.stream != nil && note.stream.Playing() })
	if !note.speed.Visible() || note.portrait.Visible() {
		t.Fatal("playing voice note should replace the portrait with playback speed")
	}
	for i, want := range []string{"1.5×", "2×", "1×"} {
		note.cycleRate()
		if note.speed.Label() != want || mediaFileRate(note.stream.mf) != []float64{1.5, 2, 1}[i] {
			t.Fatalf("playback speed: got %q at %gx, want %q", note.speed.Label(), mediaFileRate(note.stream.mf), want)
		}
	}

	before := gifBudget.InUse()
	video := m4Message(t, fb, fake.M4ChatID, fake.M4MsgVideo)
	lb := openTestLightbox(t, h, fake.M4ChatID, video)
	pumpWithin(t, "lightbox player", 10*time.Second, func() bool { return lb.video != nil })
	p, ok := lb.video.(*lightboxPlayerView)
	if !ok {
		t.Fatalf("lightbox player is %T", lb.video)
	}
	pumpWithin(t, "video playing, note paused", 5*time.Second, func() bool {
		return p.s.Playing() && !note.stream.Playing()
	})
	if activeStream != p.s || p.video.MediaStream() == nil || gifBudget.InUse() != before {
		t.Fatal("video did not claim playback / no GtkVideo stream / took a GIF slot")
	}
	// The voice note again: the lightbox video pauses.
	note.toggle()
	pumpWithin(t, "note playing, video paused", 5*time.Second, func() bool {
		return note.stream.Playing() && !p.s.Playing()
	})
	// Space in the lightbox: the video plays, the note pauses.
	p.TogglePlay()
	pumpWithin(t, "video again", 5*time.Second, func() bool { return p.s.Playing() && !note.stream.Playing() })
	p.TogglePlay()
	pumpWithin(t, "video paused", 5*time.Second, func() bool { return !p.s.Playing() })
	pumpWithin(t, "video allocated", 5*time.Second, func() bool { return p.video.Width() > 0 && p.video.Height() > lightboxControlsH })
	if p.onPicture(10, float64(p.video.Height()+5)) {
		t.Fatal("a click under the video counts as on the picture")
	}
	if w, hh := p.video.Width(), p.video.Height(); w > 0 && hh > lightboxControlsH && !p.onPicture(float64(w)/2, float64(hh-10)) {
		t.Fatal("the controls strip counts as backdrop")
	}

	// Older item (the GIF): the video's stream is released; the GIF takes
	// a slot, plays muted and loops, and does not claim playback.
	vs := p.s
	pumpWithin(t, "neighbours", 5*time.Second, func() bool { return !lb.olderBusy && !lb.newerBusy })
	lb.step(true)
	if !vs.released {
		t.Fatal("moving on kept the video stream")
	}
	pumpWithin(t, "gif player", 10*time.Second, func() bool { return lb.video != nil })
	g := lb.video.(*lightboxPlayerView)
	pumpWithin(t, "gif playing", 5*time.Second, g.s.Playing)
	if !g.gif || !g.slot || gifBudget.InUse() != before+1 || activeStream == g.s || g.s.exclusive {
		t.Fatalf("gif: slot %v budget %d", g.slot, gifBudget.InUse())
	}
	lb.close()
	if !g.s.released || gifBudget.InUse() != before {
		t.Fatalf("close: released %v budget %d", g.s.released, gifBudget.InUse())
	}
	g.Release()    // idempotent
	g.TogglePlay() // released: nothing
	note.Unbind()
	pumpFor(30 * time.Millisecond)
}

// TestLightboxPlayerFallback: a stream that fails at once makes the
// lightbox open the file externally; one that fails later shows "Open
// externally" (guarded) and frees its stream and slot.
func TestLightboxPlayerFallback(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	resetActive(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	stubStreams(t, errors.New("no media backend"))
	if v := newLightboxPlayer(h, "/x.webm", false); v != nil {
		t.Fatal("a failing stream made a player")
	}

	made := stubStreams(t, nil)
	var launched []string
	prevLaunch := lightboxLaunch
	t.Cleanup(func() { lightboxLaunch = prevLaunch })
	lightboxLaunch = func(_ *Host, _ model.Chat, msg model.Message, path string) {
		launched = append(launched, msg.ID+":"+path)
	}
	gif := m4Message(t, fb, fake.M4ChatID, fake.M4MsgGIF)
	before := gifBudget.InUse()
	lb := openTestLightbox(t, h, fake.M4ChatID, gif)
	pumpWithin(t, "gif player", 10*time.Second, func() bool { return lb.video != nil })
	p := lb.video.(*lightboxPlayerView)
	if len(*made) != 1 || !p.slot || gifBudget.InUse() != before+1 {
		t.Fatalf("made %d slot %v", len(*made), p.slot)
	}
	p.openExternally() // only offered after an error, but guarded anyway
	(*made)[0].forced = errors.New("codec missing")
	p.changed()
	if !p.failed || !p.open.Visible() || p.video.Visible() || !(*made)[0].released || gifBudget.InUse() != before {
		t.Fatal("async error: no fallback / stream or slot kept")
	}
	p.changed()    // already failed: nothing
	p.TogglePlay() // failed: nothing
	p.openExternally()
	if len(launched) != 2 || !strings.HasPrefix(launched[1], fake.M4MsgGIF+":") {
		t.Fatalf("launched %v", launched)
	}
	lb.close()
	p.openExternally() // closed: nothing
	if len(launched) != 2 {
		t.Fatal("launched after close")
	}
}
