package gtkui

// Muting media. Sound servers (WirePlumber, PulseAudio) remember the mute
// and volume of a stream for the whole application and give them to its
// next stream: a muted GIF with a sound track left the next voice message,
// ringtone and call silent. So media we mute never reaches the sound
// server, and what a video's own controls changed there is put right by
// the next sound. Calls have a name of their own (voip.callAudioName).

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
)

// silence opens the stream without sound, for good: GStreamer does not
// reliably change that while it plays. Sound that comes back needs a new
// stream (see storyViewer.setMuted).
func (s *mediaStream) silence() {
	s.silent = true
	if !mediaFileSilence(s.mf) {
		s.mf.SetMuted(true)
	}
}

// controlsUsed runs when GtkVideo's controls mute the stream or change its
// volume. Nothing else does.
func (s *mediaStream) controlsUsed() {
	if s.live() && !s.silent {
		s.touched = true
		appSound.touched(s.volume)
	}
}

// followSound runs on every change of the stream.
func (s *mediaStream) followSound() {
	if !s.live() || s.silent || s.touched || !s.mf.Playing() || s.mf.Timestamp() <= 0 || !s.mf.HasAudio() {
		return
	}
	mf := s.mf
	appSound.playing(serverSound{
		muted:  func() bool { return mediaFileServerMuted(mf) },
		repair: func(volume float64) { mediaFileServerRepair(mf, volume) },
	})
	if s.volume == 0 {
		s.volume = mediaFileServerVolume(mf)
	}
}

// serverSound is how the sound server plays a stream that should be heard.
type serverSound struct {
	muted  func() bool
	repair func(volume float64) // unmutes it; volume 0: stays as it is
}

const (
	// soundMemoryFile keeps, next to the app's sounds, what soundMemory
	// knows: soundMemoryClean, or the volume to go back to. No file: an
	// earlier version may have left the app muted.
	soundMemoryFile  = "server-state"
	soundMemoryClean = "clean"
	// soundMemoryMax is the loudest volume to go back to (mixers allow
	// 150 %, which is 3.4 as a factor).
	soundMemoryMax = 4
)

// soundMemory knows whether the sound server may remember a mute or volume
// that the app caused. The next sound then puts it right, once: any other
// mute is the user's own, from the system's mixer, and stays. Main thread.
type soundMemory struct {
	file   func() (string, error) // where it is kept; the directory exists
	loaded bool
	path   string  // "": nowhere to keep it
	dirty  bool    // the app may have changed something
	volume float64 // before that; 0: an earlier version's mute, volume unknown
	heard  bool    // a sound started unmuted, so nothing was left behind
}

func (m *soundMemory) load() {
	if m.loaded {
		return
	}
	m.loaded = true
	path, err := m.file()
	if err != nil {
		return
	}
	m.path = path
	data, err := os.ReadFile(path)
	if err != nil {
		m.dirty = os.IsNotExist(err)
		return
	}
	if v, err := strconv.ParseFloat(string(data), 64); err == nil && v > 0 && v <= soundMemoryMax {
		m.dirty, m.volume = true, v
	}
}

// save keeps the state for the next start, false when that fails.
func (m *soundMemory) save() bool {
	if m.path == "" {
		return false
	}
	state := soundMemoryClean
	if m.dirty {
		state = strconv.FormatFloat(m.volume, 'g', -1, 64)
	}
	if err := os.WriteFile(m.path, []byte(state), 0o600); err != nil {
		log.Printf("media: %v", err)
		return false
	}
	return true
}

// touched records that a video's controls changed mute or volume, which
// was volume before (0: unknown).
func (m *soundMemory) touched(volume float64) {
	m.load()
	if m.dirty && m.volume > 0 {
		return
	}
	if volume <= 0 || volume > soundMemoryMax {
		volume = 1
	}
	m.dirty, m.volume = true, volume
	m.save()
}

// playing is called while a stream plays that should be heard.
func (m *soundMemory) playing(st serverSound) {
	m.load()
	if !m.dirty {
		return
	}
	volume := m.volume
	if volume == 0 && !st.muted() {
		m.heard = true
		return
	}
	m.dirty, m.volume = false, 0
	saved := m.save()
	if volume == 0 && (m.heard || !saved) {
		return // muted later than it started, or it would be undone at every start: the user's
	}
	st.repair(volume)
	log.Print("media: put the app's mute and volume in the sound server right")
}

// ended is called when a stream closes.
func (m *soundMemory) ended() {
	if m.heard && m.dirty && m.volume == 0 {
		m.dirty = false
		m.save()
	}
}

var appSound = soundMemory{file: func() (string, error) {
	dir, err := soundCacheDir()
	return filepath.Join(dir, soundMemoryFile), err
}}
