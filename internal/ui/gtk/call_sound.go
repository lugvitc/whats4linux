package gtkui

// Sound player (M6 T5; T8 uses it for message sounds): the sounds are
// synthesised in pure Go or recordings in the program (sounds/NOTICE.md). They
// are written once to the user's cache directory and played through
// GtkMediaFile (GTK's GStreamer media backend, already needed for voice
// notes). Without a working media backend the display beeps once instead. A
// file of the user's own that cannot be played (it is gone, or is no sound)
// gives way to the built-in sound: a call has to ring.
// A message chime that played out keeps its stream for soundRest and is
// replayed by seeking to 0: in a burst of messages a fresh stream for each
// makes PipeWire and WirePlumber register and drop a client every second
// (37 ms of their CPU time a chime, 8 ms with one kept). After that nothing
// runs while nothing plays: a stream left open for good holds 18 threads
// and a place in the volume mixer. A ringtone is released when stopped.

import (
	"bytes"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// soundKind names one of the app's sounds.
type soundKind int

const (
	soundRing      soundKind = iota // incoming call ringtone (looped), synthesised
	soundRingPhone                  // recordings of a telephone
	soundRingPhoneQuiet
	soundRingPhoneLow
	soundRingPhoneLoud
	soundRingPhoneBooth
	soundRingCustom // the user's own file
	soundIncoming   // a message arrived, synthesised
	soundIncomingSoft
	soundIncomingSingleChime
	soundIncomingConfirmation
	soundIncomingBong
	soundIncomingCustom // the user's own file
	soundOutgoing       // a message was sent
	soundWaiting        // another call during a call (looped)
	soundPreview        // any of them, for somebody who chooses one in the settings
)

//go:embed sounds/*.ogg sounds/*.wav
var soundAssets embed.FS

// soundRate is the sample rate of the synthesised sounds (16-bit mono).
const soundRate = 22050

// soundFileName is the cache file of k ("" for an unknown kind).
func soundFileName(k soundKind) string {
	switch k {
	case soundRing:
		return "ring.wav"
	case soundRingPhone:
		return "bigsoundbank-socotel-average.ogg"
	case soundRingPhoneQuiet:
		return "bigsoundbank-socotel-quiet.ogg"
	case soundRingPhoneLow:
		return "bigsoundbank-socotel-low.ogg"
	case soundRingPhoneLoud:
		return "bigsoundbank-socotel-loud.ogg"
	case soundRingPhoneBooth:
		return "bigsoundbank-telephone-booth.ogg"
	case soundIncoming:
		return "incoming.wav"
	case soundIncomingSoft:
		return "incoming-soft.wav"
	case soundIncomingSingleChime:
		return "saturalabs-single-chime.wav"
	case soundIncomingConfirmation:
		return "kenney-confirmation.ogg"
	case soundIncomingBong:
		return "kenney-bong.ogg"
	case soundOutgoing:
		return "outgoing.wav"
	case soundWaiting:
		return "waiting.wav"
	}
	return ""
}

// soundData is the audio file of a built-in sound.
func soundData(k soundKind) ([]byte, error) {
	if data := synthTone(k); data != nil {
		return data, nil
	}
	name := soundFileName(k)
	if name == "" {
		return nil, fmt.Errorf("sound: unknown kind %d", k)
	}
	return soundAssets.ReadFile("sounds/" + name)
}

// soundSegment is a stretch of a synthesised sound: the sum of sines at freqs
// (Hz), or silence when freqs is empty. decay > 0 fades the amplitude
// exponentially (time constant decay seconds).
type soundSegment struct {
	ms    int
	freqs []float64
	decay float64
}

// soundSegments is k's score.
func soundSegments(k soundKind) []soundSegment {
	switch k {
	case soundRing: // North American ring: 440 + 480 Hz, two bursts per 2 s.
		dual := []float64{440, 480}
		return []soundSegment{{400, dual, 0}, {200, nil, 0}, {400, dual, 0}, {1000, nil, 0}}
	case soundIncoming: // two-note chime, 180 ms
		return []soundSegment{{80, []float64{880}, 0.08}, {100, []float64{1318.5}, 0.06}}
	case soundIncomingSoft: // lower two-note chime, 220 ms
		return []soundSegment{{100, []float64{659.25}, 0.12}, {120, []float64{784}, 0.1}}
	case soundOutgoing: // one short blip, 120 ms
		return []soundSegment{{120, []float64{660}, 0.05}}
	case soundWaiting: // call waiting tone: two short beeps every 4.4 s, over the voice of the current call
		beep := []float64{440}
		return []soundSegment{{160, beep, 0.1}, {100, nil, 0}, {160, beep, 0.1}, {4000, nil, 0}}
	}
	return nil
}

// soundFadeSamples is the linear fade at both ends of every synthesised tone
// (5 ms), so segments start and end at zero (no clicks).
const soundFadeSamples = soundRate * 5 / 1000

// synthTone renders k as a 16-bit mono 22 050 Hz PCM WAV (nil when k is not
// synthesised). Deterministic: the same bytes on every call.
func synthTone(k soundKind) []byte {
	segs := soundSegments(k)
	if segs == nil {
		return nil
	}
	n := 0
	for _, s := range segs {
		n += soundRate * s.ms / 1000
	}
	var buf bytes.Buffer
	buf.Grow(44 + 2*n)
	le := binary.LittleEndian
	w32 := func(v uint32) { _ = binary.Write(&buf, le, v) }
	w16 := func(v uint16) { _ = binary.Write(&buf, le, v) }
	buf.WriteString("RIFF")
	w32(uint32(36 + 2*n))
	buf.WriteString("WAVEfmt ")
	w32(16)            // fmt chunk size
	w16(1)             // PCM
	w16(1)             // mono
	w32(soundRate)     // sample rate
	w32(soundRate * 2) // byte rate
	w16(2)             // block align
	w16(16)            // bits per sample
	buf.WriteString("data")
	w32(uint32(2 * n))
	const amp = 0.32 * 32767
	for _, s := range segs {
		count := soundRate * s.ms / 1000
		for i := range count {
			v := 0.0
			if len(s.freqs) > 0 {
				t := float64(i) / soundRate
				for _, f := range s.freqs {
					v += math.Sin(2 * math.Pi * f * t)
				}
				v /= float64(len(s.freqs))
				env := min(1, float64(i)/soundFadeSamples, float64(count-1-i)/soundFadeSamples)
				if s.decay > 0 {
					env *= math.Exp(-t / s.decay)
				}
				v *= amp * env
			}
			w16(uint16(int16(math.Round(v))))
		}
	}
	return buf.Bytes()
}

// soundCacheDir is <user cache>/whats4linux/sounds, created 0700. A
// symlink (or non-directory) at either level is refused, so the files are
// never written somewhere an attacker chose.
func soundCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("sound cache: %w", err)
	}
	app := filepath.Join(base, "whats4linux")
	dir := filepath.Join(app, "sounds")
	for _, d := range []string{app, dir} {
		st, err := os.Lstat(d)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.Mkdir(d, 0o700); err != nil {
				return "", fmt.Errorf("sound cache: %w", err)
			}
		case err != nil:
			return "", fmt.Errorf("sound cache: %w", err)
		case !st.IsDir(): // a symlink's Lstat mode is not a directory
			return "", fmt.Errorf("sound cache: %s is not a plain directory", d)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("sound cache: %w", err)
	}
	return dir, nil
}

// soundFileMu serialises soundFile (concurrent callers would only race
// to write identical bytes, but one write is enough).
var soundFileMu sync.Mutex

// soundFile writes k's audio data into dir once and returns its path. The file
// is (re)written, 0600, through a temporary file and a rename, when it is
// missing or its size or mode differs; a symlinked dir or file is
// refused. Disk I/O: never on the main thread.
func soundFile(dir string, k soundKind) (string, error) {
	name := soundFileName(k)
	if name == "" {
		return "", fmt.Errorf("sound: unknown kind %d", k)
	}
	if dir == "" {
		return "", errors.New("sound: no directory")
	}
	soundFileMu.Lock()
	defer soundFileMu.Unlock()
	st, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("sound: %w", err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("sound: %s is not a plain directory", dir)
	}
	data, err := soundData(k)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	switch st, err := os.Lstat(path); {
	case err == nil && !st.Mode().IsRegular():
		return "", fmt.Errorf("sound: %s is not a regular file", path)
	case err == nil && st.Size() == int64(len(data)) && st.Mode().Perm() == 0o600:
		return path, nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", fmt.Errorf("sound: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return "", fmt.Errorf("sound: %w", err)
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("sound: %w", werr)
	}
	return path, nil
}

// soundRest is how long the stream of a chime that played out waits for the
// next one.
const soundRest = 30 * time.Second

// How long a sound plays at most: a preview in the settings, and a file of the
// user's own for a message, which may be a whole song.
const (
	soundPreviewMax = 5 * time.Second
	soundMessageMax = 10 * time.Second
)

// soundOpenMax is how long a file of the user's own may take to open. GStreamer
// waits for ever, without an error, for the first sound of a WAV file that has
// none.
const soundOpenMax = 3 * time.Second

// soundPlayer is the process's sound state. Main thread only.
type soundPlayer struct {
	files     map[soundKind]string         // prepared files
	waiting   map[soundKind][]func(string) // callbacks while preparing ("" = failed)
	streams   map[soundKind]*mediaStream   // one per kind, restarted
	rests     map[soundKind]func()         // cancels the release of a stream that played out
	limits    map[soundKind]func()         // cancels the end of a sound that is too long
	opens     map[soundKind]func()         // cancels the wait for a file to open
	loops     int                          // how many loopSound play (a call rings)
	previewed *soundRun                    // what the settings play (nil: nothing)
	failedLog bool                         // the preparation failure was logged
}

// soundRun is a sound that was asked for, until it is stopped.
type soundRun struct {
	stopped bool
	kind    soundKind
	s       *mediaStream
}

var sounds = &soundPlayer{
	files:   map[soundKind]string{},
	waiting: map[soundKind][]func(string){},
	streams: map[soundKind]*mediaStream{},
}

// Seams (tests replace them).
var (
	soundNewStream = newMediaStream
	soundBeep      = func() {
		if d := gdk.DisplayGetDefault(); d != nil {
			d.Beep()
		}
	}
	soundPrepare = func(k soundKind) (string, error) {
		dir, err := soundCacheDir()
		if err != nil {
			return "", err
		}
		return soundFile(dir, k)
	}
)

// soundsMuted reports whether h must stay silent (screenshot runs).
func soundsMuted(h *Host) bool {
	return h != nil && h.u != nil && h.u.opts.Screenshot != ""
}

// prepare runs then with k's file path once it exists (at once when it
// does; "" when it cannot be written). The file is written off the main
// thread. Main thread.
func (p *soundPlayer) prepare(h *Host, k soundKind, then func(path string)) {
	if path, ok := p.files[k]; ok {
		then(path)
		return
	}
	busy := len(p.waiting[k]) > 0
	p.waiting[k] = append(p.waiting[k], then)
	if busy {
		return
	}
	go func() {
		path, err := soundPrepare(k)
		hostPost(h)(func() {
			if err != nil {
				if !p.failedLog {
					p.failedLog = true
					log.Printf("sound: %v", err)
				}
				path = ""
			} else {
				p.files[k] = path
			}
			cbs := p.waiting[k]
			delete(p.waiting, k)
			for _, f := range cbs {
				f(path)
			}
		})
	}()
}

// start (re)starts k's stream from the beginning, looping or not, for limit at
// most (0: to its end). When nothing can be heard of it, now (the result is nil)
// or later, failed runs once. Main thread.
func (p *soundPlayer) start(k soundKind, path string, loop bool, limit time.Duration, failed func()) *mediaStream {
	if path == "" {
		failed()
		return nil
	}
	s := p.streams[k]
	if s != nil && s.path != path {
		p.drop(k, s)
		s = nil
	}
	if s == nil || !s.live() {
		s = soundNewStream(path, false, loop)
		p.streams[k] = s
	}
	if s.Error() != nil {
		p.drop(k, s)
		failed()
		return nil
	}
	p.wake(k)
	s.OnChange(func() {
		switch {
		// A picture or video with the name of a sound has no error, nor has a loop
		// that is too short to go on.
		case s.Error() != nil, s.Prepared() && !s.mf.HasAudio(), loop && s.Ended() && !s.loops():
			resting := p.rests[k] != nil // nothing was to be heard
			p.drop(k, s)                 // the last change we hear of
			if !resting {
				failed()
			}
		case !loop && s.Ended() && p.rests[k] == nil:
			p.after(&p.rests, k, soundRest, func() { p.drop(k, s) })
		}
	})
	if s.live() {
		s.loop = loop
		s.mf.Pause()
		if s.mf.IsPrepared() && s.mf.IsSeekable() {
			s.mf.Seek(0)
		}
	}
	s.Play()
	if limit > 0 {
		p.after(&p.limits, k, limit, func() { p.drop(k, s) })
	}
	if _, own := soundInstead(k); (own || k == soundPreview) && !s.Prepared() {
		p.after(&p.opens, k, soundOpenMax, func() {
			if !s.Prepared() {
				p.drop(k, s)
				failed()
			}
		})
	}
	return s
}

// after runs f for k's stream in d, unless it is woken or dropped before.
func (p *soundPlayer) after(timers *map[soundKind]func(), k soundKind, d time.Duration, f func()) {
	if *timers == nil {
		*timers = map[soundKind]func(){}
	}
	(*timers)[k] = callAfter(d, f)
}

// wake ends the rest of k's stream, if it rests, and the limits of what it
// played last.
func (p *soundPlayer) wake(k soundKind) {
	for _, timers := range []map[soundKind]func(){p.rests, p.limits, p.opens} {
		if cancel := timers[k]; cancel != nil {
			cancel()
			delete(timers, k)
		}
	}
}

// drop releases k's stream s (if it is still k's).
func (p *soundPlayer) drop(k soundKind, s *mediaStream) {
	if p.streams[k] == s {
		delete(p.streams, k)
		p.wake(k)
	}
	s.Release()
}

// stopAll releases every stream (shutdown, logout).
func (p *soundPlayer) stopAll() {
	p.stopPreview()
	for k, s := range p.streams {
		p.drop(k, s)
	}
}

// soundInstead is the built-in sound that plays when the user's own file of kind
// k cannot be.
func soundInstead(k soundKind) (soundKind, bool) {
	switch k {
	case soundRingCustom:
		return soundRing, true
	case soundIncomingCustom:
		return soundIncoming, true
	}
	return k, false
}

// builtIn lets begin play the file of the built-in sound k. When it cannot, the
// file is written once more, as the cache may have been emptied since; after
// that failed runs.
func (p *soundPlayer) builtIn(h *Host, k soundKind, begin func(path string, failed func()), failed func()) {
	p.prepare(h, k, func(path string) {
		begin(path, func() {
			if path == "" { // it could not be written
				failed()
				return
			}
			delete(p.files, k)
			p.prepare(h, k, func(path string) { begin(path, failed) })
		})
	})
}

// run plays r: the user's own file path, or the built-in sound k, whose file is
// prepared off the main thread on first use. A file that cannot be played gives
// way to the built-in sound, and that one to a beep.
func (p *soundPlayer) run(h *Host, r *soundRun, k soundKind, path string, loop bool) {
	instead, own := soundInstead(k)
	var limit time.Duration
	if k == soundIncomingCustom {
		limit = soundMessageMax
	}
	begin := func(path string, failed func()) {
		if r.stopped {
			return
		}
		if s := p.start(k, path, loop, limit, failed); s != nil {
			r.kind, r.s = k, s
		}
	}
	if own {
		begin(path, func() {
			if !r.stopped {
				p.run(h, r, instead, "", loop)
			}
		})
		return
	}
	p.builtIn(h, k, begin, soundBeep)
}

// playSound plays k, or path for a sound of the user's own, once (restarting it
// if it still plays). Main thread.
func playSound(h *Host, k soundKind, path string) {
	if soundsMuted(h) {
		return
	}
	if k == soundIncomingCustom && sounds.loops > 0 { // it may be long, and a call rings
		k, path = soundIncoming, ""
	}
	sounds.run(h, &soundRun{}, k, path, false)
}

// loopSound plays k, or path for a sound of the user's own, in a loop until stop
// is called (stop is idempotent and also cancels a start still waiting for the
// file). Main thread.
func loopSound(h *Host, k soundKind, path string) (stop func()) {
	if soundsMuted(h) {
		return func() {}
	}
	p := sounds
	// A call rings: nothing that may be long is to be heard over it.
	p.stopPreview()
	if s := p.streams[soundIncomingCustom]; s != nil {
		p.drop(soundIncomingCustom, s)
	}
	p.loops++
	r := &soundRun{}
	p.run(h, r, k, path, true)
	return func() {
		if r.stopped {
			return
		}
		r.stopped = true
		p.loops--
		if r.s != nil {
			p.drop(r.kind, r.s)
		}
	}
}

// previewSound plays k, or path for a sound of the user's own, in the settings:
// soundPreviewMax at most, and until the next preview. It has a stream of its
// own, so that it never ends what plays for a call or message. failed runs when
// it cannot be played. Main thread.
func previewSound(h *Host, k soundKind, path string, failed func()) {
	if soundsMuted(h) {
		return
	}
	p := sounds
	p.stopPreview()
	r := &soundRun{kind: soundPreview}
	p.previewed = r
	begin := func(path string, failed func()) {
		if !r.stopped {
			r.s = p.start(soundPreview, path, false, soundPreviewMax, failed)
		}
	}
	if path != "" {
		begin(path, failed)
		return
	}
	p.builtIn(h, k, begin, failed)
}

// soundLoops reports whether a loopSound plays: a call rings. Main thread.
func soundLoops() bool { return sounds.loops > 0 }

// stopPreview ends the sound that the settings play.
func (p *soundPlayer) stopPreview() {
	r := p.previewed
	if r == nil {
		return
	}
	p.previewed = nil
	r.stopped = true
	if r.s != nil {
		p.drop(soundPreview, r.s)
	}
}
