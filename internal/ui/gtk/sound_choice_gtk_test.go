// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// soundTest is a player of its own with silent streams.
type soundTest struct {
	t       *testing.T
	h       *Host
	q       postQueue
	seams   *callTestSeams
	created []*mediaStream
	beeps   int
	dir     string // of the built-in sounds
}

func newSoundTest(t *testing.T) *soundTest {
	t.Helper()
	testUI(t)
	st := &soundTest{t: t, q: make(postQueue, 64), dir: mediaTempDir(t), seams: callTestInstall(t)}
	st.h = (&Context{Ctx: context.Background(), Post: st.q.post}).host()
	prevSounds, pPrep, pNew, pBeep := sounds, soundPrepare, soundNewStream, soundBeep
	t.Cleanup(func() {
		sounds.stopAll()
		sounds, soundPrepare, soundNewStream, soundBeep = prevSounds, pPrep, pNew, pBeep
	})
	sounds = &soundPlayer{files: map[soundKind]string{}, waiting: map[soundKind][]func(string){}, streams: map[soundKind]*mediaStream{}}
	soundPrepare = func(k soundKind) (string, error) { return soundFile(st.dir, k) }
	soundNewStream = func(path string, _, loop bool) *mediaStream {
		s := newMediaStream(path, true, loop) // muted: tests make no noise
		st.created = append(st.created, s)
		return s
	}
	soundBeep = func() { st.beeps++ }
	return st
}

// until runs the main loop and the posted calls until cond.
func (st *soundTest) until(what string, cond func() bool) {
	st.t.Helper()
	mc := glib.MainContextDefault()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			st.t.Fatalf("%s: %d streams, %d beeps", what, len(st.created), st.beeps)
		}
		select {
		case f := <-st.q:
			f()
		default:
			mc.Iteration(false)
		}
	}
}

// file is a file of the user's own.
func (st *soundTest) file(name string, data []byte) string {
	st.t.Helper()
	path := filepath.Join(st.t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		st.t.Fatal(err)
	}
	return path
}

// plays reports whether k's stream plays file, in a loop or not.
func (st *soundTest) plays(k soundKind, file string, loop bool) bool {
	s := sounds.streams[k]
	return s != nil && s.live() && filepath.Base(s.path) == file && s.mf.Loop() == loop && s.mf.IsPrepared() && s.Playing()
}

func TestOwnSoundGivesWayToOurs(t *testing.T) {
	st := newSoundTest(t)
	for _, broken := range []string{
		st.file("text.mp3", []byte("no sound at all, just text")),
		st.file("cut.wav", synthTone(soundRing)[:30]),
		filepath.Join(t.TempDir(), "gone.ogg"),
	} {
		name := filepath.Base(broken)
		stop := loopSound(st.h, soundRingCustom, broken)
		st.until(name+": a call does not ring", func() bool { return st.plays(soundRing, "ring.wav", true) })
		if sounds.streams[soundRingCustom] != nil {
			t.Errorf("%s: kept", name)
		}
		stop()
		if len(sounds.streams) != 0 {
			t.Fatalf("%s: rings on after the call", name)
		}
		playSound(st.h, soundIncomingCustom, broken)
		st.until(name+": a message is silent", func() bool { return st.plays(soundIncoming, "incoming.wav", false) })
		sounds.stopAll()
	}
	if st.beeps != 0 {
		t.Errorf("%d beeps", st.beeps)
	}

	// The call ends before the file turns out to be broken: nothing rings.
	stop := loopSound(st.h, soundRingCustom, st.file("text.mp3", []byte("text")))
	stop()
	for range 50 {
		glib.MainContextDefault().Iteration(false)
		time.Sleep(2 * time.Millisecond)
	}
	if len(sounds.streams) != 0 {
		t.Fatal("rings after the call")
	}

	// Our sound cannot be played either: one beep.
	soundNewStream = func(path string, _, loop bool) *mediaStream {
		s := newMediaStream(path, true, loop)
		s.forced = errors.New("no media backend")
		return s
	}
	stop = loopSound(st.h, soundRingCustom, "gone.ogg")
	st.until("no beep", func() bool { return st.beeps > 0 })
	if stop(); st.beeps != 1 || len(sounds.streams) != 0 {
		t.Errorf("%d beeps, %d streams", st.beeps, len(sounds.streams))
	}
}

// The cache is emptied while the app runs: the sounds are written again.
func TestSoundComesBackAfterTheCacheIsEmptied(t *testing.T) {
	st := newSoundTest(t)
	stop := loopSound(st.h, soundRing, "")
	st.until("first ring", func() bool { return st.plays(soundRing, "ring.wav", true) })
	stop()
	if err := os.Remove(filepath.Join(st.dir, "ring.wav")); err != nil {
		t.Fatal(err)
	}
	stop = loopSound(st.h, soundRing, "")
	st.until("the second call does not ring", func() bool { return st.plays(soundRing, "ring.wav", true) })
	stop()
	if st.beeps != 0 || len(sounds.streams) != 0 {
		t.Errorf("%d beeps, %d streams", st.beeps, len(sounds.streams))
	}
}

func TestPreviewLeavesTheRingAlone(t *testing.T) {
	st := newSoundTest(t)
	ours := st.file("mine.wav", synthTone(soundRing))
	failed := func() { t.Error("the preview failed") }

	// A call rings while a preview plays: the preview ends.
	previewSound(st.h, soundRingCustom, ours, failed)
	st.until("no preview", func() bool { return st.plays(soundPreview, "mine.wav", false) })
	stop := loopSound(st.h, soundRingCustom, ours)
	if sounds.streams[soundPreview] != nil || st.seams.pending(soundPreviewMax) != 0 {
		t.Fatal("the preview plays over the ring")
	}
	st.until("no ring", func() bool { return st.plays(soundRingCustom, "mine.wav", true) })

	// The same sound is previewed while it rings, to the end of the preview.
	previewSound(st.h, soundRingCustom, ours, failed)
	st.until("no second preview", func() bool { return st.plays(soundPreview, "mine.wav", false) })
	if st.seams.fire(soundPreviewMax) != 1 || sounds.streams[soundPreview] != nil {
		t.Error("the preview does not end")
	}
	if !st.plays(soundRingCustom, "mine.wav", true) {
		t.Fatal("the preview ended the ring")
	}
	stop()

	// One preview at a time; one that still waits for its file is dropped.
	prepare, later := soundPrepare, make(chan struct{})
	soundPrepare = func(k soundKind) (string, error) {
		if k == soundRingPhone {
			<-later
		}
		return prepare(k)
	}
	previewSound(st.h, soundRingPhone, "", failed)
	previewSound(st.h, soundIncomingBong, "", failed)
	st.until("no bong", func() bool { return sounds.streams[soundPreview] != nil })
	close(later)
	st.until("the files", func() bool { return len(sounds.files) == 2 })
	if s := sounds.streams[soundPreview]; filepath.Base(s.path) != "kenney-bong.ogg" || len(sounds.streams) != 1 {
		t.Errorf("plays %s, %d streams", s.path, len(sounds.streams))
	}
	sounds.stopPreview()
	sounds.stopPreview()
	if len(sounds.streams) != 0 {
		t.Error("the preview plays on")
	}
	for _, s := range st.created {
		if s.live() {
			t.Errorf("stream of %s left", s.path)
		}
	}

	// What cannot be played says so, without a beep or another sound.
	said := 0
	previewSound(st.h, soundRingCustom, st.file("text.mp3", []byte("text")), func() { said++ })
	st.until("nothing said", func() bool { return said > 0 })
	if said != 1 || st.beeps != 0 || len(sounds.streams) != 0 {
		t.Errorf("said %d times, %d beeps, %d streams", said, st.beeps, len(sounds.streams))
	}

	// Screenshot runs stay silent.
	n := len(st.created)
	previewSound(&Host{c: st.h.c, u: &ui{opts: Options{Screenshot: "x.png"}}}, soundRingCustom, ours, failed)
	if len(st.created) != n {
		t.Error("sound in a screenshot run")
	}
}

// A song as the message sound must not play to its end, nor over a call.
func TestOwnMessageSoundIsShort(t *testing.T) {
	st := newSoundTest(t)
	song := st.file("song.wav", synthTone(soundWaiting))
	for range 3 { // a burst
		playSound(st.h, soundIncomingCustom, song)
	}
	if st.seams.pending(soundMessageMax) != 1 || len(st.created) != 1 {
		t.Fatalf("%d limits, %d streams", st.seams.pending(soundMessageMax), len(st.created))
	}
	if st.seams.fire(soundMessageMax) != 1 || st.created[0].live() || len(sounds.streams) != 0 {
		t.Fatal("the song plays on")
	}
	playSound(st.h, soundIncomingCustom, song)
	stop := loopSound(st.h, soundWaiting, "")
	if sounds.streams[soundIncomingCustom] != nil || st.seams.pending(soundMessageMax) != 0 {
		t.Error("the song plays over the call")
	}
	st.until("no tone", func() bool { return st.plays(soundWaiting, "waiting.wav", true) })
	stop()
	playSound(st.h, soundIncoming, "")
	st.until("no chime", func() bool { return sounds.streams[soundIncoming] != nil })
	if st.seams.pending(soundMessageMax) != 0 {
		t.Error("our own chime has a limit")
	}
}

// The media backend plays each of our sounds.
func TestBuiltInSoundsPlay(t *testing.T) {
	st := newSoundTest(t)
	for k := soundRing; k < soundPreview; k++ {
		if _, own := soundInstead(k); own {
			continue
		}
		path, err := soundFile(st.dir, k)
		if err != nil {
			t.Fatal(err)
		}
		s := newMediaStream(path, true, false)
		st.until(filepath.Base(path), func() bool { return s.mf.IsPrepared() || s.Error() != nil })
		if s.Error() != nil || !s.mf.HasAudio() || s.mf.Duration() <= 0 {
			t.Errorf("%s: %v, %d µs", filepath.Base(path), s.Error(), s.mf.Duration())
		}
		s.Release()
	}
}

// soundRowsTest is Settings → Notifications with the seams of its sounds.
type soundRowsTest struct {
	b        *setTestBackend
	previews []string // file names, or the kind of a built-in sound's file
	fail     bool     // the next preview fails
	stopped  int
	choose   string // what the user chooses in the dialog
	dialogs  int
}

func newSoundRowsTest(t *testing.T) *soundRowsTest {
	t.Helper()
	setTestIsolate(t)
	customSoundTestDir(t)
	r := &soundRowsTest{b: newSetTestBackend()}
	pPreview, pChoose, pStopped := settingsSoundPreview, settingsSoundChooseFile, settingsSoundStopped
	t.Cleanup(func() {
		settingsSoundPreview, settingsSoundChooseFile, settingsSoundStopped = pPreview, pChoose, pStopped
	})
	settingsSoundPreview = func(_ *Host, k soundKind, path string, failed func()) {
		if path == "" {
			path = soundFileName(k)
		}
		r.previews = append(r.previews, filepath.Base(path))
		if r.fail {
			failed()
		}
	}
	settingsSoundChooseFile = func(_ *Host, done func(string)) {
		if r.dialogs++; r.choose != "closed" {
			done(r.choose)
		}
	}
	settingsSoundStopped = func() { r.stopped++ }
	return r
}

func (r *soundRowsTest) open(u *ui) bool {
	if !stepOpenSettings(u) {
		return false
	}
	setTestPage(u).Select("notifications")
	return true
}

// own gives the parts of row i (0: calls, 1: messages).
func (r *soundRowsTest) own(u *ui, i int) (name *gtk.Label, choose *gtk.Button) {
	body := setTestPage(u).body
	return setTestAs[*gtk.Label](setTestFind(body, "settings-sound-file")[i]), setTestAs[*gtk.Button](setTestFind(body, "settings-sound-choose")[i])
}

func TestSettingsSounds(t *testing.T) {
	r := newSoundRowsTest(t)
	runUISteps(t, r.b, Options{}, steps(
		stepLoaded,
		uiStep{"open", r.open},
		uiStep{"choose and listen", func(u *ui) bool {
			p := setTestPage(u)
			dds := setTestDropdowns(p)
			if len(dds) != 2 || dds[0].Selected() != 0 || dds[1].Selected() != 0 {
				failf("sound lists: %v", dds)
				return true
			}
			for i, n := range []int{len(model.CallRingtones), len(model.MessageSounds)} {
				if got := int(dds[i].Model().NItems()); got != n {
					failf("list %d has %d entries for %d sounds", i, got, n)
				}
			}
			dds[0].SetSelected(1)
			dds[1].SetSelected(2)
			if s := p.prefs.Current(); s.IncomingCallRingtone != model.SoundPresetPhone || s.IncomingMessageSound != model.SoundPresetSingleChime {
				failf("chose %q and %q", s.IncomingCallRingtone, s.IncomingMessageSound)
			}
			for _, b := range setTestFind(p.body, "settings-sound-preview") {
				setTestAs[*gtk.Button](b).Emit("clicked")
			}
			if !slices.Equal(r.previews, []string{"bigsoundbank-socotel-average.ogg", "saturalabs-single-chime.wav"}) {
				failf("previews %v", r.previews)
			}
			for i := range 2 {
				if _, choose := r.own(u, i); choose.Mapped() {
					failf("row %d offers a file for a built-in sound", i)
				}
			}
			return true
		}},
		uiStep{"saved", func(u *ui) bool {
			s := r.b.lastSave()
			return s.IncomingCallRingtone == model.SoundPresetPhone && s.IncomingMessageSound == model.SoundPresetSingleChime
		}},
		uiStep{"changed elsewhere, then left", func(u *ui) bool {
			p := setTestPage(u)
			s := p.prefs.Current()
			s.IncomingCallRingtone = model.SoundPresetPhoneBooth
			p.prefs.external(s)
			if got := setTestDropdowns(p)[0].Selected(); got != 5 {
				failf("list shows entry %d", got)
			}
			before := r.stopped
			p.Select("chats")
			if r.stopped == before {
				failf("a preview goes on after its page")
			}
			return true
		}},
	)...)
}

func TestSettingsOwnSound(t *testing.T) {
	r := newSoundRowsTest(t)
	r.choose = "closed"
	source := customSoundTestFile(t, "My ring.wav", synthTone(soundIncoming))
	custom := uint(len(model.CallRingtones) - 1)
	pick := func(u *ui, i uint) *model.Settings {
		p := setTestPage(u)
		setTestDropdowns(p)[0].SetSelected(i)
		s := p.prefs.Current()
		return &s
	}
	toast := func(u *ui) string { return u.toastLabel.Text() }
	runUISteps(t, r.b, Options{}, steps(
		stepLoaded,
		uiStep{"open", r.open},
		uiStep{"the dialog is closed", func(u *ui) bool {
			s := pick(u, custom)
			if r.dialogs != 1 || s.IncomingCallRingtone != model.SoundPresetClassic || setTestDropdowns(setTestPage(u))[0].Selected() != 0 {
				failf("%d dialogs, %q chosen", r.dialogs, s.IncomingCallRingtone)
			}
			r.choose = "" // a file that is not on this computer
			pick(u, custom)
			if toast(u) != "Choose a file on this computer" {
				failf("toast %q", toast(u))
			}
			r.choose = customSoundTestFile(t, "notes.txt", []byte("x"))
			pick(u, custom)
			return true
		}},
		uiStep{"refused", func(u *ui) bool {
			if _, choose := r.own(u, 0); !choose.Sensitive() {
				return false
			}
			if toast(u) != "Choose a WAV, OGG, Opus, MP3, FLAC, M4A or AAC file of up to 10 MB" || len(r.previews) != 0 {
				failf("toast %q, previews %v", toast(u), r.previews)
			}
			r.choose, r.fail = source, true
			pick(u, custom)
			return true
		}},
		uiStep{"stored, chosen and played", func(u *ui) bool {
			s := setTestPage(u).prefs.Current()
			name, choose := r.own(u, 0)
			if s.IncomingCallRingtone != model.SoundPresetCustom || !choose.Mapped() || r.b.lastSave().IncomingCallSoundFile == "" {
				return false
			}
			if got, err := os.ReadFile(customSoundPath(s.IncomingCallSoundFile)); err != nil || !slices.Equal(got, synthTone(soundIncoming)) {
				failf("stored %d bytes, %v", len(got), err)
			}
			if name.Text() != "My ring.wav" || !slices.Equal(r.previews, []string{"My ring.wav"}) || toast(u) != "Couldn't play this sound" {
				failf("name %q previews %v toast %q", name.Text(), r.previews, toast(u))
			}
			if _, other := r.own(u, 1); other.Mapped() {
				failf("the message sound shows the file of calls")
			}
			// Another sound and back: the file is still there, no dialog.
			dialogs := r.dialogs
			if s := pick(u, 0); s.IncomingCallRingtone != model.SoundPresetClassic || s.IncomingCallSoundFile == "" {
				failf("classic: %q %q", s.IncomingCallRingtone, s.IncomingCallSoundFile)
			}
			if s := pick(u, custom); s.IncomingCallRingtone != model.SoundPresetCustom || r.dialogs != dialogs {
				failf("back: %q, %d dialogs", s.IncomingCallRingtone, r.dialogs-dialogs)
			}
			// Another file; the folder cannot be written.
			misc.ConfigDir = source
			choose.Emit("clicked")
			if choose.Sensitive() {
				failf("a second file can be chosen meanwhile")
			}
			return true
		}},
		uiStep{"not stored", func(u *ui) bool {
			if _, choose := r.own(u, 0); !choose.Sensitive() {
				return false
			}
			if toast(u) != "Couldn't save this sound" {
				failf("toast %q", toast(u))
			}
			return true
		}},
	)...)
}
