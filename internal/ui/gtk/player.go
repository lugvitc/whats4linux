package gtkui

import (
	"log"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Media playback (M4 Task 4): GIFs, voice notes and audio files play
// through GtkMediaFile (GTK's GStreamer media backend). A stream exists
// only while something is (about to be) played and is released when its
// row is unbound; at most one audio/video plays at a time; GIFs stop after
// gifMaxLoops loops (ruling R-M4-1). Nothing ticks while nothing plays:
// the UI follows the stream's property notifications, coalesced to one
// idle callback.

const (
	gifMaxLoops   = 3 // React MAX_GIF_LOOPS
	gifMaxStreams = 3 // R-M4-1: GIF streams playing at once
)

// mediaStream wraps a GtkMediaFile for one file. Created only when
// playback is requested (or a GIF becomes visible), released
// (gtk_media_file_clear, notify handlers disconnected) on Unbind/unmap.
// Error() non-nil (no GTK media backend, missing codec, unreadable file)
// switches the owner to its "Open externally" fallback (GtkFileLauncher).
// Main thread only.
//
// A stream dropped without Release is still released: the stream holds a
// C reference to its media file, and a cleanup registered on the stream
// (runtime.AddCleanup) releases the file from the main loop once the
// stream is unreachable. Its notify handlers reach it only through a weak
// pointer, so gotk4's closure registry (kept by the media file) does not
// keep the stream alive, and the C reference keeps GTK from disposing the
// file (which would close its GstPlay unguarded, media_teardown.c) before
// the cleanup retires it.
type mediaStream struct {
	mf       *gtk.MediaFile
	sigs     []coreglib.SignalHandle
	cleanup  runtime.Cleanup // owned: releases a dropped stream's file
	owned    bool            // file holds our C reference, cleanup armed
	file     unsafe.Pointer  // mf's GObject (C memory)
	onChange func()
	queued   bool // an idle callback is pending
	loop     bool // starts again at its end (changed)
	speed    int  // the voice note's speed (audioSpeeds)
	released bool
	path     string
	forced   error   // tests: Error() reports this
	silent   bool    // opened without sound (silence)
	touched  bool    // GtkVideo's controls muted it or changed its volume
	volume   float64 // in the sound server before that, 0: not known yet

	// exclusive streams make sound: whenever one starts playing (our
	// button, GtkVideo's controls, a key) it claims playback, which
	// pauses the previous one.
	exclusive bool
}

// newPlayerStream creates streams (tests replace it).
var newPlayerStream = newMediaStream

// newMediaStream opens path (the file is probed asynchronously; "prepared"
// or "error" is notified later). muted is for good: see silence.
func newMediaStream(path string, muted, loop bool) *mediaStream {
	var mf *gtk.MediaFile
	if in := tagFreeStream(path); in != nil {
		mf = gtk.NewMediaFileForInputStream(in)
	} else {
		mf = gtk.NewMediaFileForFilename(path)
	}
	s := &mediaStream{path: path, mf: mf, loop: loop}
	if muted {
		s.silence()
	}
	ws := weak.Make(s)
	changed := func() {
		if s := ws.Value(); s != nil {
			s.changed()
		}
	}
	for _, prop := range []string{"timestamp", "duration", "playing", "ended", "prepared", "error", "seeking"} {
		s.sigs = append(s.sigs, s.mf.NotifyProperty(prop, changed))
	}
	for _, prop := range []string{"muted", "volume"} {
		s.sigs = append(s.sigs, s.mf.NotifyProperty(prop, func() {
			if s := ws.Value(); s != nil {
				s.controlsUsed()
			}
		}))
	}
	s.file = refMediaFile(s.mf)
	arg := droppedStream{file: s.file, sigs: slices.Clone(s.sigs)}
	s.cleanup = runtime.AddCleanup(s, releaseDroppedStream, arg)
	s.owned = true
	liveStreams.Add(1)
	return s
}

// liveStreams counts streams with an open media file (created by
// newMediaStream, not released yet); streamsReleasedByCleanup those
// released after being dropped without Release.
var liveStreams, streamsReleasedByCleanup atomic.Int32

// droppedStream is what releaseDroppedStream needs; it must not reference
// the stream (runtime.AddCleanup).
type droppedStream struct {
	file unsafe.Pointer // the media file (C memory), with our C reference
	sigs []coreglib.SignalHandle
}

// releaseDroppedStream releases the media file of a stream that became
// unreachable without Release (cleanup goroutine): from the main loop,
// its handlers are disconnected, it is paused and retired, then our C
// reference is dropped.
func releaseDroppedStream(d droppedStream) {
	coreglib.IdleAdd(func() {
		mf := mediaFileFromNative(d.file)
		for _, h := range d.sigs {
			mf.HandlerDisconnect(h)
		}
		mf.Pause()
		retireMediaFile(mf)
		unrefMediaFile(d.file)
		liveStreams.Add(-1)
		streamsReleasedByCleanup.Add(1)
	})
}

// shutdownMedia releases the streams of h's bound players and the stream
// that claimed playback (process-wide state that would outlive the UI),
// then logs the streams still open (UI shutdown; h may be nil).
func shutdownMedia(h *Host) {
	if h != nil {
		pp := playerPartsFor(h)
		for a := range pp.audio {
			if s := a.stream; s != nil {
				a.stream = nil
				s.Release()
			}
			a.keep.flush()
		}
		for v := range pp.video {
			v.stopAuto()
			v.stopGIF()
		}
	}
	if activeStream != nil {
		activeStream.Release()
	}
	sounds.stopAll()
	if n := liveStreams.Load(); n > 0 {
		log.Printf("media: %d media streams still open at shutdown", n)
	}
}

// changed coalesces property notifications to one idle callback.
func (s *mediaStream) changed() {
	if s.released || s.queued {
		return
	}
	s.queued = true
	coreglib.IdleAdd(func() {
		s.queued = false
		if s.released {
			return
		}
		// Not GTK's own loop: with GTK 4.24 and GStreamer 1.28 it stops, silent,
		// at the first end, and says nothing.
		if s.loop && s.mf.Ended() && s.loops() {
			s.mf.Seek(0)
			s.mf.Play()
		}
		if s.exclusive && activeStream != s && s.Playing() {
			claimPlayback(s)
		}
		s.followSound()
		if s.onChange != nil {
			s.onChange()
		}
	})
}

// OnChange sets the callback for notify::timestamp|duration|playing|
// ended|prepared|error (nil: none), run from an idle callback.
func (s *mediaStream) OnChange(f func()) {
	if s != nil {
		s.onChange = f
	}
}

// mediaLoopMin is the shortest sound or video that plays in a loop. The rounds
// of a shorter one would keep the processor busy.
const mediaLoopMin = 100 * time.Millisecond

// loops reports whether s, at its end, can start again.
func (s *mediaStream) loops() bool {
	return s.mf.IsSeekable() && max(s.mf.Duration(), s.mf.Timestamp()) >= mediaLoopMin.Microseconds()
}

func (s *mediaStream) live() bool { return s != nil && !s.released && s.mf != nil }

// Paintable is what a GtkPicture shows (the current video frame).
func (s *mediaStream) Paintable() gdk.Paintabler {
	if !s.live() {
		return nil
	}
	return s.mf
}

// Play starts playback (callers that make sound claim it first).
func (s *mediaStream) Play() {
	if s.live() && s.Error() == nil {
		s.mf.Play()
	}
}

// Pause pauses playback.
func (s *mediaStream) Pause() {
	if s.live() {
		s.mf.Pause()
	}
}

// Seek moves to fraction (clamped to 0..1) of the duration; nothing
// happens before the stream is prepared or when it cannot seek.
func (s *mediaStream) Seek(fraction float64) {
	if !s.live() || !s.mf.IsPrepared() || !s.mf.IsSeekable() {
		return
	}
	dur := s.mf.Duration()
	if dur <= 0 {
		return
	}
	s.mf.Seek(int64(clampFraction(fraction) * float64(dur)))
}

// Position is the playback position and the duration (0 = unknown).
func (s *mediaStream) Position() (pos, dur time.Duration) {
	if !s.live() {
		return 0, 0
	}
	return time.Duration(s.mf.Timestamp()) * time.Microsecond, time.Duration(s.mf.Duration()) * time.Microsecond
}

// CurrentFrame is a still of the frame shown now (nil: none yet).
func (s *mediaStream) CurrentFrame() gdk.Paintabler {
	if !s.live() {
		return nil
	}
	img := s.mf.CurrentImage()
	if img == nil || img.IntrinsicWidth() <= 0 || img.IntrinsicHeight() <= 0 {
		return nil
	}
	return img
}

// MediaStream is the GTK stream (GtkVideo; nil once released or for a
// test stream).
func (s *mediaStream) MediaStream() gtk.MediaStreamer {
	if !s.live() {
		return nil
	}
	return s.mf
}

// Playing reports whether the stream plays now.
func (s *mediaStream) Playing() bool { return s.live() && s.mf.Playing() }

// Seeking reports whether a Seek has not arrived yet.
func (s *mediaStream) Seeking() bool { return s.live() && s.mf.IsSeeking() }

// Ended reports whether playback reached the end.
func (s *mediaStream) Ended() bool { return s.live() && s.mf.Ended() }

// Prepared reports whether the stream knows its duration and can play.
func (s *mediaStream) Prepared() bool { return s.live() && s.mf.IsPrepared() }

// Error is the stream's error (nil while fine).
func (s *mediaStream) Error() error {
	if s == nil {
		return nil
	}
	if s.forced != nil {
		return s.forced
	}
	if !s.live() {
		return nil
	}
	return mediaStreamError(s.mf)
}

// Path is the file the stream plays.
func (s *mediaStream) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Release stops the stream and frees the file and the decoder pipeline
// (once GTK has prepared it: see retireMediaFile); later calls do nothing.
func (s *mediaStream) Release() {
	if s == nil || s.released {
		return
	}
	s.released = true
	s.onChange = nil
	if s.mf != nil {
		for _, h := range s.sigs {
			s.mf.HandlerDisconnect(h)
		}
		s.mf.Pause()
		appSound.ended()
		retireMediaFile(s.mf)
		if s.owned {
			s.owned = false
			s.cleanup.Stop()
			unrefMediaFile(s.file)
			liveStreams.Add(-1)
		}
		s.mf = nil
	}
	s.sigs = nil
	if activeStream == s {
		activeStream = nil
	}
}

// retireTimeout bounds how long a released stream that never prepares
// keeps its pipeline before it is closed anyway (tests shorten it), and
// retireMax how many such pipelines stay alive at once (scrolling fast
// through GIFs): beyond it a file is closed at once (GTK may then log one
// harmless critical).
var (
	retireTimeout = 10 * time.Second
	retireMax     = 8
)

// retiring holds the media files released before GTK finished preparing
// them, until they are closed (main thread). GTK's GStreamer media file
// unrefs its source element unconditionally when it is closed, and that
// element only exists once the pipeline has set up its source (before
// "prepared" or "error"): closing earlier logs "g_object_unref: assertion
// 'G_IS_OBJECT (object)' failed". Such a file stays paused, holding no
// handlers of ours, until it prepares or fails (or retireTimeout).
var retiring = map[*gtk.MediaFile]func(){}

// retireMediaFile closes mf now when it is prepared or failed (or
// retireMax files are retiring already), else as soon as it is (from an
// idle callback, never inside GTK's notify).
func retireMediaFile(mf *gtk.MediaFile) {
	if mf.IsPrepared() || mediaStreamError(mf) != nil || len(retiring) >= retireMax {
		clearMediaFile(mf)
		return
	}
	var sigs []coreglib.SignalHandle
	var timer coreglib.SourceHandle
	done := false
	finish := func() {
		if done {
			return
		}
		done = true
		if timer != 0 {
			coreglib.SourceRemove(timer)
		}
		for _, h := range sigs {
			mf.HandlerDisconnect(h)
		}
		delete(retiring, mf)
		clearMediaFile(mf)
	}
	later := func() { coreglib.IdleAdd(finish) }
	for _, prop := range []string{"prepared", "error"} {
		sigs = append(sigs, mf.NotifyProperty(prop, later))
	}
	timer = coreglib.TimeoutAdd(uint(retireTimeout/time.Millisecond), func() bool {
		timer = 0 // fired: removed by returning false
		finish()
		return false
	})
	retiring[mf] = finish
}

func init() { registerPlayerStartup() }

// registerPlayerStartup pauses the playing audio/video when the window
// hides (closed to the tray). Init; tests call it after isolateExtensions.
func registerPlayerStartup() {
	registerStartup("m4.player.hide-pause", func(h *Host) {
		w := h.Window()
		if w == nil {
			return
		}
		w.NotifyProperty("visible", func() {
			if !w.Visible() {
				pauseActivePlayback()
			}
		})
	})
}

// pauseActivePlayback pauses the stream that claimed playback, if any.
func pauseActivePlayback() {
	if activeStream != nil {
		activeStream.Pause()
	}
}

// activeStream is the stream that last claimed playback (main thread).
var activeStream *mediaStream

// claimPlayback makes s the playing audio/video: starting one pauses the
// previous one (WhatsApp).
func claimPlayback(s *mediaStream) {
	if activeStream != nil && activeStream != s {
		activeStream.Pause()
	}
	activeStream = s
}

// launchMediaFile opens msg's downloaded file (path) in the desktop's
// default application through Task 5's guard (checkAndLaunch): the file
// is sniffed off the main thread and anything but an inert file of its
// own type is saved to Downloads instead of being launched. Without a
// media service (path is then a bound LocalPath, not from FetchMedia)
// nothing is launched: "Couldn't open <name>".
func launchMediaFile(h *Host, chat model.Chat, msg model.Message, path string) {
	if path == "" {
		return
	}
	if !mediaDownloadsFor(h).Available() {
		// No media service: the path is a bound LocalPath, not a file
		// from FetchMedia; never launched (as openDocument).
		h.Toast(i18n.Tf("Couldn't open %s", mediaDisplayName(msg, "")))
		return
	}
	if chat.ID == "" {
		chat.ID = msg.ChatID
	}
	var md model.Media
	if msg.Media != nil {
		md = *msg.Media
	}
	md.LocalPath = path
	checkAndLaunch(h, chat, msg, md, func(error) {})
}

// Pure helpers (tested without a display).

// gifLoops counts the loops of a GIF: it plays max loops in total (the
// first play included), then rests.
type gifLoops struct{ max, done int }

func newGIFLoops(max int) gifLoops { return gifLoops{max: max} }

// Ended records the end of a loop; replay reports whether another loop
// plays.
func (g *gifLoops) Ended() (replay bool) {
	g.done++
	return g.done < g.max
}

// Reset starts the count again (a click replays).
func (g *gifLoops) Reset() { g.done = 0 }

// streamBudget limits how many GIF streams play at once (R-M4-1).
type streamBudget struct {
	mu        sync.Mutex
	max, used int
}

// Acquire takes a slot; false when none is free.
func (b *streamBudget) Acquire() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= b.max {
		return false
	}
	b.used++
	return true
}

// Release returns a slot (never below zero).
func (b *streamBudget) Release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used > 0 {
		b.used--
	}
}

// InUse is the number of slots taken.
func (b *streamBudget) InUse() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// gifBudget is shared by every GIF of the process.
var gifBudget = &streamBudget{max: gifMaxStreams}

// clampFraction clamps f to 0..1 (NaN → 0).
func clampFraction(f float64) float64 {
	if math.IsNaN(f) || f < 0 {
		return 0
	}
	return min(f, 1)
}

// seekFraction is the fraction of a seek bar width wide clicked at x.
func seekFraction(x, width float64) float64 {
	if width <= 0 || math.IsNaN(width) || math.IsInf(width, 0) {
		return 0
	}
	return clampFraction(x / width)
}

// playerLabel is the player's time: "0:03 / 0:07" while playing or paused
// mid-way, else the total ("0:07"); an unknown duration is "--:--".
func playerLabel(pos, dur time.Duration, playing bool) string {
	pos = max(pos, 0)
	mid := playing || pos > 0 && (dur <= 0 || pos < dur)
	if dur <= 0 {
		if mid {
			return view.FormatClock(pos) + " / --:--"
		}
		return "--:--"
	}
	if mid {
		return view.FormatClock(min(pos, dur)) + " / " + view.FormatClock(dur)
	}
	return view.FormatClock(dur)
}

// streamKeeper keeps a part's playback across an Unbind that is followed,
// in the same main-loop iteration, by a Bind of the same message (a
// receipt or reaction changed the message): the stream goes on playing.
// Anything parked and not taken back is dropped from an idle callback.
type streamKeeper[T any] struct {
	parked T
	has    bool
	key    string
	drop   func(T)
	later  func(func()) // schedules the drop check (glib idle)
}

func newStreamKeeper[T any](drop func(T)) *streamKeeper[T] {
	return &streamKeeper[T]{drop: drop, later: func(f func()) { coreglib.IdleAdd(f) }}
}

// park keeps v for key until the next idle (dropping what was parked).
func (k *streamKeeper[T]) park(key string, v T) {
	k.flush()
	k.parked, k.has, k.key = v, true, key
	k.later(k.flush)
}

// take returns the parked value when it belongs to key; anything else
// parked is dropped.
func (k *streamKeeper[T]) take(key string) (T, bool) {
	if k.has && k.key == key {
		v := k.parked
		var zero T
		k.parked, k.has, k.key = zero, false, ""
		return v, true
	}
	k.flush()
	var zero T
	return zero, false
}

// flush drops the parked value.
func (k *streamKeeper[T]) flush() {
	if !k.has {
		return
	}
	v := k.parked
	var zero T
	k.parked, k.has, k.key = zero, false, ""
	if k.drop != nil {
		k.drop(v)
	}
}

// Icons (React MediaContent.tsx play triangle; Material pause, mic and
// open-in-new).
var (
	iconPlay     = iconDef{24, "M8 5v14l11-7z"}
	iconPause    = iconDef{24, "M6 19h4V5H6v14zm8-14v14h4V5h-4z"}
	iconMic      = iconDef{24, "M12 14c1.66 0 2.99-1.34 2.99-3L15 5c0-1.66-1.34-3-3-3S9 3.34 9 5v6c0 1.66 1.34 3 3 3zm5.3-3c0 3-2.54 5.1-5.3 5.1S6.7 14 6.7 11H5c0 3.41 2.72 6.23 6 6.72V21h2v-3.28c3.28-.48 6-3.3 6-6.72h-1.7z"}
	iconOpenExtn = iconDef{24, "M19 19H5V5h7V3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14c1.1 0 2-.9 2-2v-7h-2v7zM14 3v2h3.59l-9.83 9.83 1.41 1.41L19 6.41V10h2V3h-7z"}
)

// newOpenExternallyButton is the fallback shown when the stream cannot
// play.
func newOpenExternallyButton(onClick func()) *gtk.Button {
	b := gtk.NewButton()
	box := gtk.NewBox(gtk.OrientationHorizontal, 6)
	box.Append(newIcon(iconOpenExtn, 16, "player-open-icon"))
	box.Append(gtk.NewLabel(i18n.T("Open externally")))
	b.SetChild(box)
	b.AddCSSClass("player-open")
	b.SetTooltipText(i18n.T("This media can't be played here"))
	b.SetVisible(false)
	b.ConnectClicked(onClick)
	return b
}

// setAccessibleLabel sets w's accessible label (screen readers).
func setAccessibleLabel(w interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, label string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(label)})
}

func setAccessibleDescription(w interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, desc string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(desc)})
}

// playerParts tracks a session's bound player parts (screenshot actions).
type playerParts struct {
	audio map[*audioPart]struct{}
	video map[*videoPart]struct{}
}

func playerPartsFor(h *Host) *playerParts {
	return hostExt(h, "m4.player.parts", func() *playerParts {
		return &playerParts{audio: map[*audioPart]struct{}{}, video: map[*videoPart]struct{}{}}
	})
}
