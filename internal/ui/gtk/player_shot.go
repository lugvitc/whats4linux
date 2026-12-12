package gtkui

import (
	"context"
	"errors"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Screenshot actions of the media player:
//
//	whats4linux --fake m4 --select <M4ChatID> --show audio-paused-mid --screenshot out.png
//	whats4linux --fake m4 --select <M4ChatID> --show gif-first-frame --screenshot out.png
//
// audio-paused-mid opens the first voice note on screen (paused), seeks to
// 50 % and waits for its "0:03 / 0:07" label; gif-first-frame puts the
// first GIF on screen at rest (its stream released) on its first frame
// (the thumbnail when it never played). Both also wait for the video
// thumbnails.

const playerShotTimeout = 8 * time.Second

func init() { registerPlayerShots() }

// registerPlayerShots registers the screenshot actions (init; tests call
// it after isolateExtensions).
func registerPlayerShots() {
	registerScreenshotAction("audio-paused-mid", func(h *Host, done func(error)) {
		var a *audioPart
		key := ""
		locate := locator(h, func(m model.Message) bool {
			return m.Kind == model.KindAudio && m.Media != nil && m.Media.Voice
		})
		waitPlayer(h, playerShotTimeout, func() (bool, error) {
			if a == nil || a.key != key {
				if a = firstVoicePart(h); a == nil {
					locate()
					return false, nil
				}
				key = a.key
				a.prepareAt(0.5)
			}
			if a.failed != "" {
				return true, errors.New("audio-paused-mid: the voice note cannot play here")
			}
			s := a.stream
			if s == nil || !s.Prepared() || a.pending >= 0 || s.Playing() {
				return false, nil
			}
			pos, _ := s.Position()
			return pos > 0 && playerPartsSettled(h), nil
		}, done)
	})
	registerScreenshotAction("gif-first-frame", func(h *Host, done func(error)) {
		var v *videoPart
		key := ""
		locate := locator(h, func(m model.Message) bool {
			return m.Kind == model.KindVideo && m.Media != nil && m.Media.GIF
		})
		waitPlayer(h, playerShotTimeout, func() (bool, error) {
			if v == nil || v.key != key {
				if v = firstGIFPart(h); v == nil {
					locate()
					return false, nil
				}
				key = v.key
			}
			if v.path == "" && v.failed == "" {
				return false, nil
			}
			if s := v.pb.stream; s != nil && v.restFrame == nil {
				if pos, _ := s.Position(); s.Error() == nil && pos <= gifFirstFrameWindow {
					return false, nil // let the first frame be captured
				}
			}
			if !v.pb.done || v.pb.stream != nil {
				v.restAtStart()
			}
			return v.pb.done && v.pb.stream == nil && playerPartsSettled(h), nil
		}, done)
	})
}

// locator returns a function that, on its first call, looks for the
// newest message of the open chat matching want (off the main thread) and
// scrolls the timeline to it; later calls do nothing.
func locator(h *Host, want func(model.Message) bool) func() {
	asked := false
	return func() {
		chat, ok := h.OpenChat()
		b := h.Backend()
		if asked || !ok || b == nil {
			return
		}
		asked = true
		post := hostPost(h)
		go func() {
			msgs, err := b.FetchMessages(context.Background(), chat.ID, 100, nil)
			if err != nil {
				return
			}
			for i := len(msgs) - 1; i >= 0; i-- {
				if want(msgs[i]) {
					id := msgs[i].ID
					post(func() { h.JumpToMessage(chat.ID, id, nil) })
					return
				}
			}
		}()
	}
}

// firstVoicePart is a mapped bound voice-note part.
func firstVoicePart(h *Host) *audioPart {
	for a := range playerPartsFor(h).audio {
		if a.root.Mapped() && a.media() != nil && a.media().Voice {
			return a
		}
	}
	return nil
}

// firstGIFPart is a mapped bound GIF part.
func firstGIFPart(h *Host) *videoPart {
	for v := range playerPartsFor(h).video {
		if v.gif && v.root.Mapped() {
			return v
		}
	}
	return nil
}

// playerPartsSettled reports whether every mapped video part shows its
// thumbnail (or knows it has none).
func playerPartsSettled(h *Host) bool {
	for v := range playerPartsFor(h).video {
		if v.root.Mapped() && !v.settled() {
			return false
		}
	}
	return mediaLoaderFor(h).Idle()
}

// waitPlayer polls cond every 50 ms until it reports ready twice in a row
// (or an error), at most timeout.
func waitPlayer(h *Host, timeout time.Duration, cond func() (bool, error), done func(error)) {
	deadline := time.Now().Add(timeout)
	streak := 0
	glib.TimeoutAdd(50, func() bool {
		ok, err := cond()
		if err != nil {
			done(err)
			return false
		}
		if ok {
			if streak++; streak >= 2 {
				done(nil)
				return false
			}
			return true
		}
		streak = 0
		if time.Now().After(deadline) {
			done(errors.New("player: not ready after " + timeout.String()))
			return false
		}
		return true
	})
}
