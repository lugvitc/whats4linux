package voip

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
)

func TestDisplayRotation(t *testing.T) {
	for bits, want := range []int{0, 3, 2, 1} {
		if got := displayRotation(bits); got != want {
			t.Errorf("displayRotation(%d) = %d, want %d clockwise turns", bits, got, want)
		}
	}
	if got := displayRotation(-1); got != 1 {
		t.Errorf("displayRotation(-1) = %d, want 1", got)
	}
	for signaling, want := range []int{0, 1, 2, 3} {
		if got := signalingRotation(signaling); got != want {
			t.Errorf("signalingRotation(%d) = %d, want %d", signaling, got, want)
		}
	}
}

func TestVideoReceiverRotatesInWhatsAppDirection(t *testing.T) {
	var dec *fakeVideoDecoder
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
		dec = &fakeVideoDecoder{onPicture: onPicture}
		return dec, nil
	}
	var got VideoFrame
	r := newVideoReceiver(func(f VideoFrame) { got = f }, func() {})
	// Frame-info bit 1 is rendered as 270° clockwise (90° counter-clockwise):
	// the top-left source pixel lands at the bottom-left of the 240x320 frame.
	r.SetOrientation(1)
	if err := r.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, videoDecodeW*videoDecodeH*4)
	raw[0], raw[1], raw[2], raw[3] = 10, 20, 30, 255
	dec.emit(raw)
	if got.Width != videoDecodeH || got.Height != videoDecodeW {
		t.Fatalf("rotated size %dx%d", got.Width, got.Height)
	}
	off := ((videoDecodeW - 1) * videoDecodeH) * 4
	if got.Data[off] != 10 || got.Data[off+1] != 20 || got.Data[off+2] != 30 {
		t.Fatalf("top-left pixel rotated to %v, want bottom-left", got.Data[off:off+4])
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestVideoReceiverRTPOrientationBeatsSignaling(t *testing.T) {
	var created []*fakeVideoDecoder
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
		d := &fakeVideoDecoder{onPicture: onPicture}
		created = append(created, d)
		return d, nil
	}
	r := newVideoReceiver(func(VideoFrame) {}, func() {})
	defer r.Close()
	// Signaling fills in before any RTP frame metadata arrived.
	r.SetSignalingOrientation(1)
	if got := r.orient.Load(); got != 1 {
		t.Fatalf("signaling orientation = %d, want 1", got)
	}
	// Signaling 3 and RTP bit 1 are the same physical rotation (270° CW).
	r2 := newVideoReceiver(func(VideoFrame) {}, func() {})
	r2.SetSignalingOrientation(3)
	if got := r2.orient.Load(); got != 3 {
		t.Fatalf("signaling orientation 3 = %d, want 3", got)
	}
	r2.SetOrientation(1)
	if got := r2.orient.Load(); got != 3 {
		t.Fatalf("RTP orientation bit 1 = %d, want 3", got)
	}
	r2.SetSignalingOrientation(0)
	if got := r2.orient.Load(); got != 3 {
		t.Fatalf("signaling overwrote RTP orientation: %d", got)
	}
	r2.Close()
	if err := r.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 {
		t.Fatalf("decoders %d", len(created))
	}
	// Once RTP metadata supplies the orientation, later signaling updates
	// cannot flip it back; orientation changes no longer flush the decoder.
	r.SetOrientation(0)
	if got := r.orient.Load(); got != 0 {
		t.Fatalf("RTP orientation = %d, want 0", got)
	}
	if created[0].closed {
		t.Fatal("orientation change flushed the decoder")
	}
	r.SetSignalingOrientation(3)
	if got := r.orient.Load(); got != 0 {
		t.Fatalf("signaling overwrote RTP orientation: %d", got)
	}
	if err := r.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 {
		t.Fatalf("decoders after orientation change %d, want 1", len(created))
	}
	if got := created[0].orientations; len(got) != 2 || got[0] != 1 || got[1] != 0 {
		t.Fatalf("per-unit orientations %v, want [1 0]", got)
	}
}

// The size of the pictures that fakeVideoDecoder delivers.
const videoDecodeW, videoDecodeH = 320, 240

// keyUnit is the smallest access unit that starts a decoder.
var keyUnit = []byte{0, 0, 0, 1, 0x65}

type fakeVideoDecoder struct {
	mu           sync.Mutex
	onPicture    func(decodedPicture)
	written      [][]byte
	orientations []int
	closed       bool
	writeErr     error
}

func (d *fakeVideoDecoder) WriteVideo(au []byte, orientation int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("closed")
	}
	d.written = append(d.written, append([]byte(nil), au...))
	d.orientations = append(d.orientations, orientation)
	return d.writeErr
}

func (d *fakeVideoDecoder) emit(raw []byte) {
	d.mu.Lock()
	orientation := 0
	if len(d.orientations) > 0 {
		orientation = d.orientations[len(d.orientations)-1]
	}
	d.mu.Unlock()
	d.emitWithOrientation(raw, orientation)
}

func (d *fakeVideoDecoder) emitWithOrientation(raw []byte, orientation int) {
	d.mu.Lock()
	fn := d.onPicture
	d.mu.Unlock()
	if fn != nil {
		fn(decodedPicture{pix: raw, stride: videoDecodeW * 4, w: videoDecodeW, h: videoDecodeH, orientation: orientation})
	}
}

func (d *fakeVideoDecoder) Close() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	return nil
}

func TestVideoReceiverDecodesAndRotates(t *testing.T) {
	var dec *fakeVideoDecoder
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
		dec = &fakeVideoDecoder{onPicture: onPicture}
		return dec, nil
	}
	var frames []VideoFrame
	r := newVideoReceiver(func(f VideoFrame) {
		frames = append(frames, f)
	}, func() {})
	// Voice calls never create a decoder until an access unit arrives.
	if dec != nil {
		t.Fatal("decoder created before the first frame")
	}
	if err := r.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	if dec == nil {
		t.Fatal("decoder not created on first access unit")
	}
	first := dec
	// Orientation changes after this access unit are snapshotted with
	// later units without flushing the decoder.
	r.SetOrientation(1)
	if dec != first || first.closed {
		t.Fatal("orientation change flushed the decoder")
	}
	if err := r.WriteVideo([]byte{0, 0, 0, 1, 0x41}); err != nil {
		t.Fatal(err)
	}
	dec.mu.Lock()
	orients := append([]int(nil), dec.orientations...)
	dec.mu.Unlock()
	if len(orients) != 2 || orients[0] != 0 || orients[1] != 3 {
		t.Fatalf("access unit orientations %v, want [0 3]", orients)
	}
	raw := make([]byte, videoDecodeW*videoDecodeH*4)
	raw[0], raw[1], raw[2], raw[3] = 10, 20, 30, 255
	// A queued frame from before the rotation still renders upright.
	dec.emitWithOrientation(raw, orients[0])
	if len(frames) != 1 || frames[0].Width != videoDecodeW || frames[0].Height != videoDecodeH ||
		len(frames[0].Data) != len(raw) || frames[0].Data[0] != 10 {
		t.Fatalf("frame 0: %+v", frames)
	}
	// The next frame arrived after the rotation and renders rotated.
	dec.emitWithOrientation(raw, orients[1])
	if len(frames) != 2 || frames[1].Width != videoDecodeH || frames[1].Height != videoDecodeW {
		t.Fatalf("rotated frame: %+v", frames[1])
	}
	// Repeating the same orientation changes nothing.
	same := dec
	r.SetOrientation(5)
	if dec != same || same.closed {
		t.Fatal("repeated orientation flushed the decoder")
	}
	// Close closes the decoder; later frames do nothing.
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if !dec.closed {
		t.Fatal("decoder not closed")
	}
	dec.emitWithOrientation(make([]byte, len(raw)), 0)
	if len(frames) != 2 {
		t.Fatalf("frame after close: %d", len(frames))
	}
	if err := r.WriteVideo(keyUnit); err != nil {
		t.Fatalf("write after close: %v", err)
	}
}

func TestVideoReceiverCloseWaitsForInFlightEmit(t *testing.T) {
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	var dec *fakeVideoDecoder
	newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
		dec = &fakeVideoDecoder{onPicture: onPicture}
		return dec, nil
	}
	started := make(chan struct{})
	release := make(chan struct{})
	emitted := 0
	r := newVideoReceiver(func(VideoFrame) {
		emitted++
		close(started)
		<-release
	}, func() {})
	if err := r.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	emitDone := make(chan struct{})
	go func() {
		dec.emitWithOrientation(make([]byte, videoDecodeW*videoDecodeH*4), 0)
		close(emitDone)
	}()
	<-started
	closeDone := make(chan error, 1)
	go func() { closeDone <- r.Close() }()
	select {
	case <-closeDone:
		t.Fatal("Close returned while a frame was still being emitted")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not finish after emit")
	}
	<-emitDone
	if emitted != 1 {
		t.Fatalf("emitted %d frames", emitted)
	}
}

func TestManagerVideoStateAndMute(t *testing.T) {
	voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	prevVideo, prevGroup, prevAccept := callIsVideoFn, callGroupStateFn, acceptVideoFn
	t.Cleanup(func() { callIsVideoFn, callGroupStateFn, acceptVideoFn = prevVideo, prevGroup, prevAccept })
	callIsVideoFn = func(*meowcaller.Call) bool { return true }
	accepted := make(chan struct{}, 1)
	acceptVideoFn = func(*meowcaller.Call) error { accepted <- struct{}{}; return nil }
	callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) { return meowcaller.GroupCallState{}, false }

	// Mute toggles the player and is reported in Info.
	player := call.Play(&voipTestSource{})
	m.mu.Lock()
	m.media, m.player = call, player
	m.mu.Unlock()
	if err := m.SetMuted("", true); err != nil {
		t.Fatal(err)
	}
	if player.State() != meowcaller.PlayerPaused || !m.Info().Muted {
		t.Fatalf("muted: state %v info %+v", player.State(), m.Info())
	}
	if err := m.SetMuted("", false); err != nil {
		t.Fatal(err)
	}
	if player.State() != meowcaller.PlayerPlaying || m.Info().Muted {
		t.Fatalf("unmuted: state %v info %+v", player.State(), m.Info())
	}
	if err := (&Manager{}).SetMuted("", true); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("mute without call: %v", err)
	}

	// A peer video upgrade is accepted and toggles the active state.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("video upgrade not accepted")
	}
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
	if i := m.Info(); !i.Video || !i.VideoActive {
		t.Fatalf("active video info %+v", i)
	}
	m.onVideoState(call, meowcaller.VideoState{Active: false, Raw: 2})
	if i := m.Info(); !i.Video || i.VideoActive {
		t.Fatalf("stopped video info %+v", i)
	}
	m.endCall(call)
}

func TestManagerVideoFrameAndEndClears(t *testing.T) {
	voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	prevVideo, prevGroup := callIsVideoFn, callGroupStateFn
	t.Cleanup(func() { callIsVideoFn, callGroupStateFn = prevVideo, prevGroup })
	callIsVideoFn = func(*meowcaller.Call) bool { return true }
	callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) { return meowcaller.GroupCallState{}, false }
	prevDec := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prevDec })
	var lock sync.Mutex
	dec := &fakeVideoDecoder{}
	newVideoDecoderFn = func(f func(decodedPicture)) (videoDecoder, error) {
		lock.Lock()
		dec.onPicture = f
		lock.Unlock()
		return dec, nil
	}
	m.call = nil
	if err := m.adopt(call, "incoming", "peer@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if i := m.Info(); !i.Video || !i.VideoActive {
		t.Fatalf("adopted video info %+v", i)
	}
	m.mu.Lock()
	sink := m.videoSink
	m.mu.Unlock()
	if sink == nil {
		t.Fatal("no video sink attached")
	}
	if err := sink.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, videoDecodeW*videoDecodeH*4)
	raw[0] = 7
	dec.emitWithOrientation(raw, 0)
	f, seq := m.Frame()
	if seq != 1 || f.Width != videoDecodeW || f.Data[0] != 7 {
		t.Fatalf("frame %+v seq %d", f, seq)
	}
	// A frame arriving after the call ended is ignored, and the frame is cleared.
	m.endCall(call)
	if f, seq := m.Frame(); f.Data != nil || seq != 0 {
		t.Fatalf("frame kept after end: %+v seq %d", f, seq)
	}
	dec.emitWithOrientation(raw, 0)
	if f, seq := m.Frame(); f.Data != nil || seq != 0 {
		t.Fatalf("stale frame accepted: %+v seq %d", f, seq)
	}
}

func TestStrayAnswerRejectRefused(t *testing.T) {
	if err := answerCall(&meowcaller.Call{}); err == nil {
		t.Fatal("answered an idle call")
	}
	if err := rejectCall(&meowcaller.Call{}); err == nil {
		t.Fatal("rejected an idle call")
	}
}

type voipTestSource struct{}

func (s *voipTestSource) ReadFrame() ([]float32, error) { return nil, nil }
func (s *voipTestSource) Close() error                  { return nil }

func allZero(f []float32) bool {
	for _, s := range f {
		if s != 0 {
			return false
		}
	}
	return true
}

func TestSetMutedAppliesToMicAndRewire(t *testing.T) {
	s := voipTestInstall(t)
	m, _ := voipTestAnswered(t, s)
	m.mu.Lock()
	mic := m.mic.(*voipTestDev)
	player := m.player
	m.mu.Unlock()
	if err := m.SetMuted("", true); err != nil {
		t.Fatal(err)
	}
	if !mic.isMuted() || player.State() != meowcaller.PlayerPaused || !m.Info().Muted {
		t.Fatalf("mute: mic muted %v player %v info %+v", mic.isMuted(), player.State(), m.Info())
	}
	// Switching microphone while muted installs it muted and paused.
	if err := m.SetInput("mic-2"); err != nil {
		t.Fatal(err)
	}
	m.bg.Wait() // join the background rewire before reading its result
	voipTestWait(t, "muted rewire", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		d, ok := m.mic.(*voipTestDev)
		return ok && d.id == "mic-2" && m.player != nil
	})
	m.mu.Lock()
	mic2, player2 := m.mic.(*voipTestDev), m.player
	m.mu.Unlock()
	if !mic2.isMuted() || player2.State() != meowcaller.PlayerPaused {
		t.Fatalf("rewired while muted: muted %v state %v", mic2.isMuted(), player2.State())
	}
	if err := m.SetMuted("", false); err != nil {
		t.Fatal(err)
	}
	if mic2.isMuted() || player2.State() != meowcaller.PlayerPlaying || m.Info().Muted {
		t.Fatalf("unmute: muted %v state %v info %+v", mic2.isMuted(), player2.State(), m.Info())
	}
	// Mute and device switches racing must leave mute state, source and
	// player in agreement.
	for i := range 12 {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = m.SetMuted("", i%2 == 0) }()
		go func() { defer wg.Done(); _ = m.SetInput(fmt.Sprintf("mic-race-%d", i)) }()
		wg.Wait()
	}
	// Join every rewire goroutine launched by SetInput before inspecting
	// state or letting cleanup restore openMicFn.
	m.bg.Wait()
	m.mu.Lock()
	micR, playerR, mutedR := m.mic.(*voipTestDev), m.player, m.muted
	m.mu.Unlock()
	if micR == nil || playerR == nil {
		t.Fatalf("race left missing audio device: mic %v player %v", micR, playerR)
	}
	if micR.id != "mic-race-11" {
		t.Fatalf("final mic %q, want last selection", micR.id)
	}
	if micR.isMuted() != mutedR || (playerR.State() == meowcaller.PlayerPaused) != mutedR {
		t.Fatalf("after race muted=%v mic=%v player=%v", mutedR, micR.isMuted(), playerR.State())
	}
}

func TestEndedCallReplacementClosesOldVideo(t *testing.T) {
	voipTestInstall(t)
	prevEnded, prevVideo, prevGroup, prevDec := callEndedFn, callIsVideoFn, callGroupStateFn, newVideoDecoderFn
	t.Cleanup(func() {
		callEndedFn, callIsVideoFn, callGroupStateFn, newVideoDecoderFn = prevEnded, prevVideo, prevGroup, prevDec
	})
	callIsVideoFn = func(*meowcaller.Call) bool { return true }
	callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) { return meowcaller.GroupCallState{}, false }
	call1, call2 := &meowcaller.Call{}, &meowcaller.Call{}
	ended := map[*meowcaller.Call]bool{}
	callEndedFn = func(c *meowcaller.Call) bool { return ended[c] }
	var mu sync.Mutex
	var decs []*fakeVideoDecoder
	newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
		d := &fakeVideoDecoder{onPicture: onPicture}
		mu.Lock()
		decs = append(decs, d)
		mu.Unlock()
		return d, nil
	}
	m := &Manager{}
	if err := m.adopt(call1, "incoming", "a@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	sink1 := m.videoSink
	if err := sink1.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	ended[call1] = true
	if err := m.adopt(call2, "incoming", "b@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(decs) != 1 || !decs[0].closed {
		t.Fatalf("old decoder not closed: %+v", decs)
	}
	mu.Unlock()
	sink2 := m.videoSink
	if sink2 == nil || sink2 == sink1 {
		t.Fatal("new sink not installed")
	}
	if err := sink2.WriteVideo(keyUnit); err != nil {
		t.Fatal(err)
	}
	// The old call's late OnEnd must not touch the new call.
	m.endCall(call1)
	m.mu.Lock()
	current, video, seq := m.call, m.videoSink, m.frameSeq
	m.mu.Unlock()
	if current != call2 || video != sink2 || seq != 0 {
		t.Fatalf("late end clobbered new call: call %v sink %v seq %d", current, video, seq)
	}
	mu.Lock()
	if len(decs) != 2 || decs[1].closed {
		t.Fatal("late end closed the new decoder")
	}
	mu.Unlock()
	// ensureIdle replacing an ended call closes its media too.
	ended[call2] = true
	if err := m.ensureIdle(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if !decs[1].closed {
		t.Fatal("ensureIdle leaked the ended call decoder")
	}
	mu.Unlock()
}

func TestStaleVideoStateIgnoresNewCallSink(t *testing.T) {
	prevVideo := callIsVideoFn
	t.Cleanup(func() { callIsVideoFn = prevVideo })
	callIsVideoFn = func(*meowcaller.Call) bool { return false }
	oldCall, newCall := &meowcaller.Call{}, &meowcaller.Call{}
	m := &Manager{}
	if err := m.adopt(newCall, "incoming", "b@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	m.media = newCall // answered
	sink := m.videoSink
	m.onVideoState(oldCall, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true, Orientation: 3})
	if sink.orient.Load() != 0 {
		t.Fatalf("stale callback rotated new sink to %d", sink.orient.Load())
	}
	if info := m.Info(); info.Video || info.VideoActive {
		t.Fatalf("stale callback changed new call: %+v", info)
	}
	m.onVideoState(newCall, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true, Orientation: 2})
	if sink.orient.Load() != 2 {
		t.Fatalf("current callback orientation %d", sink.orient.Load())
	}
}

func TestVideoStateWithoutOrientationKeepsLearnedRotation(t *testing.T) {
	prevVideo, prevAccept := callIsVideoFn, acceptVideoFn
	t.Cleanup(func() { callIsVideoFn, acceptVideoFn = prevVideo, prevAccept })
	callIsVideoFn = func(*meowcaller.Call) bool { return true }
	acceptVideoFn = func(*meowcaller.Call) error { return nil }
	m := &Manager{}
	call := &meowcaller.Call{}
	if err := m.adopt(call, "incoming", "a@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	sink := m.videoSink
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true, Orientation: 3})
	if got := sink.orient.Load(); got != 3 {
		t.Fatalf("active orientation %d, want 3", got)
	}
	// State-only stanzas omit device_orientation (parsed as 0); they must
	// not reset the learned rotation.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateStopped})
	if got := sink.orient.Load(); got != 3 {
		t.Fatalf("stopped stanza reset orientation to %d", got)
	}
	m.onVideoState(call, meowcaller.VideoState{Upgrade: true, Raw: signaling.VideoStateUpgradeRequestV2})
	if got := sink.orient.Load(); got != 3 {
		t.Fatalf("upgrade stanza reset orientation to %d", got)
	}
	voipTestWait(t, "their video to be accepted", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return !m.videoAccepting
	})
	m.endCall(call)
}

type videoHistoryStub struct {
	mu           sync.Mutex
	starts       int
	startedVideo bool
	videos       []bool
}

func (h *videoHistoryStub) CallStarted(_, _, _, _, _ string, _ int64, video bool) {
	h.mu.Lock()
	h.starts++
	h.startedVideo = video
	h.mu.Unlock()
}
func (h *videoHistoryStub) started() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.starts
}
func (h *videoHistoryStub) CallEnded(_, _, _ string, _, _ int64) {}
func (h *videoHistoryStub) SetCallVideo(_ string, video bool) {
	h.mu.Lock()
	h.videos = append(h.videos, video)
	h.mu.Unlock()
}
func (h *videoHistoryStub) videoStates() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.videos...)
}

func TestVideoUpgradePersistsToHistory(t *testing.T) {
	prevVideo, prevAccept := callIsVideoFn, acceptVideoFn
	t.Cleanup(func() { callIsVideoFn, acceptVideoFn = prevVideo, prevAccept })
	callIsVideoFn = func(*meowcaller.Call) bool { return false }
	accepted := make(chan struct{}, 2)
	answer := make(chan struct{})
	acceptVideoFn = func(*meowcaller.Call) error { accepted <- struct{}{}; <-answer; return nil }
	h := &videoHistoryStub{}
	m := &Manager{history: h}
	call := &meowcaller.Call{}
	if err := m.adopt(call, "incoming", "a@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	m.media = call // answered
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("video upgrade not accepted")
	}
	if got := h.videoStates(); len(got) != 0 {
		t.Fatalf("history marked before acceptance: %v", got)
	}
	close(answer)
	voipTestWait(t, "upgrade persisted", func() bool {
		v := h.videoStates()
		return len(v) == 1 && v[0]
	})
	// Further state updates do not log the upgrade again.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
	if got := h.videoStates(); len(got) != 1 || !got[0] {
		t.Fatalf("duplicate upgrades %v", got)
	}
	if info := m.Info(); !info.Video || !info.VideoActive {
		t.Fatalf("info %+v", info)
	}
	select {
	case <-accepted:
		t.Fatal("video upgrade accepted twice")
	case <-time.After(20 * time.Millisecond):
	}
	if h.startedVideo {
		t.Fatal("CallStarted marked a voice call as video")
	}
}

func TestVideoUpgradeFailureAndCancelRollback(t *testing.T) {
	prevVideo, prevAccept := callIsVideoFn, acceptVideoFn
	t.Cleanup(func() { callIsVideoFn, acceptVideoFn = prevVideo, prevAccept })
	callIsVideoFn = func(*meowcaller.Call) bool { return false }
	fail := true
	attempted := make(chan struct{}, 4)
	acceptVideoFn = func(*meowcaller.Call) error {
		attempted <- struct{}{}
		if fail {
			return errors.New("accept failed")
		}
		return nil
	}
	h := &videoHistoryStub{}
	m := &Manager{history: h}
	call := &meowcaller.Call{}
	if err := m.adopt(call, "incoming", "a@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	m.media = call // answered
	// A failed acceptance leaves the call voice and reopens the gate.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	<-attempted
	voipTestWait(t, "failed upgrade reset", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return !m.videoAccepting && !m.video
	})
	if info := m.Info(); info.Video || info.VideoActive {
		t.Fatalf("failed upgrade marked video: %+v", info)
	}
	if got := h.videoStates(); len(got) != 0 {
		t.Fatalf("failed upgrade persisted: %v", got)
	}
	// A later upgrade request is accepted, then cancelled and rolled back.
	fail = false
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	<-attempted
	voipTestWait(t, "upgrade persisted", func() bool {
		v := h.videoStates()
		return len(v) == 1 && v[0]
	})
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeCancel})
	voipTestWait(t, "cancel rollback", func() bool {
		v := h.videoStates()
		return len(v) == 2 && !v[1]
	})
	if info := m.Info(); info.Video || info.VideoActive {
		t.Fatalf("cancelled upgrade kept video: %+v", info)
	}
	// Cancel reset the gate, so another upgrade can be requested.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	<-attempted
	voipTestWait(t, "upgrade after cancel", func() bool {
		v := h.videoStates()
		return len(v) == 3 && v[2]
	})
	// Refusing what we never asked for means nothing.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeReject})
	if info := m.Info(); !info.Video || len(h.videoStates()) != 3 {
		t.Fatalf("%+v, history %v", info, h.videoStates())
	}
	// Once there was a picture, it was a video call, however it ends.
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateDisabled})
	if info := m.Info(); !info.Video || info.VideoActive || len(h.videoStates()) != 3 {
		t.Fatalf("%+v, history %v", info, h.videoStates())
	}
}

func TestNotifyDoesNotHoldAudioLock(t *testing.T) {
	s := voipTestInstall(t)
	m, _ := voipTestAnswered(t, s)

	var once atomic.Bool
	inner := make(chan error, 1)
	m.SetOnChange(func(Info) {
		if once.CompareAndSwap(false, true) {
			inner <- m.SetMuted("", false)
		}
	})
	outer := make(chan error, 1)
	go func() { outer <- m.SetMuted("", true) }()
	select {
	case err := <-outer:
		if err != nil {
			t.Fatalf("SetMuted: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetMuted deadlocked in onChange")
	}
	select {
	case err := <-inner:
		if err != nil {
			t.Fatalf("reentrant SetMuted: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reentrant SetMuted deadlocked")
	}

	var once2 atomic.Bool
	inner2 := make(chan error, 1)
	m.SetOnChange(func(Info) {
		if once2.CompareAndSwap(false, true) {
			inner2 <- m.SetMuted("", true)
		}
	})
	if err := m.SetInput("mic-reenter"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { m.bg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("rewire deadlocked in onChange")
	}
	select {
	case err := <-inner2:
		if err != nil {
			t.Fatalf("rewire callback SetMuted: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("rewire callback SetMuted deadlocked")
	}
}

type blockingVideoHistory struct {
	*videoHistoryStub
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *blockingVideoHistory) SetCallVideo(id string, video bool) {
	if video {
		h.once.Do(func() {
			close(h.entered)
			<-h.release
		})
	}
	h.videoHistoryStub.SetCallVideo(id, video)
}

func TestVideoCancelWaitsForAcceptHistoryWrite(t *testing.T) {
	prevVideo, prevAccept := callIsVideoFn, acceptVideoFn
	t.Cleanup(func() { callIsVideoFn, acceptVideoFn = prevVideo, prevAccept })
	callIsVideoFn = func(*meowcaller.Call) bool { return false }
	accepted := make(chan struct{}, 1)
	acceptVideoFn = func(*meowcaller.Call) error {
		accepted <- struct{}{}
		return nil
	}
	h := &blockingVideoHistory{
		videoHistoryStub: &videoHistoryStub{},
		entered:          make(chan struct{}),
		release:          make(chan struct{}),
	}
	m := &Manager{history: h}
	call := &meowcaller.Call{}
	if err := m.adopt(call, "incoming", "a@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	m.media = call // answered
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("video upgrade not accepted")
	}
	select {
	case <-h.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("accept did not write history")
	}
	cancelDone := make(chan struct{})
	go func() {
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeCancel})
		close(cancelDone)
	}()
	time.Sleep(10 * time.Millisecond) // cancel must queue behind the in-flight write
	close(h.release)
	select {
	case <-cancelDone:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel blocked after accept write")
	}
	if got := h.videoStates(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("history order %v, want [true false]", got)
	}
	if info := m.Info(); info.Video || info.VideoActive {
		t.Fatalf("final state %+v, want voice", info)
	}
}
