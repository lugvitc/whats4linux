package voip

import (
	"bytes"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// mutesOf lists what the peer of call was told about our microphone.
func (s *voipTestSeams) mutesOf(call *meowcaller.Call) []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []bool
	for _, m := range s.mutes {
		if m.call == call {
			out = append(out, m.muted)
		}
	}
	return out
}

// waitMutes waits until the peer of call was told want, and no more.
func (s *voipTestSeams) waitMutes(t *testing.T, m *Manager, call *meowcaller.Call, want ...bool) {
	t.Helper()
	voipTestWait(t, "the mute states to be sent", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return !m.muteSending
	})
	if got := s.mutesOf(call); !slices.Equal(got, want) {
		t.Fatalf("the peer was told %v, want %v", got, want)
	}
}

// holdMutes makes every send wait until release is called; onItsWay waits for
// the next one to start.
func (s *voipTestSeams) holdMutes(t *testing.T) (onItsWay, release func()) {
	t.Helper()
	gate, sending := make(chan struct{}), make(chan struct{}, 16)
	s.mu.Lock()
	s.onMute = func(bool) { sending <- struct{}{}; <-gate }
	s.mu.Unlock()
	release = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release) // before voipTestEnd's, which waits for the sender
	return func() {
		t.Helper()
		select {
		case <-sending:
		case <-time.After(5 * time.Second):
			t.Fatal("nothing is sent to the peer")
		}
	}, release
}

func voipTestMic(m *Manager) (*voipTestDev, *meowcaller.Player) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mic.(*voipTestDev), m.player
}

func TestMuteIsSentToThePeer(t *testing.T) {
	s := voipTestInstall(t)
	m, call := voipTestAnswered(t, s)
	s.waitMutes(t, m, call) // nothing to say about a microphone that is on
	mic, player := voipTestMic(m)

	if err := m.SetMuted("", true); err != nil {
		t.Fatal(err)
	}
	if !mic.isMuted() || player.State() != meowcaller.PlayerPaused || !m.Info().Muted {
		t.Fatalf("muted: mic %v, player %v, %+v", mic.isMuted(), player.State(), m.Info())
	}
	s.waitMutes(t, m, call, true)

	if err := m.SetMuted("", false); err != nil {
		t.Fatal(err)
	}
	if mic.isMuted() || m.Info().Muted {
		t.Fatalf("unmuted: mic %v, %+v", mic.isMuted(), m.Info())
	}
	s.waitMutes(t, m, call, true, false)
}

// The network is slow while the user presses the button quickly. Every press
// takes effect here at once, and the peer hears of them in the same order.
func TestQuickMutesReachThePeerInOrder(t *testing.T) {
	s := voipTestInstall(t)
	m, call := voipTestAnswered(t, s)
	mic, _ := voipTestMic(m)
	onItsWay, release := s.holdMutes(t)

	want := []bool{true, false, true, false, true}
	for i, muted := range want {
		returned := make(chan error, 1)
		go func() { returned <- m.SetMuted("", muted) }()
		select {
		case err := <-returned:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("SetMuted waits for the network")
		}
		if i == 0 {
			onItsWay() // and stays there
		}
		if mic.isMuted() != muted || m.Info().Muted != muted {
			t.Fatalf("press %d: mic muted %v, %+v", i, mic.isMuted(), m.Info())
		}
	}
	if got := s.mutesOf(call); len(got) != 0 {
		t.Fatalf("sent %v before the first one was through", got)
	}
	release()
	s.waitMutes(t, m, call, want...)
}

// Presses from several goroutines: whatever order they take effect in, the
// last state the peer is told is the one that holds here.
func TestConcurrentMutesEndInTheSameState(t *testing.T) {
	s := voipTestInstall(t)
	m, call := voipTestAnswered(t, s)
	for range 20 {
		var wg sync.WaitGroup
		for i := range 6 {
			wg.Go(func() { _ = m.SetMuted("", i%2 == 0) })
		}
		wg.Wait()
		voipTestWait(t, "the mute states to be sent", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return !m.muteSending
		})
		told, mic := s.mutesOf(call), m.Info().Muted
		if len(told) == 0 || told[len(told)-1] != mic {
			t.Fatalf("muted here: %v, the peer was told %v", mic, told)
		}
	}
	if got := len(s.mutesOf(call)); got != 120 {
		t.Fatalf("%d of 120 presses were sent", got)
	}
}

func TestFailedMuteSendKeepsLocalMute(t *testing.T) {
	s := voipTestInstall(t)
	m, call := voipTestAnswered(t, s)
	mic, player := voipTestMic(m)
	var out bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(prev) })
	s.mu.Lock()
	s.muteErr = errors.New("websocket not connected")
	s.mu.Unlock()

	if err := m.SetMuted("", true); err != nil {
		t.Fatalf("the failed send was returned: %v", err)
	}
	s.waitMutes(t, m, call, true)
	if !mic.isMuted() || player.State() != meowcaller.PlayerPaused || !m.Info().Muted {
		t.Fatalf("mute undone: mic %v, player %v, %+v", mic.isMuted(), player.State(), m.Info())
	}
	log.SetOutput(prev)
	if !strings.Contains(out.String(), "websocket not connected") {
		t.Fatalf("not logged: %q", out.String())
	}

	// The next one is sent all the same.
	s.mu.Lock()
	s.muteErr = nil
	s.mu.Unlock()
	if err := m.SetMuted("", false); err != nil || mic.isMuted() {
		t.Fatalf("unmute: %v, mic muted %v", err, mic.isMuted())
	}
	s.waitMutes(t, m, call, true, false)
}

func TestMuteWithoutACall(t *testing.T) {
	s := voipTestInstall(t)
	var none *Manager
	if err := none.SetMuted("", true); err == nil {
		t.Fatal("a missing manager muted")
	}
	m := &Manager{}
	if err := m.SetMuted("", true); !errors.Is(err, ErrNoActiveCall) || m.Info().Muted {
		t.Fatalf("no call: %v, %+v", err, m.Info())
	}
	m, call := voipTestAnswered(t, s)
	prev := callEndedFn
	t.Cleanup(func() { callEndedFn = prev })
	callEndedFn = func(c *meowcaller.Call) bool { return c == call }
	if err := m.SetMuted("", true); !errors.Is(err, ErrNoActiveCall) || m.Info().Muted {
		t.Fatalf("ended call: %v, %+v", err, m.Info())
	}
	s.waitMutes(t, m, call)
}

// The call ends while a mute is on its way: what still waits is dropped.
func TestMuteIsNotSentForAnEndedCall(t *testing.T) {
	s := voipTestInstall(t)
	m, call := voipTestAnswered(t, s)
	onItsWay, release := s.holdMutes(t)
	_ = m.SetMuted("", true)
	onItsWay()
	_ = m.SetMuted("", false)
	_ = m.SetMuted("", true)
	ended := make(chan struct{})
	go func() { m.endCall(call); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("ending the call waits for the network")
	}
	release()
	s.waitMutes(t, m, call, true)
}

func TestNewCallStartsUnmuted(t *testing.T) {
	s := voipTestInstall(t)
	m, first := voipTestAnswered(t, s)
	if err := m.SetMuted("", true); err != nil {
		t.Fatal(err)
	}
	s.waitMutes(t, m, first, true)
	m.endCall(first)

	second := &meowcaller.Call{}
	if err := m.adopt(second, "incoming", "peer"); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, second)
	if m.Info().Muted {
		t.Fatal("the new call starts muted")
	}
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "audio", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.mic != nil })
	if mic, player := voipTestMic(m); mic.isMuted() || player.State() != meowcaller.PlayerPlaying {
		t.Fatalf("the new call's microphone: muted %v, player %v", mic.isMuted(), player.State())
	}
	s.waitMutes(t, m, second)
}

// Muted while the call still rings: the caller does not know this device yet,
// so it is told once the call is answered, and only if we are still muted.
func TestMuteWhileRinging(t *testing.T) {
	for name, c := range map[string]struct {
		presses []bool
		want    []bool
	}{
		"muted":             {[]bool{true}, []bool{true}},
		"muted and unmuted": {[]bool{true, false}, nil},
		"not touched":       {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call, _ := voipTestRinging(t)
			answered := false
			answerFn = func(*meowcaller.Call) error {
				if got := s.mutesOf(call); len(got) != 0 {
					t.Errorf("told %v before the answer", got)
				}
				answered = true
				return nil
			}
			for _, muted := range c.presses {
				if err := m.SetMuted("", muted); err != nil || m.Info().Muted != muted {
					t.Fatalf("%v, %+v", err, m.Info())
				}
			}
			s.waitMutes(t, m, call)
			if err := m.Answer(""); err != nil || !answered {
				t.Fatal(err)
			}
			s.waitMutes(t, m, call, c.want...)
			voipTestWait(t, "audio", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.mic != nil })
			if mic, _ := voipTestMic(m); mic.isMuted() != (len(c.want) > 0) {
				t.Fatalf("mic muted %v", mic.isMuted())
			}
			// From now on it is sent right away.
			_ = m.SetMuted("", true)
			s.waitMutes(t, m, call, append(slices.Clone(c.want), true)...)
		})
	}
}

// Not answered after all: nothing is said about the microphone.
func TestMuteOfACallNeverAnswered(t *testing.T) {
	s := voipTestInstall(t)
	s.answerErr = errors.New("offer expired")
	m, call, _ := voipTestRinging(t)
	_ = m.SetMuted("", true)
	if err := m.Answer(""); err == nil {
		t.Fatal("answer error swallowed")
	}
	s.waitMutes(t, m, call)
	m.endCall(call)
	s.waitMutes(t, m, call)
}

// An outgoing call is told right away: the library passes the state on once
// the other side has registered the call.
func TestMuteWhileCalling(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	m.direction = "outgoing"
	m.startAudio(call, true)
	_ = m.SetMuted("", true)
	s.waitMutes(t, m, call, true)
}
