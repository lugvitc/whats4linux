package voip

import (
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// voipTestDev is a fake microphone or speaker.
type voipTestDev struct {
	id     string
	mu     sync.Mutex
	closed bool
}

func (d *voipTestDev) ReadFrame() ([]float32, error) { return nil, io.EOF }
func (d *voipTestDev) WriteFrame([]float32) error    { return nil }
func (d *voipTestDev) Close() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	return nil
}
func (d *voipTestDev) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

// voipTestSeams records device opens and answers.
type voipTestSeams struct {
	mu        sync.Mutex
	mics      []*voipTestDev
	speakers  []*voipTestDev
	answerErr error
	answers   int
	openErr   error
}

func voipTestInstall(t *testing.T) *voipTestSeams {
	t.Helper()
	s := &voipTestSeams{}
	pMic, pSpk, pAns := openMicFn, openSpeakerFn, answerFn
	t.Cleanup(func() { openMicFn, openSpeakerFn, answerFn = pMic, pSpk, pAns })
	openMicFn = func(id string) (meowcaller.AudioSource, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.openErr != nil {
			return nil, s.openErr
		}
		d := &voipTestDev{id: id}
		s.mics = append(s.mics, d)
		return d, nil
	}
	openSpeakerFn = func(id string) (meowcaller.AudioSink, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		d := &voipTestDev{id: id}
		s.speakers = append(s.speakers, d)
		return d, nil
	}
	answerFn = func(*meowcaller.Call) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.answers++
		return s.answerErr
	}
	return s
}

func (s *voipTestSeams) opened() (mics, speakers []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.mics {
		mics = append(mics, d.id)
	}
	for _, d := range s.speakers {
		speakers = append(speakers, d.id)
	}
	return mics, speakers
}

// voipTestWait polls cond for up to 2 s.
func voipTestWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// voipTestRinging is a Manager with an incoming call ringing (a zero
// meowcaller.Call: only its identity and accessors are used).
func voipTestRinging(t *testing.T) (*Manager, *meowcaller.Call, *[]Info) {
	t.Helper()
	m := &Manager{}
	call := &meowcaller.Call{}
	m.call, m.direction = call, "incoming"
	var mu sync.Mutex
	infos := &[]Info{}
	m.SetOnChange(func(i Info) {
		mu.Lock()
		*infos = append(*infos, i)
		mu.Unlock()
	})
	return m, call, infos
}

func TestPickWhileRingingDoesNotOpenDevices(t *testing.T) {
	s := voipTestInstall(t)
	m, _, infos := voipTestRinging(t)
	if err := m.SetInput("mic-2"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetOutput("spk-2"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // a wrongly started rewire would run now
	if mics, spk := s.opened(); len(mics) != 0 || len(spk) != 0 {
		t.Fatalf("devices opened while ringing: mics %v speakers %v", mics, spk)
	}
	m.mu.Lock()
	in, out, mic, speaker := m.inputID, m.outputID, m.mic, m.speaker
	m.mu.Unlock()
	if in != "mic-2" || out != "spk-2" || mic != nil || speaker != nil {
		t.Fatalf("stored %q %q, mic %v speaker %v", in, out, mic, speaker)
	}
	// The picks are reported (the UI shows the selection).
	if n := len(*infos); n != 2 || (*infos)[1].InputID != "mic-2" || (*infos)[1].OutputID != "spk-2" {
		t.Fatalf("notifications %+v", *infos)
	}
	// Direct rewires before the audio started open nothing either.
	call := m.call
	if err := m.rewireMic(call); err != nil {
		t.Fatal(err)
	}
	if err := m.rewireSpeaker(call); err != nil {
		t.Fatal(err)
	}
	if mics, spk := s.opened(); len(mics) != 0 || len(spk) != 0 {
		t.Fatalf("rewire opened devices before answer: %v %v", mics, spk)
	}
}

func TestAnswerOpensPickedDevices(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	_ = m.SetInput("mic-2")
	_ = m.SetOutput("spk-2")
	if err := m.Answer(); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "audio", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mic != nil && m.speaker != nil
	})
	if mics, spk := s.opened(); !slices.Equal(mics, []string{"mic-2"}) || !slices.Equal(spk, []string{"spk-2"}) {
		t.Fatalf("opened mics %v speakers %v", mics, spk)
	}
	if m.media != call {
		t.Fatal("media not marked started")
	}

	// Once answered, a pick switches the device live; the old one closes.
	if err := m.SetInput("mic-3"); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "mic switch", func() bool {
		mics, _ := s.opened()
		return len(mics) == 2
	})
	voipTestWait(t, "old mic closed", func() bool { return s.mics[0].isClosed() })
	if err := m.SetOutput("spk-3"); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "speaker switch", func() bool {
		_, spk := s.opened()
		return len(spk) == 2
	})
	voipTestWait(t, "old speaker closed", func() bool { return s.speakers[0].isClosed() })
	mics, spk := s.opened()
	if mics[1] != "mic-3" || spk[1] != "spk-3" {
		t.Fatalf("switched to %v %v", mics, spk)
	}
}

func TestAnswerFailureOpensNothing(t *testing.T) {
	s := voipTestInstall(t)
	s.answerErr = errors.New("offer expired")
	m, _, _ := voipTestRinging(t)
	if err := m.Answer(); err == nil {
		t.Fatal("answer error swallowed")
	}
	time.Sleep(50 * time.Millisecond)
	if mics, spk := s.opened(); len(mics) != 0 || len(spk) != 0 || m.media != nil {
		t.Fatalf("devices opened after a failed answer: %v %v", mics, spk)
	}
	// Still ringing: a pick only stores.
	_ = m.SetInput("x")
	time.Sleep(20 * time.Millisecond)
	if mics, _ := s.opened(); len(mics) != 0 {
		t.Fatal("opened after a failed answer")
	}
}

func TestStartAudioForAnotherCall(t *testing.T) {
	s := voipTestInstall(t)
	m, _, _ := voipTestRinging(t)
	m.startAudio(&meowcaller.Call{}, false) // not the current call
	time.Sleep(50 * time.Millisecond)
	if mics, spk := s.opened(); len(mics) != 0 || len(spk) != 0 || m.media != nil {
		t.Fatalf("opened for a stale call: %v %v", mics, spk)
	}
}

func TestMicFailureOnPlaceHangsUpPath(t *testing.T) {
	s := voipTestInstall(t)
	s.openErr = errors.New("permission denied")
	m, call, _ := voipTestRinging(t)
	m.startAudio(call, false) // answer path: no hang up, logged
	time.Sleep(50 * time.Millisecond)
	if _, spk := s.opened(); len(spk) != 0 || m.mic != nil {
		t.Fatalf("speaker opened after the mic failed: %v", spk)
	}
}

func TestPickWithoutCall(t *testing.T) {
	s := voipTestInstall(t)
	m := &Manager{}
	var got []Info
	m.SetOnChange(func(i Info) { got = append(got, i) })
	if err := m.SetInput("a"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetOutput("b"); err != nil {
		t.Fatal(err)
	}
	if mics, spk := s.opened(); len(mics) != 0 || len(spk) != 0 {
		t.Fatal("opened without a call")
	}
	if len(got) != 2 || got[1].State != "idle" || got[1].InputID != "a" || got[1].OutputID != "b" {
		t.Fatalf("infos %+v", got)
	}
	if i := m.Info(); i.InputID != "a" || i.OutputID != "b" {
		t.Fatalf("info %+v", i)
	}
	var nilM *Manager
	if nilM.SetInput("x") == nil || nilM.SetOutput("x") == nil {
		t.Fatal("nil manager accepted a pick")
	}
	if _, err := nilM.current(); err == nil || nilM.Answer() == nil {
		t.Fatal("nil manager answered")
	}
}

func TestIdleClearsMedia(t *testing.T) {
	voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	m.media = call
	// A zero call is in phase idle, not ended: still "in a call".
	if err := m.ensureIdle(); err == nil {
		t.Fatal("ensureIdle accepted a live call")
	}
	m.call = nil
	if err := m.ensureIdle(); err != nil || m.media != nil {
		t.Fatalf("media %v err %v", m.media, err)
	}
}
