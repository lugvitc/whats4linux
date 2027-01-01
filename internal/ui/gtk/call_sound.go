package gtkui

// Sound player (M6 T5; T8 uses it for message sounds): call ringtones are
// embedded CC0 phone recordings; message sounds are embedded or synthesised
// in pure Go. Sounds are written once to the user's cache directory and
// played through GtkMediaFile (GTK's GStreamer media backend, already needed
// for voice notes). Without a working media backend the display beeps once.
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
	soundRing soundKind = iota // incoming call ringtone (looped)
	soundRingSoft
	soundIncoming // a message arrived
	soundIncomingSoft
	soundOutgoing // a message was sent
	soundRingDoubleChime
	soundIncomingSingleChime
	soundIncomingConfirmation
	soundIncomingBong
	soundRingCustom
	soundIncomingCustom
	soundRingConfirmation
	soundRingBong
	soundWaiting // another call during a call (looped)
)

//go:embed sounds/*.ogg sounds/*.wav
var soundAssets embed.FS

// soundRate is the sample rate of the synthesised sounds (16-bit mono).
const soundRate = 22050

// soundFileName is the cache file of k ("" for an unknown kind).
func soundFileName(k soundKind) string {
	switch k {
	case soundRing:
		return "bigsoundbank-socotel-average.ogg"
	case soundRingSoft:
		return "bigsoundbank-socotel-quiet.ogg"
	case soundRingDoubleChime:
		return "bigsoundbank-socotel-low.ogg"
	case soundRingConfirmation:
		return "bigsoundbank-telephone-booth.ogg"
	case soundRingBong:
		return "bigsoundbank-socotel-loud.ogg"
	case soundIncoming:
		return "incoming.wav"
	case soundIncomingSoft:
		return "incoming-soft.wav"
	case soundOutgoing:
		return "outgoing.wav"
	case soundIncomingSingleChime:
		return "saturalabs-single-chime.wav"
	case soundIncomingConfirmation:
		return "kenney-confirmation.ogg"
	case soundIncomingBong:
		return "kenney-bong.ogg"
	case soundWaiting:
		return "waiting.wav"
	}
	return ""
}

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

// soundSegment is a stretch of a synthesised message sound: the sum of sines
// at freqs (Hz), or silence when freqs is empty. decay > 0 fades the
// amplitude exponentially (time constant decay seconds).
type soundSegment struct {
	ms    int
	freqs []float64
	decay float64
}

// soundSegments is k's score.
func soundSegments(k soundKind) []soundSegment {
	switch k {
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

// synthTone renders k as a 16-bit mono 22 050 Hz PCM WAV (nil when k is not a
// synthesised message sound). Deterministic: the same bytes on every call.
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

const soundPreviewDuration = 5 * time.Second

var soundPreviewAfter = callAfter

type soundPreviewStop struct {
	cancel func()
}

// soundPlayer is the process's sound state. Main thread only.
type soundPlayer struct {
	files     map[soundKind]string         // prepared files
	waiting   map[soundKind][]func(string) // callbacks while preparing ("" = failed)
	streams   map[soundKind]*mediaStream   // one per kind, restarted
	rests     map[soundKind]func()         // cancels the release of a stream that played out
	previews  map[soundKind]*soundPreviewStop
	failedLog bool // the preparation failure was logged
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

// start (re)starts k's stream from the beginning, looping or not; it
// beeps (once) and gives nil when the media backend cannot play. Main
// thread.
func (p *soundPlayer) start(k soundKind, path string, loop bool) *mediaStream {
	p.stopPreview(k)
	if path == "" {
		soundBeep()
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
		soundBeep()
		return nil
	}
	p.wake(k)
	beeped := false
	s.OnChange(func() {
		switch {
		case s.Error() != nil && !beeped:
			beeped = true
			resting := p.rests[k] != nil // nothing was to be heard
			p.drop(k, s)
			if !resting {
				soundBeep()
			}
		case !loop && s.Ended() && p.rests[k] == nil:
			if p.rests == nil {
				p.rests = map[soundKind]func(){}
			}
			p.rests[k] = callAfter(soundRest, func() { p.drop(k, s) })
		}
	})
	if s.live() {
		s.mf.SetLoop(loop)
		s.mf.Pause()
		if s.mf.IsPrepared() && s.mf.IsSeekable() {
			s.mf.Seek(0)
		}
	}
	s.Play()
	return s
}

// wake ends the rest of k's stream, if it rests.
func (p *soundPlayer) wake(k soundKind) {
	if cancel := p.rests[k]; cancel != nil {
		cancel()
		delete(p.rests, k)
	}
}

func (p *soundPlayer) stopPreview(k soundKind) {
	if timer := p.previews[k]; timer != nil {
		delete(p.previews, k)
		timer.cancel()
	}
}

func (p *soundPlayer) preview(k soundKind, path string) {
	s := p.start(k, path, false)
	if s == nil {
		return
	}
	p.limitPreview(k, s)
}

func (p *soundPlayer) limitPreview(k soundKind, s *mediaStream) {
	p.stopPreview(k)
	if p.previews == nil {
		p.previews = map[soundKind]*soundPreviewStop{}
	}
	timer := &soundPreviewStop{}
	p.previews[k] = timer
	timer.cancel = soundPreviewAfter(soundPreviewDuration, func() {
		if p.previews[k] != timer {
			return
		}
		delete(p.previews, k)
		p.drop(k, s)
	})
}

// drop releases k's stream s (if it is still k's).
func (p *soundPlayer) drop(k soundKind, s *mediaStream) {
	if p.streams[k] == s {
		p.stopPreview(k)
		delete(p.streams, k)
		p.wake(k)
	}
	s.Release()
}

// stopAll releases every stream (shutdown, logout).
func (p *soundPlayer) stopAll() {
	for k, s := range p.streams {
		p.drop(k, s)
	}
}

// playSound plays k once (restarting it if it still plays). The file is
// prepared off the main thread on first use. Main thread.
func playSound(h *Host, k soundKind) {
	if soundsMuted(h) {
		return
	}
	sounds.prepare(h, k, func(path string) { sounds.start(k, path, false) })
}

// playSoundFile plays an already-selected file once. Main thread.
func playSoundFile(h *Host, k soundKind, path string) {
	if soundsMuted(h) {
		return
	}
	sounds.start(k, path, false)
}

// playSoundPreview limits settings auditions; actual notifications remain uncapped.
func playSoundPreview(h *Host, k soundKind, path string) {
	if soundsMuted(h) {
		return
	}
	if path != "" {
		sounds.preview(k, path)
		return
	}
	sounds.prepare(h, k, func(path string) { sounds.preview(k, path) })
}

// loopSound plays k in a loop until stop is called (stop is idempotent
// and also cancels a start still waiting for the file). Main thread.
func loopSound(h *Host, k soundKind) (stop func()) {
	if soundsMuted(h) {
		return func() {}
	}
	stopped := false
	var s *mediaStream
	sounds.prepare(h, k, func(path string) {
		if !stopped {
			s = sounds.start(k, path, true)
		}
	})
	return func() {
		if stopped {
			return
		}
		stopped = true
		if s != nil {
			sounds.drop(k, s)
		}
	}
}

// loopSoundFile loops an already-selected file until stop is called. Main thread.
func loopSoundFile(h *Host, k soundKind, path string) (stop func()) {
	if soundsMuted(h) {
		return func() {}
	}
	s := sounds.start(k, path, true)
	stopped := false
	return func() {
		if stopped {
			return
		}
		stopped = true
		if s != nil {
			sounds.drop(k, s)
		}
	}
}
