package gtkui

import (
	"log"
	"path/filepath"
	"time"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Emoji picker state (recents + skin tone), shared by the composer tray
// and the reaction picker of one Host.

const (
	// emojiStateKey is the Host.Ext key of the shared emojiStateHolder.
	emojiStateKey = "m3.emoji"
	// emojiStateFile is the file under the config dir holding emoji.State.
	emojiStateFile = "emoji_state.json"
	// emojiSaveDelay coalesces saves: picks within this window are written
	// once, when it ends.
	emojiSaveDelay = time.Second
)

// emojiStatePath is where h's emoji state is persisted ("" = memory only).
// Screenshot runs and lone component views (no full UI) never read or
// write the user's file, so they are reproducible. Tests replace it.
var emojiStatePath = func(h *Host) string {
	if h == nil || h.u == nil || h.u.opts.Screenshot != "" || misc.ConfigDir == "" {
		return ""
	}
	return filepath.Join(misc.ConfigDir, emojiStateFile)
}

// emojiStateHolder owns the emoji.State of one Host. Every method runs on
// the GTK main thread; the file is read once off the main thread
// (start) and written off it, at most once per emojiSaveDelay and newest
// state wins (latest). Picks made before the load finishes are replayed
// onto the loaded state.
type emojiStateHolder struct {
	path  string                      // "" = memory only
	post  func(func())                // runs f on the main thread
	after func(time.Duration, func()) // one-shot main-thread timer
	load  func(string) (emoji.State, error)
	save  func(string, emoji.State) error

	st        emoji.State
	started   bool
	loaded    bool
	pending   []func(emoji.State) emoji.State // edits made before the load finished
	version   uint64                          // bumped on every change
	saveArmed bool
	saver     latest
	listeners []func()

	flushedVersion uint64 // version known to be on disk (loaded or flushed)
	stopped        bool   // after a logout: no more writes (stop)
}

// registerEmojiStateHooks flushes unsaved recents and tone when the app
// shuts down (the delayed save would never run), and stops the holder at
// logout, before the next account's holder reads or writes the file.
func registerEmojiStateHooks() {
	registerStartup(emojiStateKey, func(h *Host) {
		w := h.Window()
		if w == nil {
			return
		}
		if app := w.Application(); app != nil {
			app.ConnectShutdown(func() { flushEmojiState(h) })
		}
	})
	registerEventHandler(model.EventLoggedOut, emojiStateKey, func(h *Host, _ model.Event) {
		if s, ok := h.Ext(emojiStateKey, nil).(*emojiStateHolder); ok {
			s.stop()
		}
	})
}

// flushEmojiState writes h's unsaved emoji state now (no holder: nothing).
func flushEmojiState(h *Host) {
	if s, ok := h.Ext(emojiStateKey, nil).(*emojiStateHolder); ok {
		s.flush()
	}
}

// newEmojiStateHolder returns a holder for path; post and after must not
// be nil. Call start to begin loading.
func newEmojiStateHolder(path string, post func(func()), after func(time.Duration, func())) *emojiStateHolder {
	return &emojiStateHolder{path: path, post: post, after: after, load: emoji.LoadState, save: emoji.SaveState}
}

// emojiState returns h's holder, creating it (and starting the load) on
// first use. A logout drops it with the other extension state.
func emojiState(h *Host) *emojiStateHolder {
	return hostExt(h, emojiStateKey, func() *emojiStateHolder {
		post := func(f func()) { f() }
		if c := h.Context(); c != nil && c.Post != nil {
			post = c.Post
		}
		s := newEmojiStateHolder(emojiStatePath(h), post, func(d time.Duration, f func()) { afterMain(d, f) })
		s.start()
		return s
	})
}

// start loads the saved state once, off the main thread. Memory-only
// holders are loaded at once. A missing or corrupt file gives the zero
// state (emoji.LoadState); an I/O error is logged and also gives it.
func (s *emojiStateHolder) start() {
	if s.started {
		return
	}
	s.started = true
	if s.path == "" {
		s.loaded = true
		return
	}
	path, load := s.path, s.load
	go func() {
		st, err := load(path)
		if err != nil {
			log.Printf("gtkui: emoji state: %v", err)
			st = emoji.State{}
		}
		s.post(func() { s.loadedState(st) })
	}()
}

// loadedState installs the loaded state and replays edits made before.
func (s *emojiStateHolder) loadedState(st emoji.State) {
	if s.loaded {
		return
	}
	s.loaded = true
	for _, f := range s.pending {
		st = f(st)
	}
	replayed := len(s.pending) > 0
	s.pending = nil
	s.st = st
	s.changed()
	if replayed {
		s.scheduleSave()
	} else {
		s.flushedVersion = s.version // what the file holds
	}
}

// State is the current state (Recents is shared: never mutate it).
func (s *emojiStateHolder) State() emoji.State { return s.st }

// Loaded reports whether the saved state has been read.
func (s *emojiStateHolder) Loaded() bool { return s.loaded }

// Version changes whenever the state does (trays relayout lazily).
func (s *emojiStateHolder) Version() uint64 { return s.version }

// Use records a pick (moves it to the front of the recents).
func (s *emojiStateHolder) Use(char string) {
	s.edit(func(st emoji.State) emoji.State { return st.Use(char) })
}

// SetTone changes the skin tone (invalid tones are ignored).
func (s *emojiStateHolder) SetTone(t emoji.Tone) {
	if !t.Valid() || t == s.st.Tone {
		return
	}
	s.edit(func(st emoji.State) emoji.State {
		st.Tone = t
		return st
	})
}

func (s *emojiStateHolder) edit(f func(emoji.State) emoji.State) {
	next := f(s.st)
	if !s.loaded {
		s.pending = append(s.pending, f)
	}
	if stateEqual(next, s.st) {
		return
	}
	s.st = next
	s.changed()
	if s.loaded {
		s.scheduleSave()
	}
}

// onChange registers f to run after every change (main thread).
func (s *emojiStateHolder) onChange(f func()) {
	if f != nil {
		s.listeners = append(s.listeners, f)
	}
}

func (s *emojiStateHolder) changed() {
	s.version++
	for _, f := range s.listeners {
		safeCall("emoji state listener", f)
	}
}

// scheduleSave writes the state emojiSaveDelay after the first unsaved
// change (one write for a burst of picks).
func (s *emojiStateHolder) scheduleSave() {
	if s.path == "" || s.saveArmed || s.stopped {
		return
	}
	s.saveArmed = true
	s.after(emojiSaveDelay, func() {
		s.saveArmed = false
		if s.stopped {
			return
		}
		st, path, save := s.st, s.path, s.save
		s.saver.run(func() {
			if err := save(path, st); err != nil {
				log.Printf("gtkui: save emoji state: %v", err)
			}
		})
	})
}

// flush writes unsaved changes now, on the calling (main) thread: at
// shutdown, when the delayed save would never run. Saves queued earlier
// are skipped and a running one is waited for, so nothing older lands
// after it.
func (s *emojiStateHolder) flush() {
	if s.path == "" || !s.loaded || s.stopped || s.version == s.flushedVersion {
		return
	}
	st, path, save, version := s.st, s.path, s.save, s.version
	s.saver.runNow(func() {
		if err := save(path, st); err != nil {
			log.Printf("gtkui: save emoji state: %v", err)
			return // still unsaved: a later flush (logout) tries again
		}
		s.flushedVersion = version
	})
}

// stop flushes and ends the holder's writes (logout: the next account's
// holder reads and writes the file after this returns).
func (s *emojiStateHolder) stop() {
	s.flush()
	s.stopped = true
	s.saver.runNow(func() {}) // wait for a save still running
}

// stateEqual reports whether a and b hold the same recents and tone.
func stateEqual(a, b emoji.State) bool {
	if a.Tone != b.Tone || len(a.Recents) != len(b.Recents) {
		return false
	}
	for i := range a.Recents {
		if a.Recents[i] != b.Recents[i] {
			return false
		}
	}
	return true
}
