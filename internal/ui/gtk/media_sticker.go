package gtkui

import (
	"sync"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Sticker bubbles (MediaContent.tsx type "sticker"): a fixed 195 px square,
// contain-fit on a transparent bubble, auto-downloaded. Animated WebP
// stickers play while mapped for at most 3 loops (ruling R-M4-1; the
// file's own loop count when smaller), then rest on the first frame; a
// click replays. At most 4 stickers animate at once; the others show their
// first frame until a slot is free when they are mapped again. The frame
// clock tick is installed only while a sticker animates, so idle CPU
// returns to ~0.

const (
	stickerMaxLoops     = 3
	stickerMaxAnimating = 4
)

func init() { registerStickerPart() }

// registerStickerPart registers the sticker bubble part (init; tests call
// it after isolateExtensions).
func registerStickerPart() {
	registerBubblePart(BubblePartSpec{
		ID: "media.sticker", Slot: SlotContent, Kinds: []model.MessageKind{model.KindSticker},
		Caption: CaptionHidden, BubbleClass: "sticker", New: newStickerPart,
	})
}

// animBudget limits how many animations run at once (pure; main thread,
// locked for the race tests).
type animBudget struct {
	mu        sync.Mutex
	max, used int
}

func newAnimBudget(n int) *animBudget { return &animBudget{max: max(n, 0)} }

// acquire takes a slot; false when none is free.
func (b *animBudget) acquire() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= b.max {
		return false
	}
	b.used++
	return true
}

// release returns a slot (never below zero).
func (b *animBudget) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used > 0 {
		b.used--
	}
}

// inUse is the number of slots taken.
func (b *animBudget) inUse() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// stickerBudget is shared by every sticker of the process.
var stickerBudget = newAnimBudget(stickerMaxAnimating)

// stickerLoops is how many loops a sticker plays: the file's loop count
// when it is smaller than stickerMaxLoops (0 = infinite in the file).
func stickerLoops(fileLoops int) int {
	if fileLoops > 0 && fileLoops < stickerMaxLoops {
		return fileLoops
	}
	return stickerMaxLoops
}

// animPosition is the frame shown elapsed after the start of an
// animation with the given frame delays, playing loops times; done once
// every loop has played (the frame is then 0, the rest frame).
func animPosition(delays []time.Duration, elapsed time.Duration, loops int) (frame int, done bool) {
	var total time.Duration
	for _, d := range delays {
		total += max(d, 0)
	}
	if total <= 0 {
		return 0, true
	}
	elapsed = max(elapsed, 0)
	if loops > 0 && elapsed/total >= time.Duration(loops) {
		return 0, true
	}
	t := elapsed % total
	for i, d := range delays {
		if t < max(d, 0) {
			return i, false
		}
		t -= max(d, 0)
	}
	return len(delays) - 1, false // unreachable: t < total
}

// stickerPart animates the media part's full texture.
type stickerPart struct {
	*mediaPart
	tex     *cachedTexture // the animated texture (nil: still)
	delays  []time.Duration
	loops   int
	tickID  uint
	ticking bool
	start   int64 // frame-clock µs of the first tick (0: not yet)
	cur     int   // frame shown
	done    bool  // played its loops: rests on frame 0 until clicked
}

func newStickerPart(h *Host) BubblePart {
	s := &stickerPart{mediaPart: newMediaPart(h, model.KindSticker, fitContain, true)}
	s.root.AddCSSClass("media-sticker")
	s.pic.SetAlternativeText(i18n.T("Sticker"))
	s.onTexture = s.setTexture
	s.onUnbind = s.reset
	s.onActivateReady = s.replay
	s.root.ConnectMap(s.play)
	s.root.ConnectUnmap(s.pause)
	return s
}

// setTexture takes a newly shown full texture: animations start playing
// (when mapped and a slot is free).
func (s *stickerPart) setTexture(t *cachedTexture) {
	s.reset()
	if len(t.Frames) < 2 {
		return
	}
	s.tex = t
	s.delays = make([]time.Duration, len(t.Frames))
	for i, f := range t.Frames {
		s.delays[i] = f.Delay
	}
	s.loops = stickerLoops(t.Loops)
	s.play()
}

// reset stops the animation and forgets it.
func (s *stickerPart) reset() {
	s.pause()
	s.tex, s.delays, s.done = nil, nil, false
}

// play installs the tick callback when an unfinished animation is mapped
// and a budget slot is free.
func (s *stickerPart) play() {
	if s.tex == nil || s.done || s.ticking || !s.root.Mapped() || !stickerBudget.acquire() {
		return
	}
	s.start, s.cur = 0, 0
	s.ticking = true
	s.tickID = s.pic.AddTickCallback(s.tick)
}

// pause removes the tick callback and rests on frame 0.
func (s *stickerPart) pause() {
	if !s.ticking {
		return
	}
	s.pic.RemoveTickCallback(s.tickID)
	s.stopped()
}

// stopped releases the slot and shows the rest frame.
func (s *stickerPart) stopped() {
	s.ticking = false
	stickerBudget.release()
	if s.tex != nil && s.cur != 0 {
		s.cur = 0
		s.pic.SetPaintable(texPaintable(s.tex.Frames[0].Tex))
	}
}

func (s *stickerPart) tick(_ gtk.Widgetter, fc gdk.FrameClocker) bool {
	if s.tex == nil {
		s.stopped()
		return false
	}
	now := gdk.BaseFrameClock(fc).FrameTime()
	if s.start == 0 {
		s.start = now
	}
	frame, done := animPosition(s.delays, time.Duration(now-s.start)*time.Microsecond, s.loops)
	if done {
		s.done = true
		s.stopped()
		return false // removes the callback
	}
	if frame != s.cur {
		s.cur = frame
		s.pic.SetPaintable(texPaintable(s.tex.Frames[frame].Tex))
	}
	return true
}

// replay restarts a finished (or waiting) animation on click; false for a
// still sticker (the click opens the viewer).
func (s *stickerPart) replay() bool {
	if s.tex == nil {
		return false
	}
	s.pause()
	s.done = false
	s.play()
	return true
}

// animating reports whether the tick callback is installed (tests).
func (s *stickerPart) animating() bool { return s.ticking }
