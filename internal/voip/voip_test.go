package voip

import (
	"context"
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

// voipTestSeams records device opens and answers, and stands in for the
// parts of the call library that need a connection.
type voipTestSeams struct {
	mu        sync.Mutex
	mics      []*voipTestDev
	speakers  []*voipTestDev
	answerErr error
	answers   int
	openErr   error

	video bool // new calls are offered as video calls

	cameras    []*voipTestCamera
	camerasNow int // open at this moment
	camerasMax int // open at the same time
	cameraErr  error
	openCamera func(context.Context) (cameraCapture, error) // replaces the fake
	cameraIDs  []string                                     // the camera asked for, each time

	wire    []string // what the peer was told, in order
	wireErr map[string]error
	onWire  func(string) // called without the lock
	sending bool         // the library's view of our video
	sent    [][]byte
	sentDur []time.Duration
	sendErr error

	mutes   []voipTestMute // the mute states sent to the peer, in order
	muteErr error
	onMute  func(muted bool) // called without the lock, before the send returns
}

// voipTestMute is one mute state the peer of call was told.
type voipTestMute struct {
	call  *meowcaller.Call
	muted bool
}

type voipTestCamera struct {
	s       *voipTestSeams
	frames  chan []byte
	once    sync.Once
	closed  atomic.Bool
	closing chan struct{} // closed when Close is called
	hold    chan struct{} // Close waits for it when set
	mu      sync.Mutex
	err     error
}

func (c *voipTestCamera) Frames() <-chan []byte { return c.frames }
func (c *voipTestCamera) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
func (c *voipTestCamera) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	close(c.closing)
	if c.hold != nil {
		<-c.hold
	}
	c.s.mu.Lock()
	c.s.camerasNow--
	c.s.mu.Unlock()
	return nil
}
func (c *voipTestCamera) isClosed() bool { return c.closed.Load() }
func (c *voipTestCamera) push(au string) { c.frames <- []byte(au) }
func (c *voipTestCamera) fail(err error) {
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
	c.once.Do(func() { close(c.frames) })
}

func (s *voipTestSeams) newCamera() *voipTestCamera {
	cam := &voipTestCamera{s: s, frames: make(chan []byte, 4), closing: make(chan struct{})}
	s.mu.Lock()
	s.cameras = append(s.cameras, cam)
	s.camerasNow++
	s.camerasMax = max(s.camerasMax, s.camerasNow)
	s.mu.Unlock()
	return cam
}

// tell records that the peer is told kind and what the library makes of it.
func (s *voipTestSeams) tell(kind string, sending bool) func(*meowcaller.Call) error {
	return func(*meowcaller.Call) error {
		s.mu.Lock()
		s.wire = append(s.wire, kind)
		err, hook := s.wireErr[kind], s.onWire
		s.sending = sending && err == nil
		s.mu.Unlock()
		if hook != nil {
			hook(kind)
		}
		return err
	}
}

func voipTestInstall(t *testing.T) *voipTestSeams {
	t.Helper()
	s := &voipTestSeams{wireErr: map[string]error{}}
	pMic, pSpk, pAns, pHangup, pVideo := openMicFn, openSpeakerFn, answerFn, hangupFn, callIsVideoFn
	pCam, pStart, pStop, pEnable, pDisable, pSend, pSending := openCameraFn, startVideoFn, stopVideoFn, enableVideoFn, disableVideoFn, sendVideoFn, callSendingFn
	pMute := muteFn
	t.Cleanup(func() {
		muteFn = pMute
		openMicFn, openSpeakerFn, answerFn, hangupFn, callIsVideoFn = pMic, pSpk, pAns, pHangup, pVideo
		openCameraFn, startVideoFn, stopVideoFn, enableVideoFn, disableVideoFn, sendVideoFn, callSendingFn = pCam, pStart, pStop, pEnable, pDisable, pSend, pSending
	})
	openCameraFn = func(ctx context.Context, id string) (cameraCapture, error) {
		s.mu.Lock()
		s.cameraIDs = append(s.cameraIDs, id)
		err, open := s.cameraErr, s.openCamera
		s.mu.Unlock()
		if open != nil {
			return open(ctx)
		}
		if err != nil {
			return nil, err
		}
		return s.newCamera(), nil
	}
	callIsVideoFn = func(*meowcaller.Call) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.video
	}
	callSendingFn = func(*meowcaller.Call) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.sending
	}
	startVideoFn = s.tell("start", true)
	stopVideoFn = s.tell("stop", false)
	enableVideoFn = s.tell("enable", true)
	disableVideoFn = s.tell("disable", false)
	sendVideoFn = func(_ *meowcaller.Call, au []byte, d time.Duration) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.sendErr != nil {
			return s.sendErr
		}
		s.sent = append(s.sent, au)
		s.sentDur = append(s.sentDur, d)
		return nil
	}
	muteFn = func(call *meowcaller.Call, muted bool) error {
		s.mu.Lock()
		hook := s.onMute
		s.mu.Unlock()
		if hook != nil {
			hook(muted)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.mutes = append(s.mutes, voipTestMute{call, muted})
		return s.muteErr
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

// voipTestWait polls cond for up to 10 s.
func voipTestWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// voipTestEnd ends the call with the test and joins what m does in the
// background, before the seams go back to the real thing: with the call over,
// none of it starts anything new.
func voipTestEnd(t *testing.T, m *Manager, call *meowcaller.Call) {
	t.Cleanup(func() {
		m.endCall(call)
		for _, busy := range []*sync.Mutex{&m.micMu, &m.speakerMu, &m.wireMu} {
			busy.Lock()
			busy.Unlock() //nolint:staticcheck // barrier
		}
		voipTestWait(t, "the mute states to be sent", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return !m.muteSending
		})
	})
}

// endCall forgets call if it is the current one, whose end nobody writes down.
func (m *Manager) endCall(call *meowcaller.Call) {
	m.mu.Lock()
	var old *callMedia
	if m.call == call {
		old = m.clearLocked()
	}
	m.mu.Unlock()
	old.close()
}

// noteEndReason is what callOver does first to the current call.
func (m *Manager) noteEndReason(call *meowcaller.Call, reason string) {
	m.mu.Lock()
	if m.call == call {
		m.noteEndReasonLocked(reason)
	}
	m.mu.Unlock()
	m.notify()
}

// voipTestRinging is a Manager with an incoming call ringing (a zero
// meowcaller.Call: only its identity and accessors are used).
func voipTestRinging(t *testing.T) (*Manager, *meowcaller.Call, *[]Info) {
	t.Helper()
	m := &Manager{}
	call := &meowcaller.Call{}
	m.call, m.direction, m.record = call, "incoming", newCallRecord(call, "incoming")
	close(m.record.started)
	voipTestEnd(t, m, call)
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
	if err := m.Answer(""); err != nil {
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
	if err := m.Answer(""); err == nil {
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
	if nilM.Reject("") == nil || nilM.Answer("") == nil {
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
	if err := m.Answer(""); err != nil {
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
	if err := m.Answer(""); err != nil {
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
