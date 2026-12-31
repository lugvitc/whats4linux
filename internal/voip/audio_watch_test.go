package voip

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// soundTestServer stands in for the sound server and its devices. IDs begin with
// "mic" or "spk"; "" opens the default, which is a device of its own here.
type soundTestServer struct {
	mu      sync.Mutex
	missing map[string]bool // cannot be opened
	mute    map[string]bool // can be opened, but nothing comes
	devs    []*soundTestDev
	onOpen  func(id string) // called without the lock
	infos   []Info
}

// soundTestDev has a callback every 20 ms until it is unplugged.
type soundTestDev struct {
	voipTestDev
	heartbeat
	mic  bool
	gone chan struct{}
	once sync.Once
}

func (d *soundTestDev) unplug() { d.once.Do(func() { close(d.gone) }) }

func (d *soundTestDev) run() {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for !d.isClosed() {
		select {
		case <-d.gone:
			return
		case <-tick.C:
			d.beat()
		}
	}
}

var errSoundTest = errors.New("no such device")

func (s *soundTestServer) open(id string, mic bool) (*soundTestDev, error) {
	s.mu.Lock()
	hook := s.onOpen
	s.mu.Unlock()
	kind := "spk"
	if mic {
		kind = "mic"
	}
	if hook != nil {
		hook(kind + id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.missing[kind+id] {
		return nil, errSoundTest
	}
	d := &soundTestDev{mic: mic, gone: make(chan struct{})}
	d.id = id
	s.devs = append(s.devs, d)
	if !s.mute[kind+id] {
		go d.run()
	}
	return d, nil
}

// set changes what happens to the next one that opens the device.
func (s *soundTestServer) set(where map[string]bool, id string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	where[id] = on
}

// inUse returns the device of a kind that is open.
func (s *soundTestServer) inUse(t *testing.T, mic bool) *soundTestDev {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *soundTestDev
	for _, d := range s.devs {
		if d.mic != mic || d.isClosed() {
			continue
		}
		if found != nil {
			t.Fatalf("both %q and %q are open", found.id, d.id)
		}
		found = d
	}
	return found
}

// ids of all devices of a kind that were ever opened.
func (s *soundTestServer) ids(mic bool) (ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devs {
		if d.mic == mic {
			ids = append(ids, d.id)
		}
	}
	return ids
}

func (s *soundTestServer) told() []Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.infos)
}

func (s *soundTestServer) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infos = nil
}

// soundTest runs f with a ringing call and the headset chosen, and time that
// only runs while everybody waits.
func soundTest(t *testing.T, f func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		voipTestInstall(t)
		s := &soundTestServer{missing: map[string]bool{}, mute: map[string]bool{}}
		openMicFn = func(id string) (meowcaller.AudioSource, error) {
			d, err := s.open(id, true)
			if err != nil {
				return nil, err
			}
			return d, nil
		}
		openSpeakerFn = func(id string) (meowcaller.AudioSink, error) {
			d, err := s.open(id, false)
			if err != nil {
				return nil, err
			}
			return d, nil
		}
		hangupFn = func(*meowcaller.Call) error { t.Error("hung up"); return nil }
		stats := callStatsFn
		defer func() { callStatsFn = stats }()
		callStatsFn = func(*meowcaller.Call) meowcaller.MediaStats { // connected
			return meowcaller.MediaStats{LastRelay: time.Now()}
		}
		m, call, _ := voipTestRinging(t)
		m.SetOnChange(func(i Info) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.infos = append(s.infos, i)
		})
		_ = m.SetInput("-usb")
		_ = m.SetOutput("-usb")
		f(t, s, m, call)
		m.endCall(call)
		time.Sleep(time.Minute) // nothing may start again
		if d := s.inUse(t, true); d != nil {
			t.Errorf("microphone %q is open after the call", d.id)
		}
		if d := s.inUse(t, false); d != nil {
			t.Errorf("speaker %q is open after the call", d.id)
		}
		if i := m.Info(); i.InputID != "-usb" || i.OutputID != "-usb" || i.InputLost || i.OutputLost || i.SpeakerError || i.MicError {
			t.Errorf("the next call would begin with %+v", i)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.inputLost || m.outputLost || m.micFailed || m.speakerFailed || m.audioOver != nil {
			t.Error("the state of the devices outlives the call")
		}
	})
}

// answer answers and lets the devices run for a while.
func (s *soundTestServer) answer(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	s.forget()
}

func soundTestState(i Info) [6]any {
	return [6]any{i.InputID, i.InputLost, i.MicError, i.OutputID, i.OutputLost, i.SpeakerError}
}

func soundTestWant(t *testing.T, m *Manager, what, in string, inLost, micErr bool, out string, outLost, spkErr bool) {
	t.Helper()
	want := [6]any{in, inLost, micErr, out, outLost, spkErr}
	if got := soundTestState(m.Info()); got != want {
		t.Errorf("%s: input, lost, error, output, lost, error are %v, want %v", what, got, want)
	}
}

func TestHeadsetIsUnplugged(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mic, speaker bool
		says         bool // the sound server reports it
		within       time.Duration
	}{
		{name: "speaker", speaker: true, within: 2 * time.Second},
		{name: "microphone", mic: true, within: 2 * time.Second},
		{name: "both", mic: true, speaker: true, within: 2 * time.Second},
		{name: "both, reported", mic: true, speaker: true, says: true, within: 800 * time.Millisecond},
	} {
		for _, muted := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
					s.answer(t, m)
					soundTestWant(t, m, "before", "-usb", false, false, "-usb", false, false)
					if err := m.SetMuted("", muted); err != nil {
						t.Fatal(err)
					}
					s.forget()
					mic, speaker := s.inUse(t, true), s.inUse(t, false)
					for d, dies := range map[*soundTestDev]bool{mic: tc.mic, speaker: tc.speaker} {
						if dies {
							d.unplug()
						}
					}
					if tc.says {
						time.Sleep(time.Millisecond) // after the last callback
						mic.stop()
						speaker.stop()
					}
					s.set(s.missing, "mic-usb", tc.mic)
					s.set(s.missing, "spk-usb", tc.speaker)
					time.Sleep(tc.within)
					shown := func(lost bool) string {
						if lost {
							return ""
						}
						return "-usb"
					}
					soundTestWant(t, m, "after", shown(tc.mic), tc.mic, false, shown(tc.speaker), tc.speaker, false)
					if n := len(s.told()); n != 1 {
						t.Errorf("the user is told %d times", n)
					}
					if mic.isClosed() != tc.mic || speaker.isClosed() != tc.speaker {
						t.Errorf("closed: microphone %v, speaker %v", mic.isClosed(), speaker.isClosed())
					}
					if d := s.inUse(t, true); d == nil || d.id != shown(tc.mic) || d.isMuted() != muted {
						t.Errorf("records %+v", d)
					}
					if d := s.inUse(t, false); d == nil || d.id != shown(tc.speaker) {
						t.Errorf("plays on %+v", d)
					}
					if m.player == nil || (m.player.State() == meowcaller.PlayerPaused) != muted {
						t.Error("the player does not know that we are muted")
					}

					// Plugged in again, it is used once the user picks it.
					s.set(s.missing, "mic-usb", false)
					s.set(s.missing, "spk-usb", false)
					time.Sleep(30 * time.Second)
					soundTestWant(t, m, "plugged in", shown(tc.mic), tc.mic, false, shown(tc.speaker), tc.speaker, false)
					_ = m.SetInput("-usb")
					_ = m.SetOutput("-usb")
					m.bg.Wait()
					soundTestWant(t, m, "picked again", "-usb", false, false, "-usb", false, false)
					if d := s.inUse(t, true); d == nil || d.isMuted() != muted {
						t.Errorf("records %+v", d)
					}
				})
			})
		}
	}
}

// Nothing else is there either; later something is plugged in.
func TestNoDeviceIsLeft(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		s.answer(t, m)
		s.inUse(t, true).unplug()
		s.inUse(t, false).unplug()
		all := []string{"mic-usb", "spk-usb", "mic", "spk"}
		for _, id := range all {
			s.set(s.missing, id, true)
		}
		time.Sleep(20 * time.Second)
		soundTestWant(t, m, "nothing works", "-usb", false, true, "-usb", false, true)
		if n := len(s.told()); n != 1 {
			t.Errorf("the user is told %d times", n)
		}
		if s.inUse(t, true) != nil || s.inUse(t, false) != nil {
			t.Error("still open")
		}
		if err := m.SetMuted("", true); err != nil {
			t.Fatal(err)
		}
		s.set(s.missing, "mic", false)
		s.set(s.missing, "spk", false)
		time.Sleep(6 * time.Second)
		soundTestWant(t, m, "the default is back", "", true, false, "", true, false)
		if !s.inUse(t, true).isMuted() {
			t.Error("the new microphone is not muted")
		}
	})
}

// The system's default stops, with and without a chosen device.
func TestDefaultDeviceStops(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		_ = m.SetInput("")
		_ = m.SetOutput("")
		s.answer(t, m)
		for range 3 {
			s.inUse(t, true).unplug()
			s.inUse(t, false).unplug()
			time.Sleep(3 * time.Second)
			soundTestWant(t, m, "opened again", "", false, false, "", false, false)
			if s.inUse(t, true) == nil || s.inUse(t, false) == nil {
				t.Fatal("no device")
			}
		}
		_ = m.SetInput("-usb")
		_ = m.SetOutput("-usb")
		m.bg.Wait()
	})
}

// A Bluetooth headset is gone for a moment when it changes its mode. If that
// happens over and over, the default is better.
func TestDeviceComesBack(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		s.answer(t, m)
		for _, want := range []struct {
			id     string
			pause  time.Duration
			reason string
		}{
			{"-usb", 15 * time.Second, "a second chance"},
			{"-usb", 3 * time.Second, "it ran for long"},
			{"", 3 * time.Second, "it stopped again soon"},
		} {
			s.inUse(t, false).unplug()
			time.Sleep(want.pause)
			soundTestWant(t, m, want.reason, "-usb", false, false, want.id, want.id == "", false)
		}
	})
}

// Devices that open but never run.
func TestDeviceNeverRuns(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		s.set(s.mute, "mic-usb", true)
		s.set(s.mute, "spk-usb", true)
		s.set(s.mute, "mic", true)
		s.set(s.mute, "spk", true)
		if err := m.Answer(""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		soundTestWant(t, m, "maybe it needs time", "-usb", false, false, "-usb", false, false)
		time.Sleep(3 * time.Second)
		soundTestWant(t, m, "the default instead", "", true, false, "", true, false)
		time.Sleep(4 * time.Second)
		soundTestWant(t, m, "it does not run either", "", false, true, "", false, true)
		if s.inUse(t, true) != nil || s.inUse(t, false) != nil {
			t.Error("open, although it gives nothing: the player waits for the microphone")
		}
		// Trying again and again must not look like success.
		s.forget()
		time.Sleep(30 * time.Second)
		if n := len(s.ids(true)); n < 5 {
			t.Errorf("tried %d microphones", n)
		}
		for _, i := range s.told() {
			if !i.MicError || !i.SpeakerError {
				t.Errorf("told %+v", i)
			}
		}
		s.set(s.mute, "mic-usb", false)
		s.set(s.mute, "spk", false)
		time.Sleep(20 * time.Second)
		soundTestWant(t, m, "the chosen one runs", "-usb", false, false, "", true, false)
	})
}

// The chosen devices are not there when the call starts.
func TestChosenDeviceIsMissing(t *testing.T) {
	for _, placed := range []bool{false, true} {
		soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
			s.set(s.missing, "mic-usb", true)
			s.set(s.missing, "spk-usb", true)
			m.startAudio(call, placed)
			time.Sleep(time.Second)
			soundTestWant(t, m, "at the start", "", true, false, "", true, false)
			if got := s.ids(false); !slices.Equal(got, []string{""}) {
				t.Errorf("opened %q", got)
			}
		})
	}
}

// Without any speaker an answered call goes on, and the user is told.
func TestAnsweredWithoutASpeaker(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		s.set(s.missing, "spk-usb", true)
		s.set(s.missing, "spk", true)
		s.answer(t, m)
		soundTestWant(t, m, "answered", "-usb", false, false, "-usb", false, true)
		s.set(s.missing, "spk-hdmi", false)
		_ = m.SetOutput("-hdmi")
		m.bg.Wait()
		time.Sleep(time.Second) // it has to run first
		soundTestWant(t, m, "picked another one", "-usb", false, false, "-hdmi", false, false)

		// One that is missing does not take away what works.
		s.set(s.missing, "spk-tv", true)
		_ = m.SetOutput("-tv")
		m.bg.Wait()
		soundTestWant(t, m, "picked a missing one", "-usb", false, false, "-tv", false, false)
		if d := s.inUse(t, false); d == nil || d.id != "-hdmi" {
			t.Errorf("plays on %+v", d)
		}
		_ = m.SetOutput("-usb")
		m.bg.Wait()
	})
}

// The call ends, or the user picks another device, while the default is opened.
func TestSwitchIsOvertaken(t *testing.T) {
	for _, mic := range []bool{true, false} {
		for _, ends := range []bool{true, false} {
			soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
				s.answer(t, m)
				s.inUse(t, mic).unplug()
				kind := "spk"
				if mic {
					kind = "mic"
				}
				s.set(s.missing, kind+"-usb", true)
				entered, gate := make(chan struct{}), make(chan struct{})
				var once sync.Once
				s.mu.Lock()
				s.onOpen = func(id string) {
					if id == kind {
						once.Do(func() { close(entered); <-gate })
					}
				}
				s.mu.Unlock()
				<-entered
				if ends {
					m.endCall(call)
				} else if mic {
					_ = m.SetInput("-desk")
				} else {
					_ = m.SetOutput("-desk")
				}
				s.forget()
				close(gate)
				m.bg.Wait()
				time.Sleep(10 * time.Second)
				d := s.inUse(t, mic)
				if ends {
					if d != nil || len(s.told()) != 0 {
						t.Errorf("after the call %+v is open, told %d times", d, len(s.told()))
					}
					return
				}
				if d == nil || d.id != "-desk" {
					t.Errorf("uses %+v", d)
				}
				shown := m.Info()
				if shown.InputLost || shown.OutputLost {
					t.Errorf("still lost: %+v", shown)
				}
				_ = m.SetInput("-usb")
				_ = m.SetOutput("-usb")
				m.bg.Wait()
			})
		}
	}
}

// Whoever found a device dead may be late: it was replaced, or the call is over.
func TestStaleVerdictsDoNothing(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		s.answer(t, m)
		old := &soundTestDev{}
		var w deviceWatch
		other := &meowcaller.Call{}
		for _, v := range []deviceVerdict{deviceDead, deviceUseless, deviceRetry} {
			for _, c := range []*meowcaller.Call{call, other} {
				if m.replaceMic(c, old, &w, v) || m.replaceSpeaker(c, old, &w, v) {
					t.Errorf("verdict %d changed something", v)
				}
			}
		}
		m.lookAtDevices(other, &w, &w)
		if old.isClosed() || len(s.ids(true)) != 1 || len(s.ids(false)) != 1 || len(s.told()) != 0 {
			t.Error("a device was replaced for nothing")
		}
	})
}

// soundTestHook is a device that does something when it is used.
type soundTestHook struct {
	voipTestDev
	onMute, onClose func()
}

func (d *soundTestHook) SetMuted(bool) {
	if d.onMute != nil {
		d.onMute()
	}
}

func (d *soundTestHook) Close() error {
	if d.onClose != nil && !d.isClosed() {
		d.onClose()
	}
	return d.voipTestDev.Close()
}

// The call ends just when the new device takes over.
func TestEndWhileDevicesTakeOver(t *testing.T) {
	voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	mic := &soundTestHook{onMute: func() { m.endCall(call) }}
	openMicFn = func(string) (meowcaller.AudioSource, error) { return mic, nil }
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	if err := m.rewireMic(call); err != nil {
		t.Fatal(err)
	}
	if !mic.isClosed() || m.mic != nil || m.player != nil {
		t.Error("the microphone is kept after the call")
	}

	m, call, infos := voipTestRinging(t)
	first := &soundTestHook{onClose: func() { m.endCall(call) }}
	second := &soundTestHook{}
	devs := []*soundTestHook{first, second}
	openSpeakerFn = func(string) (meowcaller.AudioSink, error) {
		d := devs[0]
		devs = devs[1:]
		return d, nil
	}
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	for range 2 {
		if err := m.rewireSpeaker(call); err != nil {
			t.Fatal(err)
		}
	}
	if !first.isClosed() || !second.isClosed() || m.speaker != nil {
		t.Error("a speaker is kept after the call")
	}
	if n := len(*infos); n == 0 || (*infos)[n-1].State != "idle" && (*infos)[n-1].State != "ended" {
		t.Errorf("told %+v after the call", *infos)
	}
}

// Opening takes long, and devices that cannot be looked at are left alone.
func TestSlowAndSimpleDevices(t *testing.T) {
	soundTest(t, func(t *testing.T, s *soundTestServer, m *Manager, call *meowcaller.Call) {
		s.onOpen = func(string) { time.Sleep(6 * time.Second) }
		if err := m.Answer(""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		if got := append(s.ids(true), s.ids(false)...); !slices.Equal(got, []string{"-usb", "-usb"}) {
			t.Errorf("opened %q", got)
		}
	})
	var w deviceWatch
	for range 100 {
		if v := w.look(&voipTestDev{}, false, false); v != deviceFine {
			t.Fatalf("verdict %d", v)
		}
	}
}

func TestReleaseDoesNotWaitForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, gate := time.Now(), make(chan struct{})
		release(func() { <-gate })
		if d := time.Since(start); d != deviceReleaseMax {
			t.Errorf("waited for %v", d)
		}
		close(gate)
		start = time.Now()
		release(func() { time.Sleep(time.Millisecond) })
		if d := time.Since(start); d != time.Millisecond {
			t.Errorf("waited for %v", d)
		}
	})
}

func TestHeartbeat(t *testing.T) {
	var h heartbeat
	h.stop()
	if n, stopped := h.pulse(); n != 0 || !stopped {
		t.Error(n, stopped)
	}
	h.beat() // it goes on: a sound server suspended it
	if n, stopped := h.pulse(); n != 1 || stopped {
		t.Error(n, stopped)
	}
}
