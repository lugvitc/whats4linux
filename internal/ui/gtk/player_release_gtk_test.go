// GTK display tests of closing GTK's GStreamer media files (see
// player_cgo.go): a stream released while GStreamer prepares or plays it
// must not log GLib criticals nor abort the process.

//go:build !race

package gtkui

import (
	"context"
	"os"
	"os/exec"
	"regexp"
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

// tail is the last n lines of s.
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// TestMediaFileReleaseStressChild is TestMediaFileReleaseIsSafe's child.
func TestMediaFileReleaseStressChild(t *testing.T) {
	if os.Getenv(releaseStressEnv) == "" {
		t.Skip("run by TestMediaFileReleaseIsSafe")
	}
	testUI(t)
	wav := writeWAV(t, t.TempDir(), "s.wav", time.Second)
	requireMediaBackend(t, wav)
	mc := glibv2.MainContextDefault()
	guarded := 0
	for i := range releaseStressRounds {
		s := newMediaStream(wav, true, i%2 == 0)
		switch i % 3 {
		case 0: // released while GStreamer prepares it
			s.Play()
		case 1: // released while playing (position ticks)
			s.Play()
			pumpWithin(t, "prepared", 10*time.Second, func() bool { return s.Prepared() || s.Error() != nil })
			if mediaFileGuardable(s.mf) {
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
	if guarded == 0 {
		t.Fatal("no GstPlay could be guarded: GTK's media file layout changed? (player_cgo.go)")
	}
}

// TestRetireMediaFile: a prepared file is closed at once; one still
// preparing is kept (paused, no handlers of ours) until it is prepared;
// one that never prepares is closed after retireTimeout.
func TestRetireMediaFile(t *testing.T) {
	testUI(t)
	wav := writeWAV(t, t.TempDir(), "r.wav", time.Second)
	requireMediaBackend(t, wav)
	prevTimeout := retireTimeout
	t.Cleanup(func() { retireTimeout = prevTimeout })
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
	if _, off, _ := gstPlayDrains(); off != 0 {
		t.Fatalf("%d GstPlays finalized off the main thread", off)
	}
}
