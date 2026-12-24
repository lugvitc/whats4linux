package voip

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
)

// A group call is left alone: rejecting it from a linked device would end
// the ringing on the user's phone. It neither disturbs the call in progress
// nor the next one.
func TestGroupCallIsIgnored(t *testing.T) {
	voipTestInstall(t)
	prevGroup, prevReject := callGroupStateFn, rejectFn
	t.Cleanup(func() { callGroupStateFn, rejectFn = prevGroup, prevReject })
	group := map[*meowcaller.Call]bool{}
	callGroupStateFn = func(c *meowcaller.Call) (meowcaller.GroupCallState, bool) {
		return meowcaller.GroupCallState{TransactionID: 1}, group[c]
	}
	rejected := 0
	rejectFn = func(*meowcaller.Call) error { rejected++; return nil }
	h := &videoHistoryStub{}
	m := &Manager{history: h}
	notified := 0
	m.SetOnChange(func(Info) { notified++ })

	first := &meowcaller.Call{}
	group[first] = true
	m.onIncoming(first)
	if rejected != 0 || m.Info().State != "idle" || notified != 0 || h.started() != 0 {
		t.Fatalf("group call: rejected %d, %+v, %d notifications, %d in the history", rejected, m.Info(), notified, h.started())
	}
	one := &meowcaller.Call{}
	m.onIncoming(one)
	m.mu.Lock()
	current := m.call
	m.mu.Unlock()
	if current != one || rejected != 0 {
		t.Fatal("a call after an ignored group call does not ring")
	}
	second := &meowcaller.Call{}
	group[second] = true
	m.onIncoming(second)
	m.mu.Lock()
	current = m.call
	m.mu.Unlock()
	if current != one || rejected != 0 {
		t.Fatal("a group call disturbed the call in progress")
	}
	// A second one-to-one call is refused while the first one lasts.
	m.onIncoming(&meowcaller.Call{})
	if rejected != 1 {
		t.Fatalf("second call: rejected %d", rejected)
	}
	m.endCall(one)
}

func TestAnswerAndRejectOnlyOnce(t *testing.T) {
	s := voipTestInstall(t)
	prevReject := rejectFn
	t.Cleanup(func() { rejectFn = prevReject })
	rejected := 0
	rejectFn = func(*meowcaller.Call) error { rejected++; return nil }
	m, _ := voipTestAnswered(t, s)
	if m.Answer() == nil || m.Reject() == nil {
		t.Fatal("answered or rejected a call that was already answered")
	}
	if s.answers != 1 || rejected != 0 {
		t.Fatalf("%d answers, %d rejections reached the library", s.answers, rejected)
	}
	// While it rings it can be rejected.
	m2, _, _ := voipTestRinging(t)
	if err := m2.Reject(); err != nil || rejected != 1 {
		t.Fatalf("%v, %d", err, rejected)
	}
}

// An outgoing call without a microphone or speaker hangs up; an answered one
// goes on with what there is.
func TestOutgoingCallNeedsAudio(t *testing.T) {
	for _, broken := range []string{"microphone", "speaker"} {
		t.Run(broken, func(t *testing.T) {
			s := voipTestInstall(t)
			hungUp := make(chan struct{}, 2)
			hangupFn = func(*meowcaller.Call) error { hungUp <- struct{}{}; return nil }
			if broken == "microphone" {
				s.openErr = errors.New("no device")
			} else {
				openSpeakerFn = func(string) (meowcaller.AudioSink, error) { return nil, errors.New("no device") }
			}
			m, call, _ := voipTestRinging(t)
			m.startAudio(call, true)
			select {
			case <-hungUp:
			case <-time.After(5 * time.Second):
				t.Fatal("still calling")
			}
			if _, spk := s.opened(); len(spk) != 0 {
				t.Fatalf("speakers %v", spk)
			}
			m.endCall(call)
			if open := s.open(true); len(open) != 0 {
				t.Fatal("microphone left open")
			}
		})
	}
}

// Hanging up at any stage of the start leaves no device open and does not
// hang, whichever of the devices is just being opened.
func TestHangUpAtEveryStage(t *testing.T) {
	for _, stage := range []string{"ringing", "microphone opens", "speaker opens", "connecting", "connected", "camera opens", "camera on", "twice"} {
		t.Run(stage, func(t *testing.T) {
			s := voipTestInstall(t)
			gate, entered := make(chan struct{}), make(chan struct{})
			hold := func() { close(entered); <-gate }
			openMic, openSpeaker := openMicFn, openSpeakerFn
			switch stage {
			case "microphone opens":
				openMicFn = func(id string) (meowcaller.AudioSource, error) { hold(); return openMic(id) }
			case "speaker opens":
				openSpeakerFn = func(id string) (meowcaller.AudioSink, error) { hold(); return openSpeaker(id) }
			}
			m, call := cameraTestCall(t, s, "incoming", true)
			var decoder *fakeVideoDecoder
			m.videoSink.newDec = func(f func(decodedPicture)) (videoDecoder, error) {
				decoder = &fakeVideoDecoder{onPicture: f}
				return decoder, nil
			}
			if stage != "ringing" {
				if err := m.Answer(); err != nil {
					t.Fatal(err)
				}
			}
			waitAudio := func() {
				voipTestWait(t, "audio", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.mic != nil && m.speaker != nil })
			}
			switch stage {
			case "microphone opens", "speaker opens":
				<-entered
			case "connecting":
				waitAudio()
			case "connected", "camera opens", "camera on", "twice":
				waitAudio()
				m.mediaFlows(call)
				_ = m.videoSink.WriteVideo(keyUnit)
				voipTestWait(t, "camera opening", func() bool { n, _ := s.opens(); return n == 1 })
				if stage != "camera opens" {
					s.camera(t, 0).push("a")
					voipTestWait(t, "camera on", func() bool { return m.Info().CameraOn })
				}
			}
			ended := make(chan struct{})
			go func() {
				m.endCall(call)
				if stage == "twice" {
					m.endCall(call)
				}
				close(ended)
			}()
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Fatal("hanging up blocks")
			}
			close(gate)
			voipTestWait(t, "all devices closed", func() bool {
				_, cams := s.opens()
				return len(s.open(true)) == 0 && len(s.open(false)) == 0 && cams == 0
			})
			time.Sleep(20 * time.Millisecond) // a late start would show now
			if _, cams := s.opens(); len(s.open(true))+len(s.open(false))+cams != 0 {
				t.Fatal("a device opened after the call ended")
			}
			if decoder != nil && !decoder.closed {
				t.Fatal("video decoder left running")
			}
			if i := m.Info(); i != (Info{State: "idle"}) {
				t.Fatalf("after the end %+v", i)
			}
			if _, seq := m.Frame(); seq != 0 {
				t.Fatal("frame of an ended call")
			}
			// The next call works.
			if err := m.adopt(&meowcaller.Call{}, "incoming", "b@s.whatsapp.net"); err != nil {
				t.Fatal(err)
			}
			m.mu.Lock()
			next := m.call
			m.mu.Unlock()
			m.endCall(next)
		})
	}
}

// orderHistory records the order of the calls it gets and is slow, to give
// others the chance to overtake.
type orderHistory struct {
	mu    sync.Mutex
	order []string
}

func (h *orderHistory) add(s string) {
	time.Sleep(time.Millisecond)
	h.mu.Lock()
	h.order = append(h.order, s)
	h.mu.Unlock()
}
func (h *orderHistory) CallStarted(_, _, _, _, _ string, _ int64, _ bool) { h.add("start") }
func (h *orderHistory) CallEnded(_, _, _ string, _, _ int64)              { h.add("end") }
func (h *orderHistory) SetCallVideo(_ string, video bool)                 { h.add(fmt.Sprint(video)) }

// The history gets the start first, the end last and the video changes in
// between, also when the call ends while the peer switches video on and off.
func TestHistoryOrder(t *testing.T) {
	voipTestInstall(t)
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	acceptVideoFn = func(*meowcaller.Call) error { return nil }
	for range 40 {
		h := &orderHistory{}
		m := &Manager{history: h}
		call := &meowcaller.Call{}
		if err := m.adopt(call, "incoming", "a@s.whatsapp.net"); err != nil {
			t.Fatal(err)
		}
		m.mu.Lock()
		m.media = call
		m.mu.Unlock()
		started := make(chan struct{})
		close(started)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 4 {
				m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
				m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
				m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeCancel})
			}
		}()
		go func() {
			defer wg.Done()
			time.Sleep(3 * time.Millisecond)
			m.finish(call, started, func(hist History) { hist.CallEnded("", "", "", 0, 0) })
		}()
		wg.Wait()
		time.Sleep(3 * time.Millisecond)
		h.mu.Lock()
		order := slices.Clone(h.order)
		h.mu.Unlock()
		if order[0] != "start" || order[len(order)-1] != "end" || slices.Index(order, "end") != len(order)-1 {
			t.Fatalf("order %v", order)
		}
		for i, o := range order[1 : len(order)-1] { // on and off take turns
			if o != fmt.Sprint(i%2 == 0) {
				t.Fatalf("order %v", order)
			}
		}
	}
}

// What the peer did about video while the call still rang counts once it is
// answered, and never makes it look like a video call before.
func TestVideoStateWhileRinging(t *testing.T) {
	voipTestInstall(t)
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	accepted := make(chan struct{}, 4)
	acceptVideoFn = func(*meowcaller.Call) error { accepted <- struct{}{}; return nil }
	m, call, _ := voipTestRinging(t)
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	time.Sleep(20 * time.Millisecond)
	if i := m.Info(); i.Video || i.VideoActive || len(accepted) != 0 {
		t.Fatalf("while ringing: %+v, %d accepted", i, len(accepted))
	}
	if err := m.Answer(); err != nil {
		t.Fatal(err)
	}
	<-accepted
	voipTestWait(t, "video call", func() bool { return m.Info().Video })
	wantCamera(t, m, false, false)
}

func TestHangup(t *testing.T) {
	voipTestInstall(t)
	var got []*meowcaller.Call
	hangupFn = func(c *meowcaller.Call) error { got = append(got, c); return nil }
	var none *Manager
	if none.Hangup() != nil || (&Manager{}).Hangup() != nil || len(got) != 0 {
		t.Fatal("hang-up without a call")
	}
	m, call, _ := voipTestRinging(t)
	if err := m.Hangup(); err != nil || len(got) != 1 || got[0] != call {
		t.Fatalf("%v %v", err, got)
	}
}
