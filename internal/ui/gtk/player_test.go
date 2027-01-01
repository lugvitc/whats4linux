package gtkui

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestGIFLoops(t *testing.T) {
	g := newGIFLoops(3)
	if !g.Ended() || !g.Ended() || g.Ended() {
		t.Fatal("3 loops: replay twice, then stop")
	}
	if g.Ended() {
		t.Fatal("replayed after the last loop")
	}
	g.Reset()
	if !g.Ended() || !g.Ended() || g.Ended() {
		t.Fatal("reset did not restart the count")
	}
	for _, n := range []int{0, 1, -2} {
		g := newGIFLoops(n)
		if g.Ended() {
			t.Fatalf("max %d replayed", n)
		}
	}
	if g := newGIFLoops(gifMaxLoops); g.max != 3 {
		t.Fatalf("React MAX_GIF_LOOPS is 3, got %d", g.max)
	}
}

func TestStreamBudget(t *testing.T) {
	b := &streamBudget{max: 3}
	for i := 0; i < 3; i++ {
		if !b.Acquire() {
			t.Fatalf("slot %d refused", i)
		}
	}
	if b.Acquire() || b.InUse() != 3 {
		t.Fatal("over budget")
	}
	b.Release()
	if b.InUse() != 2 || !b.Acquire() {
		t.Fatal("release did not free a slot")
	}
	for i := 0; i < 10; i++ {
		b.Release()
	}
	if b.InUse() != 0 {
		t.Fatalf("below zero: %d", b.InUse())
	}
	zero := &streamBudget{}
	if zero.Acquire() {
		t.Fatal("max 0 gave a slot")
	}
	// Concurrent use stays consistent.
	c := &streamBudget{max: 5}
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.Acquire() {
				mu.Lock()
				got++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if got != 5 || c.InUse() != 5 {
		t.Fatalf("concurrent acquire %d, in use %d", got, c.InUse())
	}
	if gifBudget.max != gifMaxStreams || gifMaxStreams != 3 {
		t.Fatal("R-M4-1: 3 GIF streams")
	}
}

func TestSeekFraction(t *testing.T) {
	cases := []struct{ x, w, want float64 }{
		{0, 100, 0},
		{50, 100, 0.5},
		{100, 100, 1},
		{150, 100, 1},
		{-5, 100, 0},
		{10, 0, 0},
		{10, -1, 0},
		{math.NaN(), 100, 0},
		{10, math.NaN(), 0},
		{10, math.Inf(1), 0},
		{math.Inf(1), 100, 1},
		{math.Inf(-1), 100, 0},
	}
	for _, c := range cases {
		if got := seekFraction(c.x, c.w); got != c.want {
			t.Errorf("seekFraction(%v, %v) = %v, want %v", c.x, c.w, got, c.want)
		}
	}
	if clampFraction(0.25) != 0.25 {
		t.Fatal("clamp changed an in-range value")
	}
}

func TestPlayerLabel(t *testing.T) {
	s := time.Second
	cases := []struct {
		pos, dur time.Duration
		playing  bool
		want     string
	}{
		{0, 7 * s, false, "0:07"},                              // not started: the total
		{0, 7 * s, true, "0:00 / 0:07"},                        // playing at 0
		{3 * s, 7 * s, true, "0:03 / 0:07"},                    // playing
		{3 * s, 7 * s, false, "0:03 / 0:07"},                   // paused mid-way
		{7 * s, 7 * s, false, "0:07"},                          // ended
		{9 * s, 7 * s, true, "0:07 / 0:07"},                    // past the end while playing: clamped
		{0, 0, false, "--:--"},                                 // unknown duration
		{-s, 0, false, "--:--"},                                // negative position
		{2 * s, 0, true, "0:02 / --:--"},                       // unknown duration while playing
		{2 * s, 0, false, "0:02 / --:--"},                      // unknown duration, paused mid-way
		{0, -s, false, "--:--"},                                // negative duration
		{0, time.Hour + 2*time.Minute + 3*s, false, "1:02:03"}, // hours
		{61 * s, time.Hour + 2*time.Minute + 3*s, false, "1:01 / 1:02:03"},
		{3*s + 999*time.Millisecond, 7 * s, false, "0:03 / 0:07"}, // whole seconds
	}
	for _, c := range cases {
		if got := playerLabel(c.pos, c.dur, c.playing); got != c.want {
			t.Errorf("playerLabel(%v, %v, %v) = %q, want %q", c.pos, c.dur, c.playing, got, c.want)
		}
	}
}

func TestStreamKeeper(t *testing.T) {
	var dropped []int
	var queued []func()
	k := &streamKeeper[int]{drop: func(v int) { dropped = append(dropped, v) }, later: func(f func()) { queued = append(queued, f) }}
	runQueued := func() {
		q := queued
		queued = nil
		for _, f := range q {
			f()
		}
	}

	// Unbind then Bind of the same message: kept.
	k.park("a", 1)
	if v, ok := k.take("a"); !ok || v != 1 {
		t.Fatalf("take = %v %v", v, ok)
	}
	runQueued()
	if len(dropped) != 0 {
		t.Fatalf("dropped a taken stream: %v", dropped)
	}

	// Unbind with no Bind before the idle: dropped.
	k.park("a", 2)
	runQueued()
	if len(dropped) != 1 || dropped[0] != 2 {
		t.Fatalf("idle drop %v", dropped)
	}
	if _, ok := k.take("a"); ok {
		t.Fatal("took a dropped stream")
	}

	// Bind of another message: dropped at once.
	k.park("a", 3)
	if _, ok := k.take("b"); ok {
		t.Fatal("took another message's stream")
	}
	if len(dropped) != 2 || dropped[1] != 3 {
		t.Fatalf("mismatch drop %v", dropped)
	}
	runQueued()
	if len(dropped) != 2 {
		t.Fatalf("double drop %v", dropped)
	}

	// Parking twice drops the first.
	k.park("a", 4)
	k.park("b", 5)
	if len(dropped) != 3 || dropped[2] != 4 {
		t.Fatalf("re-park %v", dropped)
	}
	k.flush()
	k.flush()
	if len(dropped) != 4 || dropped[3] != 5 {
		t.Fatalf("flush %v", dropped)
	}
	runQueued()
	if len(dropped) != 4 {
		t.Fatalf("stale idle dropped again: %v", dropped)
	}

	// A nil drop func is allowed.
	n := &streamKeeper[int]{later: func(func()) {}}
	n.park("x", 1)
	n.flush()
	if n.has {
		t.Fatal("flush kept the value")
	}
}

// TestMediaStreamDetached checks the wrapper's guards without a GTK
// stream (released or never opened): every call is a safe no-op.
func TestMediaStreamDetached(t *testing.T) {
	var nilStream *mediaStream
	nilStream.OnChange(func() {})
	nilStream.Release()
	if nilStream.Error() != nil || nilStream.Path() != "" || nilStream.Playing() || nilStream.Paintable() != nil {
		t.Fatal("nil stream not inert")
	}
	s := &mediaStream{path: "/x.wav"}
	s.Play()
	s.Pause()
	s.Seek(0.5)
	if pos, dur := s.Position(); pos != 0 || dur != 0 {
		t.Fatal("position of a closed stream")
	}
	if s.Playing() || s.Ended() || s.Prepared() || s.Error() != nil || s.Paintable() != nil || s.Path() != "/x.wav" {
		t.Fatal("closed stream not inert")
	}
	called := false
	s.OnChange(func() { called = true })
	s.released = true
	s.changed() // released: nothing queued
	if s.queued || called {
		t.Fatal("released stream queued a change")
	}
	s.released = false
	s.queued = true
	s.changed() // already queued: coalesced
	s.queued = false

	boom := errors.New("no media backend")
	f := &mediaStream{forced: boom}
	if !errors.Is(f.Error(), boom) {
		t.Fatal("forced error not reported")
	}
	f.Release()
	f.Release()
	if !f.released || f.onChange != nil {
		t.Fatal("release did not detach")
	}
}

func TestClaimPlayback(t *testing.T) {
	prev := activeStream
	defer func() { activeStream = prev }()
	a, b := &mediaStream{}, &mediaStream{}
	claimPlayback(a)
	if activeStream != a {
		t.Fatal("a not active")
	}
	claimPlayback(a)
	claimPlayback(b) // pauses a (inert here)
	if activeStream != b {
		t.Fatal("b not active")
	}
	b.Release()
	if activeStream != nil {
		t.Fatal("released stream still active")
	}
	a.Release()
}

// TestPlayerLaunchesAreGuarded: every external launch of the player and
// the lightbox goes through checkAndLaunch: a "video" whose file is a PE
// executable (cached as .bin, GIO would sniff MZ and run it) is saved to
// Downloads instead; a real video is launched.
func TestPlayerLaunchesAreGuarded(t *testing.T) {
	e := newSaveEnv(t)
	dir := t.TempDir()
	pe := writeTemp(t, dir, "m4-video.bin", "MZ\x90\x00\x03\x00\x00\x00PE payload")
	webm := writeTemp(t, dir, "m4-video.webm", "\x1aE\xdf\xa3 webm")
	video := func(id, mime string) model.Message {
		return model.Message{ID: id, ChatID: "c@s.whatsapp.net", Kind: model.KindVideo,
			Media: &model.Media{Mime: mime, State: model.MediaReady, LocalPath: pe}}
	}
	for i, launch := range []func(h *Host, chat model.Chat, msg model.Message, path string){
		launchMediaFile, lightboxLaunch,
	} {
		e.toasts, e.launched = nil, nil
		e.svc.name = "saved-" + string(rune('a'+i)) + ".bin" // no clash between rounds
		launch(e.h, model.Chat{}, video("pe"+string(rune('0'+i)), "application/x-msdownload"), pe)
		e.until(t, func() bool { return len(e.toasts) > 0 })
		if len(e.launched) != 0 || !strings.HasPrefix(e.toasts[0], "Saved instead of opening") {
			t.Fatalf("launcher %d: launched %v toasts %v", i, e.launched, e.toasts)
		}
		// Even with an innocent mime, the MZ head is caught.
		e.toasts = nil
		e.svc.name = "saved-mime-" + string(rune('a'+i)) + ".bin"
		launch(e.h, model.Chat{}, video("pe-mime"+string(rune('0'+i)), "video/mp4"), pe)
		e.until(t, func() bool { return len(e.toasts) > 0 })
		if len(e.launched) != 0 {
			t.Fatalf("launcher %d launched a PE file with a video mime", i)
		}
		launch(e.h, model.Chat{}, video("ok"+string(rune('0'+i)), "video/webm"), webm)
		e.until(t, func() bool { return len(e.launched) > 0 })
		if e.launched[0] != webm {
			t.Fatalf("launcher %d: launched %v", i, e.launched)
		}
	}
	if len(e.svc.savedTo()) != 4 {
		t.Fatalf("saved %v, want 4 saves instead of launches", e.svc.savedTo())
	}
	launchMediaFile(e.h, model.Chat{}, video("empty", "video/webm"), "") // nothing to open
}

// TestNoRawMediaStreamError: gotk4's MediaStream.Error (v0.3.1 and v0.4.1)
// frees a GError it does not own (a second call reads freed memory); only the
// mediaStreamError helper may read a stream's error.
func TestNoRawMediaStreamError(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v", err)
	}
	// Receivers that are GTK media streams: .mf, MediaFile/MediaStream
	// values and accessors, BaseMediaStream(...), GtkVideo's stream.
	raw := regexp.MustCompile(`(\bmf|MediaFile\w*\([^)]*\)|MediaStream\w*\([^)]*\)|\.MediaStream|\bms|\bstream)\.Error\(\)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "player_cgo.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if raw.MatchString(line) {
				t.Errorf("%s:%d calls gotk4 MediaStream.Error(); use mediaStreamError: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if !raw.MatchString("return s.mf.Error()") || !raw.MatchString("gtk.BaseMediaStream(v).Error()") || raw.MatchString("s.Error()") {
		t.Fatal("pattern does not catch the raw call / flags the wrapper")
	}
}

// TestNoRawMediaFileClear: closing GTK's GStreamer media file directly can
// abort the process (GstPlay finalized on its own thread, GStreamer
// ≤ 1.28.8); media files are closed only through retireMediaFile /
// clearMediaFile (player_cgo.go).
func TestNoRawMediaFileClear(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v", err)
	}
	raw := regexp.MustCompile(`(\bmf|MediaFile\w*\([^)]*\)|\bfile)\.Clear\(\)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "player_cgo.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if raw.MatchString(line) {
				t.Errorf("%s:%d closes a GtkMediaFile directly; use retireMediaFile: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if !raw.MatchString("s.mf.Clear()") || !raw.MatchString("gtk.NewMediaFile().Clear()") || raw.MatchString("lb.loader.cache.Clear()") {
		t.Fatal("pattern does not catch the raw call / flags other Clear methods")
	}
}

// TestSingleMediaFileCreationSite: newMediaStream is the only place that
// creates a GtkMediaFile, so every one is closed through Release /
// retireMediaFile. A GtkVideo given a file (gtk_video_new_for_* or
// set_file/filename/resource) would create and close its own, unguarded.
func TestSingleMediaFileCreationSite(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v", err)
	}
	create := regexp.MustCompile(`gtk\.NewMediaFile\w*\(`)
	video := regexp.MustCompile(`gtk\.NewVideoFor\w*\(|\b(video|v|p\.video)\.Set(File|Filename|Resource)\(`)
	sites := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if create.MatchString(line) {
				sites++
				if f != "player.go" || !strings.Contains(line, "mf = gtk.NewMediaFileFor") {
					t.Errorf("%s:%d creates a GtkMediaFile outside newMediaStream: %s", f, i+1, strings.TrimSpace(line))
				}
			}
			if video.MatchString(line) {
				t.Errorf("%s:%d gives a GtkVideo a file (its own media file, closed unguarded): %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if sites != 2 {
		t.Fatalf("%d GtkMediaFile creation sites, want 2 (newMediaStream: with and without tags)", sites)
	}
	if !video.MatchString("gtk.NewVideoForFilename(p)") || !video.MatchString("p.video.SetFile(f)") || video.MatchString("p.video.SetMediaStream(ms)") {
		t.Fatal("video pattern wrong")
	}
}
