package gtkui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// sampleTone is a short video with a sound track.
func sampleTone(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	path := filepath.Join(t.TempDir(), "tone.webm")
	out, err := exec.Command("ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "testsrc=size=64x48:rate=10:duration=20",
		"-f", "lavfi", "-i", "sine=440:duration=20",
		"-c:v", "libvpx", "-c:a", "libopus", path).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg cannot make the sample: %v %s", err, out)
	}
	requireMediaBackend(t, path)
	return path
}

func playing(t *testing.T, s *mediaStream) {
	t.Helper()
	s.Play()
	pumpWithin(t, "playing", 5*time.Second, func() bool { pos, _ := s.Position(); return s.Playing() && pos > 0 })
}

// A muted stream decodes no sound instead of muting it: the sound server
// would remember the mute for the whole app.
func TestMutedStreamHasNoSound(t *testing.T) {
	testUI(t)
	path := sampleTone(t)
	s := newMediaStream(path, true, false)
	defer s.Release()
	if !mediaFileGuardable(s.mf) {
		t.Skip("no GstPlay to reach")
	}
	expect := func(s *mediaStream, muted bool) {
		t.Helper()
		pumpWithin(t, "sound track", 5*time.Second, func() bool { return mediaFileSound(s.mf) == !muted })
		from, _ := s.Position()
		pumpWithin(t, "playing on", 5*time.Second, func() bool {
			pos, _ := s.Position()
			return s.Playing() && pos > from+200*time.Millisecond
		})
		if mediaFileSound(s.mf) == muted || s.mf.Muted() {
			t.Fatalf("muted %v: sound %v, muted for the system %v", muted, mediaFileSound(s.mf), s.mf.Muted())
		}
	}
	playing(t, s)
	expect(s, true)

	if err := s.Error(); err != nil {
		t.Fatal(err)
	}
}

// The status viewer keeps its Mute for the next video, and Unmute brings
// the sound back while a video plays.
func TestStatusViewerMute(t *testing.T) {
	testUI(t)
	path := sampleTone(t)
	h, _ := loneHost(newSidebarBackend())
	video := func(id string) model.Message {
		return storyVideo(id, &model.Media{State: model.MediaReady, LocalPath: path, Mime: "video/webm"})
	}
	v := openStoryViewer(h, storyGroup(video("v1"), video("v2")))
	defer v.close()
	v.mapped = true
	v.volume.Emit("clicked")
	pumpWithin(t, "muted", 5*time.Second, func() bool { return v.muted })
	sound := func(want bool) {
		t.Helper()
		pumpWithin(t, "video playing", 10*time.Second, func() bool {
			if v.video == nil {
				return false
			}
			pos, _ := v.video.Position()
			return v.video.Playing() && pos > 0 && mediaFileSound(v.video.mf) == want
		})
		if v.video.mf.Muted() {
			t.Fatal("muted for the system")
		}
	}
	v.sync()
	sound(false)
	first := v.video
	v.next()
	if v.video == first {
		t.Fatal("same video")
	}
	sound(false)

	// Unmuted while it plays: it goes on where it was.
	pumpWithin(t, "a second played", 10*time.Second, func() bool { pos, _ := v.video.Position(); return pos > time.Second })
	at, _ := v.video.Position()
	silent := v.video
	v.volume.Emit("clicked")
	if v.muted || silent.released || v.pic.Paintable() == nil {
		t.Fatalf("muted %v; the picture must stay until the new stream is ready", v.muted)
	}
	sound(true)
	if pos, _ := v.video.Position(); pos < at-300*time.Millisecond || pos > at+3*time.Second {
		t.Fatalf("goes on at %v, was at %v", pos, at)
	}
	if !silent.released || v.replaced != nil || !v.fullShown {
		t.Fatal("the replaced stream is still open")
	}

	// Pressed three times at once: the last one counts, nothing leaks.
	open := liveStreams.Load()
	for range 3 {
		v.volume.Emit("clicked")
	}
	sound(false)
	if n := liveStreams.Load(); n != open {
		t.Fatalf("%d streams open, was %d", n, open)
	}

	// Paused: stays paused. Closed before it is ready: everything goes.
	v.togglePause()
	v.volume.Emit("clicked")
	pumpWithin(t, "replaced", 5*time.Second, func() bool { return v.replaced == nil })
	pumpFor(100 * time.Millisecond)
	if v.video.Playing() {
		t.Fatal("plays although paused")
	}
	v.volume.Emit("clicked")
	v.close()
	pumpFor(50 * time.Millisecond)
	if n := liveStreams.Load(); n != open-1 {
		t.Fatalf("%d streams open after closing, want %d", n, open-1)
	}
}

// A voice status has no picture: muting it must not put one there.
func TestStatusViewerMuteVoice(t *testing.T) {
	testUI(t)
	path := filepath.Join(t.TempDir(), "voice.wav")
	if err := os.WriteFile(path, synthTone(soundRing), 0o600); err != nil {
		t.Fatal(err)
	}
	requireMediaBackend(t, path)
	h, _ := loneHost(newSidebarBackend())
	m := storyVideo("a", &model.Media{State: model.MediaReady, LocalPath: path, Mime: "audio/wav"})
	m.Kind = model.KindAudio
	v := openStoryViewer(h, storyGroup(m))
	defer v.close()
	v.mapped = true
	v.sync()
	pumpWithin(t, "voice playing", 10*time.Second, func() bool { return v.fullShown && v.video.Playing() })
	v.setMuted(true)
	pumpWithin(t, "muted", 10*time.Second, func() bool { return v.replaced == nil })
	if v.video == nil || mediaFileSound(v.video.mf) || v.pic.Paintable() != nil {
		t.Fatalf("video %v, picture %v", v.video, v.pic.Paintable())
	}
}

// A GIF status never has sound: the button keeps its stream.
func TestStatusViewerMuteGIF(t *testing.T) {
	testUI(t)
	made := stubStreams(t, nil)
	h, _ := loneHost(newSidebarBackend())
	gif := storyVideo("g", &model.Media{State: model.MediaReady, LocalPath: "/g.mp4", Mime: "video/mp4", GIF: true})
	v := openStoryViewer(h, storyGroup(gif))
	defer v.close()
	v.setMuted(true)
	v.setMuted(false)
	if len(*made) != 1 || v.video != (*made)[0] {
		t.Fatalf("%d streams", len(*made))
	}
	v.releaseVideo()
	v.setMuted(true) // no video
	if !v.muted {
		t.Fatal("not remembered")
	}
}

// A video that cannot be opened again keeps playing as it is.
func TestStatusViewerMuteError(t *testing.T) {
	testUI(t)
	stubStreams(t, nil)
	h, _ := loneHost(newSidebarBackend())
	v := openStoryViewer(h, storyGroup(storyVideo("v", &model.Media{State: model.MediaReady, LocalPath: "/v.mp4", Mime: "video/mp4"})))
	defer v.close()
	was := v.video
	stubStreams(t, errors.New("gone"))
	v.setMuted(true)
	if v.video != was || was.released || v.replaced != nil {
		t.Fatal("lost the video")
	}
}

// Without access to GStreamer's player, muting falls back to GTK's.
func TestMutedStreamFallback(t *testing.T) {
	testUI(t)
	path := sampleTone(t)
	resetGstLookup(lookupNone, 0)
	defer resetGstLookup(lookupNormal, 0)
	gif := newMediaStream(path, true, false)
	defer gif.Release()
	playing(t, gif)
	if !gif.mf.Muted() {
		t.Fatal("not muted")
	}
}

// A voice status has nothing but sound: muted, its clock still runs.
func TestMutedSoundOnlyPlays(t *testing.T) {
	testUI(t)
	path := filepath.Join(t.TempDir(), "voice.wav")
	if err := os.WriteFile(path, synthTone(soundRing), 0o600); err != nil {
		t.Fatal(err)
	}
	requireMediaBackend(t, path)
	s := newMediaStream(path, true, false)
	defer s.Release()
	if !mediaFileGuardable(s.mf) {
		t.Skip("no GstPlay to reach")
	}
	playing(t, s)
	if mediaFileSound(s.mf) || s.mf.Muted() {
		t.Fatalf("sound %v, muted for the system %v", mediaFileSound(s.mf), s.mf.Muted())
	}
}

// The lightbox player's own controls mute through the sound server, which
// remembers that for the app: the next sound must put it right.
func TestControlsMuteIsOurs(t *testing.T) {
	testUI(t)
	path := sampleTone(t)
	dir := t.TempDir()
	prev := appSound
	t.Cleanup(func() { appSound = prev })
	mark := filepath.Join(dir, "state")
	if err := os.WriteFile(mark, []byte(soundMemoryClean), 0o600); err != nil {
		t.Fatal(err)
	}
	appSound = soundMemory{file: func() (string, error) { return mark, nil }}
	v := newMediaStream(path, false, false)
	defer v.Release()
	playing(t, v)
	pumpFor(50 * time.Millisecond)
	if appSound.dirty {
		t.Fatal("nothing was touched yet")
	}
	v.mf.SetMuted(true)
	pumpFor(50 * time.Millisecond)
	if !appSound.dirty || appSound.volume <= 0 {
		t.Fatalf("mute not noticed: %+v", appSound)
	}
	pumpFor(300 * time.Millisecond)
	if !appSound.dirty || !v.mf.Muted() {
		t.Fatal("the muted video itself was unmuted")
	}
	next := newMediaStream(path, false, false)
	defer next.Release()
	playing(t, next)
	pumpWithin(t, "put right", 5*time.Second, func() bool { return !appSound.dirty })
	if !v.mf.Muted() {
		t.Fatal("the muted video itself was unmuted")
	}
	v.mf.SetVolume(0.1)
	pumpFor(50 * time.Millisecond)
	if !appSound.dirty {
		t.Fatal("volume change not noticed")
	}
}

type fakeServer struct {
	muted  bool
	volume float64
	sets   int
}

func (f *fakeServer) sound() serverSound {
	return serverSound{
		muted: func() bool { return f.muted },
		repair: func(v float64) {
			f.sets++
			f.muted = false
			if v > 0 {
				f.volume = v
			}
		},
	}
}

func memoryAt(path string) *soundMemory {
	return &soundMemory{file: func() (string, error) { return path, nil }}
}

// Earlier versions left the app muted in the sound server. The first sound
// that starts muted is unmuted, once: a mute the user sets later in the
// system's mixer is theirs.
func TestStuckMuteClearedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	f := &fakeServer{muted: true, volume: 0.4}
	m := memoryAt(path)
	m.playing(f.sound())
	if f.muted || f.sets != 1 || f.volume != 0.4 {
		t.Fatalf("stuck mute not cleared: %+v", f)
	}
	f.muted = true // the user, in the mixer
	m.playing(f.sound())
	memoryAt(path).playing(f.sound()) // the next start
	if !f.muted || f.sets != 1 {
		t.Fatalf("the user's own mute was undone: %+v", f)
	}
}

func TestStuckMuteNotNeeded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	f := &fakeServer{}
	m := memoryAt(path)
	m.ended()
	m.playing(f.sound())
	if _, err := os.Stat(path); err == nil {
		t.Fatal("decided before the sound was heard to the end")
	}
	f.muted = true // muted in the mixer while it plays: the user's
	m.playing(f.sound())
	if !f.muted || f.sets != 0 {
		t.Fatalf("the user's own mute was undone: %+v", f)
	}

	path = filepath.Join(t.TempDir(), "state")
	f = &fakeServer{}
	m = memoryAt(path)
	m.playing(f.sound())
	m.ended() // played through unmuted: nothing was stuck
	f.muted = true
	memoryAt(path).playing(f.sound())
	if !f.muted {
		t.Fatal("the user's own mute was undone after a good start")
	}
}

// Muted or turned down in a video's controls, then the app is closed: the
// next start puts mute and volume back.
func TestTouchedSoundSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	f := &fakeServer{volume: 0.4}
	m := memoryAt(path)
	m.touched(f.volume)
	f.muted, f.volume = true, 0.001
	m.touched(f.volume) // the slider moves on: the first volume counts
	m = memoryAt(path)
	m.playing(f.sound())
	if f.muted || f.volume != 0.4 || f.sets != 1 {
		t.Fatalf("not put right: %+v", f)
	}
	memoryAt(path).playing(f.sound())
	if f.sets != 1 {
		t.Fatal("put right twice")
	}
	// Only the volume, and nothing known about it before.
	m.touched(0)
	f.volume = 0.001
	m.playing(f.sound())
	if f.volume != 1 {
		t.Fatalf("volume %v", f.volume)
	}
}

func TestSoundMemoryNoCache(t *testing.T) {
	f := &fakeServer{muted: true}
	m := &soundMemory{file: func() (string, error) { return "", os.ErrPermission }}
	m.playing(f.sound())
	m.playing(f.sound())
	if f.sets != 0 {
		t.Fatal("without a place to remember it, the user's mute would be undone at every start")
	}
	m.touched(0.5) // but what we did in this run is put right
	m.playing(f.sound())
	if f.muted || f.volume != 0.5 {
		t.Fatalf("%+v", f)
	}
	for _, junk := range []string{"", "x", "-3", "7", "NaN", strings.Repeat("9", 5000)} {
		path := filepath.Join(t.TempDir(), "state")
		if err := os.WriteFile(path, []byte(junk), 0o600); err != nil {
			t.Fatal(err)
		}
		f := &fakeServer{volume: 0.3}
		m := memoryAt(path)
		m.playing(f.sound())
		if f.volume != 0.3 && f.volume != 1 {
			t.Fatalf("%.10q: volume %v", junk, f.volume)
		}
	}
	gone := memoryAt(filepath.Join(t.TempDir(), "missing", "state")) // cannot be written
	f = &fakeServer{muted: true}
	gone.playing(f.sound())
	if f.sets != 0 {
		t.Fatal("unmuted without being able to remember it")
	}
}
