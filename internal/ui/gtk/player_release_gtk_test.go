// GTK display tests of closing GTK's GStreamer media files (see
// player_cgo.go): a stream released while GStreamer prepares or plays it
// must not log GLib criticals nor abort the process.

//go:build !race

package gtkui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

const (
	releaseStressEnv    = "W4L_RELEASE_STRESS"
	releaseStressRounds = 150
)

// glibTrouble matches what the GStreamer teardown bugs print: GLib
// criticals ("assertion 'G_IS_OBJECT (object)' failed") and the abort
// ("g_mutex_clear() called on uninitialised or locked mutex").
var glibTrouble = regexp.MustCompile(`assertion '|g_mutex_clear|CRITICAL|core dumped|SIGABRT`)

// TestMediaFileReleaseIsSafe runs TestMediaFileReleaseStressChild in a
// child process (an abort must fail this test, not end the run): streams
// released while preparing, playing or looping. Before the fix the child
// logged a g_object_unref critical for every stream released before it
// was prepared and aborted in gst_play_finalize within ~100 releases.
func TestMediaFileReleaseIsSafe(t *testing.T) {
	testUI(t)
	if os.Getenv(releaseStressEnv) != "" {
		t.Skip("in the child")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMediaFileReleaseStressChild$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), releaseStressEnv+"=1")
	out, err := cmd.CombinedOutput()
	log := string(out)
	if strings.Contains(log, "--- SKIP: TestMediaFileReleaseStressChild") {
		t.Skipf("child skipped:\n%s", tail(log, 20))
	}
	if err != nil || !strings.Contains(log, "--- PASS: TestMediaFileReleaseStressChild") {
		t.Fatalf("child failed (%v):\n%s", err, tail(log, 40))
	}
	if bad := glibTrouble.FindAllString(log, -1); len(bad) > 0 {
		t.Fatalf("child logged %d GLib problems:\n%s", len(bad), tail(log, 40))
	}
	if strings.Contains(log, "stuck stopping") {
		t.Logf("child: %s", tail(log, 4))
	}
}

// waitRetired pumps the main loop until every retired media file is closed
// and its GstPlay finalized (or stuck: see gstPlayDrainStates). Tests
// whose streams play files in a t.TempDir call it before the directory is
// removed: a stream released while preparing still opens its file.
//
// A pipeline can deadlock inside GStreamer while it stops (decodebin3: the
// GstPlay thread deactivates pads holding a decodebin3 lock that a
// multiqueue streaming thread, holding the pad's stream lock, waits for in
// a pad probe; seen ~1 in 2000 releases while playing, before and after
// the guard). The guard then leaves it alone instead of freezing the UI;
// such a pipeline is logged, not failed. A quiet pipeline the guard did
// not release fails the test.
func waitRetired(t *testing.T) {
	t.Helper()
	const stuckAfter = 5 * time.Second
	deadline := time.Now().Add(30 * time.Second)
	mc := glibv2.MainContextDefault()
	for {
		settling, stuck, quiet := gstPlayDrainStates(stuckAfter)
		if quiet > 0 {
			t.Fatalf("%d quiet GstPlays not released", quiet)
		}
		if len(retiring) == 0 && settling == 0 {
			if stuck > 0 {
				t.Logf("%d GStreamer pipelines stuck stopping (GStreamer deadlock), left alone", stuck)
			}
			return
		}
		if time.Now().After(deadline) {
			_, off, abandoned := gstPlayDrains()
			t.Fatalf("retired media files: %d not closed, %d GstPlays settling, %d stuck (%d abandoned, %d finalized off the main thread)",
				len(retiring), settling, stuck, abandoned, off)
		}
		if !mc.Iteration(false) {
			time.Sleep(time.Millisecond)
		}
	}
}

// mediaTempDir is a t.TempDir for files that real media streams play: the
// test waits for its retired streams (waitRetired) before the directory is
// removed.
func mediaTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() { waitRetired(t) }) // runs before the removal
	return dir
}

// requireStreamsReleased fails t if it leaves media streams unreleased:
// after its other cleanups (testUI registers this first) the number of
// live streams must be back where it started. Streams dropped without
// Release are collected and released from the main loop meanwhile.
func requireStreamsReleased(t *testing.T) {
	t.Helper()
	start := liveStreams.Load()
	t.Cleanup(func() {
		mc := glibv2.MainContextDefault()
		for deadline := time.Now().Add(5 * time.Second); liveStreams.Load() > start; {
			if time.Now().After(deadline) {
				t.Errorf("%d media streams not released", liveStreams.Load()-start)
				return
			}
			runtime.GC()
			for mc.Iteration(false) {
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
}

// tail is the last n lines of s.
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// TestMediaFileReleaseStressChild is TestMediaFileReleaseIsSafe's child:
// audio (WAV), video (VP8 WebM: GL paintable) and a file that fails before
// it is prepared, released while preparing, while playing and never played.
func TestMediaFileReleaseStressChild(t *testing.T) {
	if os.Getenv(releaseStressEnv) == "" {
		t.Skip("run by TestMediaFileReleaseIsSafe")
	}
	testUI(t)
	dir := mediaTempDir(t)
	wav := writeWAV(t, dir, "s.wav", time.Second)
	requireMediaBackend(t, wav)
	broken := filepath.Join(dir, "broken.wav")
	if err := os.WriteFile(broken, []byte("this is not audio at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := []string{wav, wav, wav, sampleWebM(t), broken}
	prevMax := retireMax
	retireMax = releaseStressRounds // the cap is TestRetireMediaFile's
	t.Cleanup(func() { retireMax = prevMax })
	mc := glibv2.MainContextDefault()
	guarded, failed := 0, 0
	for i := range releaseStressRounds {
		s := newMediaStream(files[i%len(files)], true, i%2 == 0)
		switch i % 3 {
		case 0: // released while GStreamer prepares it
			s.Play()
		case 1: // released while playing (position ticks), or failed
			s.Play()
			pumpWithin(t, "prepared or failed", 10*time.Second, func() bool { return s.Prepared() || s.Error() != nil })
			if s.Error() != nil {
				failed++
			} else if mediaFileGuardable(s.mf) {
				guarded++
			}
			time.Sleep(time.Duration(i%7) * time.Millisecond)
		} // case 2: released at once, never played
		s.Release()
		for range i % 4 {
			mc.Iteration(false)
		}
	}
	waitRetired(t)
	if _, off, _ := gstPlayDrains(); off != 0 {
		t.Fatalf("%d GstPlays finalized off the main thread", off)
	}
	if guarded == 0 || failed == 0 {
		t.Fatalf("guarded %d failed %d: GTK's media file layout changed? (media_teardown.c)", guarded, failed)
	}
}

// TestRetireMediaFile: a prepared file is closed at once; one still
// preparing is kept (paused, no handlers of ours) until it is prepared;
// one that never prepares is closed after retireTimeout.
func TestRetireMediaFile(t *testing.T) {
	testUI(t)
	wav := writeWAV(t, mediaTempDir(t), "r.wav", time.Second)
	requireMediaBackend(t, wav)
	prevTimeout, prevMax := retireTimeout, retireMax
	t.Cleanup(func() { retireTimeout, retireMax = prevTimeout, prevMax })
	before := len(retiring)

	// Prepared: closed now, its GstPlay guarded and finalized.
	s := newMediaStream(wav, true, false)
	pumpWithin(t, "prepared", 10*time.Second, s.Prepared)
	mf := s.mf
	if !mediaFileGuardable(mf) {
		t.Fatal("prepared GtkGstMediaFile not guardable")
	}
	s.Release()
	if len(retiring) != before || mf.File() != nil || mediaFileGuardable(mf) {
		t.Fatal("prepared file not closed at once")
	}
	waitRetired(t)

	// Still preparing: retired until prepared, then closed from an idle.
	s = newMediaStream(wav, true, false)
	mf = s.mf
	s.Release()
	if s.live() || len(retiring) != before+1 || mf.File() == nil {
		t.Fatalf("preparing file: retiring %d, file %v", len(retiring), mf.File())
	}
	s.Release() // idempotent
	pumpWithin(t, "retired file closed", 10*time.Second, func() bool { return len(retiring) == before })
	if mf.File() != nil {
		t.Fatal("retired file still open")
	}

	// Never prepares (nothing to play): closed after retireTimeout.
	retireTimeout = 20 * time.Millisecond
	empty := gtk.NewMediaFile()
	retireMediaFile(empty)
	if len(retiring) != before+1 {
		t.Fatal("unprepared file not retired")
	}
	if clearMediaFile(empty) {
		t.Fatal("a closed media file counted as guarded")
	}
	pumpWithin(t, "retire timeout", 5*time.Second, func() bool { return len(retiring) == before })

	// retireMax files retiring already: closed at once.
	retireMax = 0
	retireMediaFile(gtk.NewMediaFile())
	if len(retiring) != before {
		t.Fatal("retired beyond retireMax")
	}
	if _, off, _ := gstPlayDrains(); off != 0 {
		t.Fatalf("%d GstPlays finalized off the main thread", off)
	}
}

// TestMediaTeardownLookup: the GStreamer functions are found in the
// loaded GStreamer libraries when they are not global (GTK's media module
// loaded with G_MODULE_BIND_LOCAL, as on Debian); without them, or with an
// unknown GtkGstMediaFile layout, files are closed unguarded and that is
// logged once.
func TestMediaTeardownLookup(t *testing.T) {
	testUI(t)
	wav := writeWAV(t, mediaTempDir(t), "l.wav", time.Second)
	requireMediaBackend(t, wav)
	t.Cleanup(func() { resetGstLookup(lookupNormal, 0) })
	prepared := func() *mediaStream {
		s := newMediaStream(wav, true, false)
		pumpWithin(t, "prepared", 10*time.Second, s.Prepared)
		return s
	}

	// Normal: found globally (GTK 4.24 links GStreamer).
	resetGstLookup(lookupNormal, 0)
	s := prepared()
	if !mediaFileGuardable(s.mf) {
		t.Fatal("not guardable")
	}
	if path, logs := gstLookupState(); path != gstGlobal || logs != 0 {
		t.Fatalf("lookup %d logs %d", path, logs)
	}
	s.Release()

	// Not global: found through the libraries' handles, and guarded.
	resetGstLookup(lookupNoGlobal, 0)
	s = prepared()
	mf := s.mf
	before, _, _ := gstPlayDrains()
	if !mediaFileGuardable(mf) {
		t.Fatal("not guardable through the GStreamer libraries")
	}
	s.Release()
	if pending, _, _ := gstPlayDrains(); pending != before+1 {
		t.Fatal("release not guarded through the GStreamer libraries")
	}
	if path, logs := gstLookupState(); path != gstLibraries || logs != 0 {
		t.Fatalf("lookup %d logs %d", path, logs)
	}
	waitRetired(t)

	// Not found: closed unguarded, logged once (empty files: nothing to
	// race with).
	resetGstLookup(lookupNone, 0)
	for range 2 {
		if clearMediaFile(gtk.NewMediaFile()) {
			t.Fatal("guarded without the GStreamer functions")
		}
	}
	if path, logs := gstLookupState(); path != gstUnresolved || logs != 1 {
		t.Fatalf("lookup %d logs %d, want unresolved, logged once", path, logs)
	}

	// Unknown layout (instance size): not guardable, logged once.
	resetGstLookup(lookupNormal, 8)
	s = prepared()
	if mediaFileGuardable(s.mf) || mediaFileGuardable(s.mf) {
		t.Fatal("guardable with an unknown layout")
	}
	if _, logs := gstLookupState(); logs != 1 {
		t.Fatalf("logged %d times, want once", logs)
	}
	resetGstLookup(lookupNormal, 0) // released guarded
	s.Release()
}

// TestDroppedStreamReleased: a playing stream dropped without Release is
// released by its cleanup once it is collected: the media file stops, is
// closed through the guard (not disposed by GTK) and the stream no longer
// counts as live.
func TestDroppedStreamReleased(t *testing.T) {
	testUI(t)
	wav := writeWAV(t, mediaTempDir(t), "d.wav", 3*time.Second)
	requireMediaBackend(t, wav)
	released, guarded, live := streamsReleasedByCleanup.Load(), gstPlayGuarded(), liveStreams.Load()
	var mf *gtk.MediaFile // the file alone does not keep the stream alive
	func() {
		s := newMediaStream(wav, true, false)
		s.Play()
		pumpWithin(t, "playing", 10*time.Second, func() bool { return s.Prepared() && s.Playing() })
		mf = s.mf
	}()
	if liveStreams.Load() != live+1 {
		t.Fatalf("live streams %d, want %d", liveStreams.Load(), live+1)
	}
	mc := glibv2.MainContextDefault()
	for deadline := time.Now().Add(10 * time.Second); streamsReleasedByCleanup.Load() == released; {
		if time.Now().After(deadline) {
			t.Fatal("the dropped stream was never released (pinned?)")
		}
		runtime.GC()
		for mc.Iteration(false) {
		}
		time.Sleep(5 * time.Millisecond)
	}
	if mf.Playing() || mf.File() != nil {
		t.Fatalf("dropped stream's file still playing %v / open %v", mf.Playing(), mf.File() != nil)
	}
	if gstPlayGuarded() != guarded+1 {
		t.Fatal("the dropped stream's file was not closed through the guard")
	}
	if liveStreams.Load() != live {
		t.Fatalf("live streams %d, want %d", liveStreams.Load(), live)
	}
}
