package voip

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// voipTestDev is a fake microphone or speaker.
type voipTestDev struct {
	id     string
	mu     sync.Mutex
	closed bool
	muted  bool
}

func (d *voipTestDev) ReadFrame() ([]float32, error) { return nil, io.EOF }
func (d *voipTestDev) WriteFrame([]float32) error    { return nil }
func (d *voipTestDev) Close() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	return nil
}
func (d *voipTestDev) SetMuted(muted bool) {
	d.mu.Lock()
	d.muted = muted
	d.mu.Unlock()
}
func (d *voipTestDev) isMuted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.muted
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
	cameras   []*voipTestCamera
	sent      [][]byte
	sentDur   []time.Duration
	answerErr error
	answers   int
	openErr   error
	cameraErr error
	enableErr error
	sendErr   error
	sending   bool
	enables   int
	disables  int
}

type voipTestCamera struct {
	frames chan []byte
	once   sync.Once
	closed atomic.Bool
	mu     sync.Mutex
	err    error
}

func (c *voipTestCamera) Frames() <-chan []byte { return c.frames }
func (c *voipTestCamera) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
func (c *voipTestCamera) Close() error {
	c.closed.Store(true)
	c.once.Do(func() { close(c.frames) })
	return nil
}
func (c *voipTestCamera) isClosed() bool { return c.closed.Load() }
func (c *voipTestCamera) push(au []byte) {
	select {
	case c.frames <- au:
	default:
	}
}
func (c *voipTestCamera) fail(err error) {
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
	c.once.Do(func() { close(c.frames) })
}

func voipTestInstall(t *testing.T) *voipTestSeams {
	t.Helper()
	s := &voipTestSeams{}
	pMic, pSpk, pAns := openMicFn, openSpeakerFn, answerFn
	pCam, pEnable, pDisable, pSend, pSending := openCameraFn, enableVideoFn, disableVideoFn, sendVideoFn, callSendingFn
	t.Cleanup(func() {
		openMicFn, openSpeakerFn, answerFn = pMic, pSpk, pAns
		openCameraFn, enableVideoFn, disableVideoFn, sendVideoFn, callSendingFn = pCam, pEnable, pDisable, pSend, pSending
	})
	openCameraFn = func() (cameraCapture, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.cameraErr != nil {
			return nil, s.cameraErr
		}
		cam := &voipTestCamera{frames: make(chan []byte, 4)}
		s.cameras = append(s.cameras, cam)
		return cam, nil
	}
	callSendingFn = func(*meowcaller.Call) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.sending
	}
	enableVideoFn = func(*meowcaller.Call) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.enableErr != nil {
			return s.enableErr
		}
		s.enables++
		s.sending = true
		return nil
	}
	disableVideoFn = func(*meowcaller.Call) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.disables++
		s.sending = false
		return nil
	}
	sendVideoFn = func(_ *meowcaller.Call, au []byte, d time.Duration) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.sendErr != nil {
			return s.sendErr
		}
		s.sent = append(s.sent, append([]byte(nil), au...))
		s.sentDur = append(s.sentDur, d)
		return nil
	}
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

func TestMicFailureOnAnswerStillOpensSpeaker(t *testing.T) {
	s := voipTestInstall(t)
	s.openErr = errors.New("permission denied")
	m, call, _ := voipTestRinging(t)
	m.startAudio(call, false) // answer path: no hang up, logged
	voipTestWait(t, "speaker despite mic failure", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.speaker != nil
	})
	m.mu.Lock()
	mic, speaker := m.mic, m.speaker
	m.mu.Unlock()
	if mic != nil {
		t.Fatalf("microphone opened despite failure: %v", mic)
	}
	if _, spk := s.opened(); len(spk) != 1 {
		t.Fatalf("speakers opened %v, want 1", spk)
	}
	// Picking a working input later recovers capture and keeps the speaker.
	s.mu.Lock()
	s.openErr = nil
	s.mu.Unlock()
	if err := m.SetInput("mic-2"); err != nil {
		t.Fatal(err)
	}
	m.bg.Wait()
	voipTestWait(t, "microphone after pick", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mic != nil
	})
	m.mu.Lock()
	if m.speaker != speaker {
		t.Fatal("speaker changed while recovering the microphone")
	}
	m.mu.Unlock()
	m.endCall(call)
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

// voipTestAnswered is a Manager whose incoming call was answered and whose
// first microphone and speaker are open.
func voipTestAnswered(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call) {
	t.Helper()
	m, call, _ := voipTestRinging(t)
	if err := m.Answer(); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "audio", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mic != nil && m.speaker != nil
	})
	return m, call
}

// open lists the devices not closed yet.
func (s *voipTestSeams) open(mics bool) []*voipTestDev {
	s.mu.Lock()
	devs := slices.Clone(s.speakers)
	if mics {
		devs = slices.Clone(s.mics)
	}
	s.mu.Unlock()
	var out []*voipTestDev
	for _, d := range devs {
		if !d.isClosed() {
			out = append(out, d)
		}
	}
	return out
}

func TestPicksBeforeAnswerOpenOnce(t *testing.T) {
	s := voipTestInstall(t)
	m, _, _ := voipTestRinging(t)
	// The UI sends the picks made while ringing just before Answer.
	_ = m.SetInput("mic-a")
	_ = m.SetOutput("spk-a")
	_ = m.SetInput("mic-b") // changed mind
	if err := m.Answer(); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "audio", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mic != nil && m.speaker != nil
	})
	time.Sleep(50 * time.Millisecond) // a late second open would show now
	mics, spk := s.opened()
	if !slices.Equal(mics, []string{"mic-b"}) || !slices.Equal(spk, []string{"spk-a"}) {
		t.Fatalf("opened mics %v speakers %v, want exactly [mic-b] [spk-a]", mics, spk)
	}
	if s.answers != 1 {
		t.Fatalf("answers %d", s.answers)
	}
}

// TestConcurrentRewiresLeakNothing: picks racing after Answer leave exactly
// one open microphone and one open speaker, the last picked ones.
func TestConcurrentRewiresLeakNothing(t *testing.T) {
	s := voipTestInstall(t)
	slow := func(open func(string) (*voipTestDev, error)) func(string) (*voipTestDev, error) {
		return func(id string) (*voipTestDev, error) {
			d, err := open(id)
			time.Sleep(time.Millisecond) // widen the race window
			return d, err
		}
	}
	mkOpen := func(mics bool) func(string) (*voipTestDev, error) {
		return func(id string) (*voipTestDev, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			d := &voipTestDev{id: id}
			if mics {
				s.mics = append(s.mics, d)
			} else {
				s.speakers = append(s.speakers, d)
			}
			return d, nil
		}
	}
	openM, openS := slow(mkOpen(true)), slow(mkOpen(false))
	openMicFn = func(id string) (meowcaller.AudioSource, error) { return openM(id) }
	openSpeakerFn = func(id string) (meowcaller.AudioSink, error) { return openS(id) }
	m, _ := voipTestAnswered(t, s)
	const n = 24
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(2)
		go func() { defer wg.Done(); _ = m.SetInput(fmt.Sprintf("mic-%d", i)) }()
		go func() { defer wg.Done(); _ = m.SetOutput(fmt.Sprintf("spk-%d", i)) }()
	}
	wg.Wait()
	voipTestWait(t, "all rewires", func() bool {
		mics, spk := s.opened()
		return len(mics) == n+1 && len(spk) == n+1
	})
	for _, kind := range []bool{true, false} {
		voipTestWait(t, "one device left open", func() bool { return len(s.open(kind)) == 1 })
	}
	time.Sleep(20 * time.Millisecond)
	m.mu.Lock()
	mic, spk, in, out := m.mic, m.speaker, m.inputID, m.outputID
	m.mu.Unlock()
	om, os := s.open(true), s.open(false)
	if len(om) != 1 || len(os) != 1 || mic != om[0] || spk != os[0] {
		t.Fatalf("open mics %d speakers %d; current mic %v speaker %v", len(om), len(os), mic, spk)
	}
	if om[0].id != in || os[0].id != out {
		t.Fatalf("open %q %q, selected %q %q", om[0].id, os[0].id, in, out)
	}
}

// TestEndDuringRewireClosesEverything: a call ending while a rewire opens a
// device leaves nothing open.
func TestEndDuringRewireClosesEverything(t *testing.T) {
	s := voipTestInstall(t)
	m, call := voipTestAnswered(t, s)
	gate := make(chan struct{})
	entered := make(chan struct{})
	prev := openMicFn
	openMicFn = func(id string) (meowcaller.AudioSource, error) {
		close(entered)
		<-gate
		return prev(id)
	}
	_ = m.SetInput("mic-late")
	<-entered
	m.endCall(call) // the call ends while the microphone opens
	close(gate)
	voipTestWait(t, "nothing open", func() bool { return len(s.open(true)) == 0 && len(s.open(false)) == 0 })
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mic != nil || m.speaker != nil || m.player != nil || m.media != nil {
		t.Fatal("devices kept after the call ended")
	}
}
