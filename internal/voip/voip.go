package voip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow"
)

type Info struct {
	ID          string `json:"id"`
	Peer        string `json:"peer"`
	ChatJID     string `json:"chat_jid"`
	Direction   string `json:"direction"`
	State       string `json:"state"`
	InputID     string `json:"input_id"`
	OutputID    string `json:"output_id"`
	Video       bool   `json:"video"`
	VideoActive bool   `json:"video_active"`
	Muted       bool   `json:"muted"`
	CameraOn    bool   `json:"camera_on"`
	CameraError bool   `json:"camera_error"`
	VideoError  bool   `json:"video_error"`
}

type History interface {
	CallStarted(id, peer, chatJID, direction, state string, startedAt int64, video bool)
	CallEnded(id, state, reason string, connectedAt, endedAt int64)
}

// historyVideo is an optional History extension: a voice call upgraded to
// video mid-call (or rolled back) is persisted as such.
type historyVideo interface {
	SetCallVideo(id string, video bool)
}

// muteableSource is implemented by the microphone source so capture can be
// abandoned at the source while muted instead of queueing stale speech.
type muteableSource interface {
	SetMuted(muted bool)
}

// ErrNoActiveCall is returned when a call control needs a live call.
var ErrNoActiveCall = errors.New("voip: no active call")

type Manager struct {
	client    *meowcaller.Client
	mu        sync.Mutex
	call      *meowcaller.Call
	player    *meowcaller.Player
	mic       meowcaller.AudioSource
	speaker   meowcaller.AudioSink
	direction string
	chatJID   string
	inputID   string
	outputID  string
	onChange  func(Info)
	history   History
	// media is the call whose audio was started (answered or placed).
	// The microphone and speaker are opened only for it: a device picked
	// while a call still rings is stored and used when it is answered.
	media      *meowcaller.Call
	mediaReady bool // OnReady fired for the current call
	// micMu and speakerMu serialise the rewires of each device: two picks
	// racing would otherwise both install a device and leak one of them.
	micMu, speakerMu sync.Mutex
	// audioMu serialises player swaps with mute/unmute and device rewires.
	audioMu sync.Mutex
	// histMu orders video-state history writes with the state decisions
	// that produced them, and bg tracks background device rewires.
	histMu sync.Mutex
	bg     sync.WaitGroup

	// video is the current call's inbound video sink; videoActive tracks
	// whether the peer is sending video; frame is the latest decoded frame.
	videoSink       *videoReceiver
	video           bool
	videoBase       bool
	videoActive     bool
	videoAccepting  bool
	videoUpgradeGen uint64
	muted           bool
	frame           VideoFrame
	frameSeq        uint64

	// camera is the current call's outbound video session.
	camera         *localVideoSession
	cameraStarting bool
	cameraGen      uint64
}

// Seams (tests replace them): opening the audio devices, answering,
// rejecting and inspecting meowcaller calls.
var (
	openMicFn        = openMic
	openSpeakerFn    = openSpeaker
	answerFn         = answerCall
	rejectFn         = rejectCall
	hangupFn         = func(c *meowcaller.Call) error { return c.Hangup() }
	callIsVideoFn    = func(c *meowcaller.Call) bool { return c.IsVideo() }
	callGroupStateFn = func(c *meowcaller.Call) (meowcaller.GroupCallState, bool) { return c.GroupState() }
	acceptVideoFn    = func(c *meowcaller.Call) error { return c.AcceptVideo() }
	callEndedFn      = func(c *meowcaller.Call) bool { return c.State() == meowcaller.CallPhaseEnded }
)

// answerCall accepts a ringing call; stray Answer calls are refused.
func answerCall(c *meowcaller.Call) error {
	if c.State() != meowcaller.CallPhaseRinging {
		return errors.New("voip: no ringing call to answer")
	}
	return c.Answer()
}

// rejectCall declines a ringing call; stray Reject calls are refused.
func rejectCall(c *meowcaller.Call) error {
	if c.State() != meowcaller.CallPhaseRinging {
		return errors.New("voip: no ringing call to reject")
	}
	return c.Reject()
}

func Attach(wa *whatsmeow.Client) *Manager {
	if wa == nil {
		return nil
	}
	m := &Manager{client: meowcaller.NewClient(wa)}
	m.client.OnIncomingCall(m.onIncoming)
	return m
}

func (m *Manager) SetOnChange(fn func(Info)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func (m *Manager) SetHistory(h History) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.history = h
	m.mu.Unlock()
}

// Place starts a voice call to target.
func (m *Manager) Place(ctx context.Context, target string) error {
	return m.place(ctx, target, false)
}

// PlaceVideo starts a video call to target.
func (m *Manager) PlaceVideo(ctx context.Context, target string) error {
	return m.place(ctx, target, true)
}

func (m *Manager) place(ctx context.Context, target string, video bool) error {
	if m == nil || m.client == nil {
		return errors.New("voip is not ready")
	}
	if err := m.ensureIdle(); err != nil {
		return err
	}
	call, err := m.client.CallWithOptions(ctx, target, meowcaller.CallOptions{Video: video})
	if err != nil {
		return err
	}
	if err := m.adopt(call, "outgoing", target); err != nil {
		_ = hangupFn(call)
		return err
	}
	m.startAudio(call, true)
	log.Printf("voip: placed call %s to %s (video %v)", call.ID(), call.Peer(), video)
	return nil
}

func (m *Manager) Answer() error {
	call, err := m.current()
	if err != nil {
		return err
	}
	if err := answerFn(call); err != nil {
		return err
	}
	m.startAudio(call, false)
	log.Printf("voip: answered call %s", call.ID())
	m.notify()
	return nil
}

func (m *Manager) Reject() error {
	call, err := m.current()
	if err != nil {
		return err
	}
	if err := rejectFn(call); err != nil {
		return err
	}
	log.Printf("voip: rejected call %s", call.ID())
	return nil
}

func (m *Manager) Hangup() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	call := m.call
	m.mu.Unlock()
	if call == nil {
		return nil
	}
	return hangupFn(call)
}

// SetMuted mutes or unmutes the local microphone for the current call.
// While muted the player sends silence and keeps the relay alive; captured
// audio is discarded at the source so nothing stale is sent after unmute.
func (m *Manager) SetMuted(muted bool) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.audioMu.Lock()
	m.mu.Lock()
	call := m.call
	if call == nil || callEndedFn(call) {
		m.mu.Unlock()
		m.audioMu.Unlock()
		return ErrNoActiveCall
	}
	m.muted = muted
	player := m.player
	mic := m.mic
	m.mu.Unlock()
	if muted {
		if player != nil {
			player.Pause()
		}
		if ms, ok := mic.(muteableSource); ok {
			ms.SetMuted(true)
		}
	} else {
		if ms, ok := mic.(muteableSource); ok {
			ms.SetMuted(false)
		}
		if player != nil {
			player.Resume()
		}
	}
	m.audioMu.Unlock()
	m.notify()
	return nil
}

// SetCamera starts or stops sending the local camera in the current call.
func (m *Manager) SetCamera(on bool) error {
	return errors.New("voip: camera control is not implemented yet")
}

// Frame returns the latest decoded inbound video frame and its sequence
// number (0 when no frame has arrived). The frame data is immutable.
func (m *Manager) Frame() (VideoFrame, uint64) {
	if m == nil {
		return VideoFrame{}, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.frame, m.frameSeq
}

func (m *Manager) Info() Info {
	if m == nil {
		return Info{State: "idle"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call == nil {
		return Info{State: "idle", InputID: m.inputID, OutputID: m.outputID}
	}
	return m.infoLocked(m.call)
}

func (m *Manager) Devices() (AudioDevices, error) {
	devs, err := ListAudioDevices()
	if err != nil {
		return AudioDevices{}, err
	}
	if m != nil {
		m.mu.Lock()
		devs.InputID = m.inputID
		devs.OutputID = m.outputID
		m.mu.Unlock()
	}
	return devs, nil
}

func (m *Manager) SetInput(id string) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	m.inputID = id
	call := m.call
	live := call != nil && m.media == call
	m.mu.Unlock()
	if !live { // no call, or still ringing: used once the audio starts
		m.notify()
		return nil
	}
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		m.rewireMicLogged(call)
	}()
	return nil
}

func (m *Manager) SetOutput(id string) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	m.outputID = id
	call := m.call
	live := call != nil && m.media == call
	m.mu.Unlock()
	if !live { // no call, or still ringing: used once the audio starts
		m.notify()
		return nil
	}
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		m.rewireSpeakerLogged(call)
	}()
	return nil
}

func (m *Manager) onIncoming(call *meowcaller.Call) {
	peer := call.Peer().String()
	// Group calls are out of scope for now: refuse them instead of
	// adopting them as a 1:1 call.
	if _, group := callGroupStateFn(call); group {
		log.Printf("voip: rejecting group call %s from %s", call.ID(), peer)
		if err := rejectFn(call); err != nil {
			log.Printf("voip: reject group call %s: %v", call.ID(), err)
		}
		return
	}
	if err := m.adopt(call, "incoming", peer); err != nil {
		log.Printf("voip: rejecting call %s from %s: %v", call.ID(), peer, err)
		_ = rejectFn(call)
		return
	}
	log.Printf("voip: incoming call %s from %s (video %v)", call.ID(), peer, callIsVideoFn(call))
}

// callMedia owns the resources of one call so they can be detached from
// the manager and closed exactly once when that call ends or is replaced.
type callMedia struct {
	call    *meowcaller.Call
	player  *meowcaller.Player
	mic     meowcaller.AudioSource
	speaker meowcaller.AudioSink
	video   *videoReceiver
	camera  *localVideoSession
}

func (c *callMedia) close() {
	if c == nil {
		return
	}
	if c.camera != nil {
		c.camera.close()
	}
	if c.call != nil {
		c.call.ReceiveVideo(nil)
		c.call.Receive(nil)
	}
	if c.player != nil {
		c.player.Stop()
	}
	if c.mic != nil {
		_ = c.mic.Close()
	}
	if c.speaker != nil {
		_ = c.speaker.Close()
	}
	if c.video != nil {
		_ = c.video.Close()
	}
}

// clearLocked detaches the current call's state and media. The caller
// closes the returned media after releasing m.mu.
func (m *Manager) clearLocked() *callMedia {
	old := &callMedia{
		call:    m.call,
		player:  m.player,
		mic:     m.mic,
		speaker: m.speaker,
		video:   m.videoSink,
		camera:  m.camera,
	}
	m.call = nil
	m.media = nil
	m.mediaReady = false
	m.player = nil
	m.mic = nil
	m.speaker = nil
	m.videoSink = nil
	m.camera = nil
	m.cameraStarting = false
	m.cameraGen++
	m.video = false
	m.videoBase = false
	m.videoActive = false
	m.videoAccepting = false
	m.videoUpgradeGen = 0
	m.muted = false
	m.frame = VideoFrame{}
	m.frameSeq = 0
	m.direction = ""
	m.chatJID = ""
	return old
}

func (m *Manager) ensureIdle() error {
	m.mu.Lock()
	if m.call != nil && !callEndedFn(m.call) {
		m.mu.Unlock()
		return errors.New("already in a call")
	}
	old := m.clearLocked()
	m.mu.Unlock()
	old.close()
	return nil
}

func (m *Manager) adopt(call *meowcaller.Call, direction, chatJID string) error {
	video := callIsVideoFn(call)
	m.mu.Lock()
	if m.call != nil && !callEndedFn(m.call) {
		m.mu.Unlock()
		return errors.New("already in a call")
	}
	old := m.clearLocked()
	sink := newVideoReceiver(func(f VideoFrame) { m.setFrame(call, f) })
	m.call = call
	m.direction = direction
	m.chatJID = chatJID
	m.videoSink = sink
	m.video = video
	m.videoBase = video
	m.videoActive = video
	m.videoAccepting = false
	m.videoUpgradeGen = 0
	m.muted = false
	m.frame = VideoFrame{}
	m.frameSeq = 0
	hist := m.history
	m.mu.Unlock()
	old.close()
	call.ReceiveVideo(sink)
	// Install callbacks before doing disk I/O, but serialize the history
	// writes if the remote side hangs up while CallStarted is running.
	started := make(chan struct{})
	m.watch(call, direction, started)
	if hist != nil {
		hist.CallStarted(call.ID(), call.Peer().String(), chatJID, direction, phaseName(call.State()), time.Now().Unix(), video)
	}
	close(started)
	m.notify()
	return nil
}

func (m *Manager) current() (*meowcaller.Call, error) {
	if m == nil {
		return nil, errors.New("voip is not ready")
	}
	m.mu.Lock()
	call := m.call
	m.mu.Unlock()
	if call == nil {
		return nil, errors.New("no active call")
	}
	return call, nil
}

func (m *Manager) watch(call *meowcaller.Call, direction string, started <-chan struct{}) {
	// The peer can hang up both before and after an answer. The final reason
	// alone cannot distinguish those calls.
	var answered atomic.Bool
	var connectedAt atomic.Int64
	connected := func() {
		answered.Store(true)
		connectedAt.CompareAndSwap(0, time.Now().Unix())
	}
	if call.State() == meowcaller.CallPhaseActive {
		connected()
	}
	call.OnStateChange(func(phase meowcaller.CallPhase) {
		if phase == meowcaller.CallPhaseActive {
			connected()
		} else if phase == meowcaller.CallPhaseConnecting {
			answered.Store(true)
		}
		log.Printf("voip: call %s state %s", call.ID(), phaseName(phase))
		m.notify()
	})
	call.OnReady(func() {
		connected()
		log.Printf("voip: call %s media flowing", call.ID())
		m.mu.Lock()
		if m.call == call {
			m.mediaReady = true
		}
		m.mu.Unlock()
		go m.startLocalVideo(call, false)
		m.notify()
	})
	call.OnVideoState(func(st meowcaller.VideoState) {
		<-started // history/CallStarted must exist before an upgrade is persisted
		m.onVideoState(call, st)
	})
	call.OnEnd(func(reason string) {
		log.Printf("voip: call %s ended: %s", call.ID(), reason)
		hist := m.endCall(call)
		if hist != nil {
			state := "ended"
			if direction == "incoming" && !answered.Load() {
				state = "missed"
			}
			endedAt := time.Now().Unix()
			<-started
			hist.CallEnded(call.ID(), state, reason, connectedAt.Load(), endedAt)
		}
		m.notify()
	})
}

// onVideoState follows the peer's video state. A mid-call upgrade is
// accepted automatically and then the local camera is enabled too, so both
// sides exchange video. The call is marked video only once acceptance
// succeeds; reject/cancel rolls a voice call back to voice, stops the local
// camera, and resets the acceptance gate.
func (m *Manager) onVideoState(call *meowcaller.Call, st meowcaller.VideoState) {
	log.Printf("voip: call %s video state active=%v upgrade=%v orientation=%d", call.ID(), st.Active, st.Upgrade, st.Orientation)
	cancelUpgrade := st.Raw == signaling.VideoStateUpgradeReject || st.Raw == signaling.VideoStateUpgradeCancel
	// Hold histMu across the state decision and its history write so the
	// persisted flag follows decision order and cannot overwrite a later
	// rollback or the accept goroutine's success.
	m.histMu.Lock()
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		m.histMu.Unlock()
		return
	}
	accept := false
	var acceptGen uint64
	persist := 0 // +1 mark video, -1 roll back to voice, 0 unchanged
	stopCamera := false
	if cancelUpgrade {
		m.videoAccepting = false
		m.videoUpgradeGen++
		m.videoActive = false
		if m.video && !m.videoBase {
			m.video = false
			persist = -1
			stopCamera = !m.videoBase
		}
	} else {
		if st.Upgrade && !m.videoAccepting && !m.video {
			m.videoUpgradeGen++
			acceptGen = m.videoUpgradeGen
			m.videoAccepting = true
			accept = true
		}
		if !st.Upgrade || st.Active {
			m.videoActive = st.Active
		}
		if st.Active && !m.video {
			m.video = true
			persist = 1
		}
	}
	sink := m.videoSink
	hist := m.history
	m.mu.Unlock()
	if persist != 0 && hist != nil {
		if vh, ok := hist.(historyVideo); ok {
			vh.SetCallVideo(call.ID(), persist > 0)
		}
	}
	m.histMu.Unlock()
	if stopCamera {
		m.stopLocalVideo(call, true)
	}
	if accept {
		go func() {
			if err := acceptVideoFn(call); err != nil {
				log.Printf("voip: accept video upgrade %s: %v", call.ID(), err)
				m.histMu.Lock()
				m.mu.Lock()
				if m.call == call && m.videoAccepting && m.videoUpgradeGen == acceptGen {
					m.videoAccepting = false
					m.videoUpgradeGen++
				}
				m.mu.Unlock()
				m.histMu.Unlock()
				m.notify()
				return
			}
			upgraded := false
			m.histMu.Lock()
			m.mu.Lock()
			if m.call == call && m.videoAccepting && m.videoUpgradeGen == acceptGen {
				m.videoAccepting = false
				if !m.video {
					m.video = true
					upgraded = true
				}
			}
			h := m.history
			m.mu.Unlock()
			if upgraded && h != nil {
				if vh, ok := h.(historyVideo); ok {
					vh.SetCallVideo(call.ID(), true)
				}
			}
			m.histMu.Unlock()
			// startLocalVideo checks that the call is still current and
			// video was not rolled back in the meantime.
			go m.startLocalVideo(call, true)
			m.notify()
		}()
	}
	// Only camera-on stanzas carry a trustworthy device_orientation; state
	// stanzas such as stopped/upgrade often omit it, which meowcaller parses
	// as 0 and would otherwise reset a learned rotation.
	if sink != nil && (st.Active || (st.Upgrade && st.Orientation != 0)) {
		sink.SetSignalingOrientation(st.Orientation)
	}
	m.notify()
}

func (m *Manager) setFrame(call *meowcaller.Call, f VideoFrame) {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	m.frame = f
	m.frameSeq++
	m.mu.Unlock()
}

// endCall forgets call when it is the current one and closes its audio and
// video; it returns the history to record the end in.
func (m *Manager) endCall(call *meowcaller.Call) History {
	m.mu.Lock()
	hist := m.history
	var old *callMedia
	if m.call == call {
		old = m.clearLocked()
	}
	m.mu.Unlock()
	old.close()
	return hist
}

func (m *Manager) notify() {
	m.mu.Lock()
	fn := m.onChange
	call := m.call
	info := Info{State: "idle", InputID: m.inputID, OutputID: m.outputID}
	if call != nil {
		info = m.infoLocked(call)
	}
	m.mu.Unlock()
	if fn != nil {
		fn(info)
	}
}

func (m *Manager) infoLocked(call *meowcaller.Call) Info {
	return Info{
		ID:          call.ID(),
		Peer:        call.Peer().String(),
		ChatJID:     m.chatJID,
		Direction:   m.direction,
		State:       phaseName(call.State()),
		InputID:     m.inputID,
		OutputID:    m.outputID,
		Video:       m.video,
		VideoActive: m.videoActive,
		Muted:       m.muted,
	}
}

func phaseName(p meowcaller.CallPhase) string {
	switch p {
	case meowcaller.CallPhaseIdle:
		return "idle"
	case meowcaller.CallPhaseCalling:
		return "calling"
	case meowcaller.CallPhaseRinging:
		return "ringing"
	case meowcaller.CallPhaseConnecting:
		return "connecting"
	case meowcaller.CallPhaseActive:
		return "active"
	case meowcaller.CallPhaseEnded:
		return "ended"
	case meowcaller.CallPhaseWaitingRoom:
		return "waiting_room"
	default:
		return "unknown"
	}
}

// startAudio opens the microphone and the speaker for call (after Answer
// or Place, never before): from now on device picks switch them live.
func (m *Manager) startAudio(call *meowcaller.Call, hangupOnFail bool) {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	m.media = call
	ready := m.mediaReady
	m.mu.Unlock()
	if ready {
		go m.startLocalVideo(call, false)
	}
	go func() {
		if err := m.rewireMic(call); err != nil {
			log.Printf("voip: microphone: %v", err)
			if hangupOnFail {
				_ = call.Hangup()
				return
			}
			// Answered calls can still receive audio even without a
			// microphone; open the speaker and let a later input pick retry.
		}
		if err := m.rewireSpeaker(call); err != nil {
			log.Printf("voip: speaker: %v", err)
			if hangupOnFail {
				_ = call.Hangup()
			}
		}
	}()
}

func (m *Manager) rewireMicLogged(call *meowcaller.Call) {
	if err := m.rewireMic(call); err != nil {
		log.Printf("voip: microphone: %v", err)
	}
}

func (m *Manager) rewireSpeakerLogged(call *meowcaller.Call) {
	if err := m.rewireSpeaker(call); err != nil {
		log.Printf("voip: speaker: %v", err)
	}
}

// stillCurrent reports whether call is the current call and its audio
// was started.
func (m *Manager) stillCurrent(call *meowcaller.Call) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.call == call && m.media == call
}

func (m *Manager) rewireMic(call *meowcaller.Call) error {
	m.micMu.Lock()
	defer m.micMu.Unlock()
	if !m.stillCurrent(call) {
		return nil // never open the microphone before the call is answered
	}
	m.mu.Lock()
	id := m.inputID
	m.mu.Unlock()

	mic, err := openMicFn(id)
	if err != nil {
		return fmt.Errorf("open microphone: %w", err)
	}
	// Serialise the player swap with SetMuted so the muted flag and the
	// player state cannot disagree, and the new player is paused before
	// the engine can see it.
	m.audioMu.Lock()
	m.mu.Lock()
	if m.call != call || m.media != call {
		m.mu.Unlock()
		m.audioMu.Unlock()
		_ = mic.Close()
		return nil
	}
	oldMic, oldPlayer := m.mic, m.player
	muted := m.muted
	m.mic, m.player = nil, nil
	m.mu.Unlock()
	if oldPlayer != nil {
		oldPlayer.Stop()
	}
	if oldMic != nil {
		_ = oldMic.Close()
	}
	if ms, ok := mic.(muteableSource); ok {
		ms.SetMuted(muted)
	}
	player := meowcaller.NewPlayer()
	if muted {
		player.Play(mic)
		player.Pause()
	} else {
		player.Play(mic)
	}
	m.mu.Lock()
	if m.call != call || m.media != call {
		m.mu.Unlock()
		m.audioMu.Unlock()
		player.Stop()
		_ = mic.Close()
		return nil
	}
	m.mic, m.player = mic, player
	call.Subscribe(player) // Subscribe after Pause: a muted mic never plays
	m.mu.Unlock()
	m.audioMu.Unlock()
	m.notify()
	return nil
}

func (m *Manager) rewireSpeaker(call *meowcaller.Call) error {
	m.speakerMu.Lock()
	defer m.speakerMu.Unlock()
	if !m.stillCurrent(call) {
		return nil // never open the speaker before the call is answered
	}
	m.mu.Lock()
	id := m.outputID
	m.mu.Unlock()

	speaker, err := openSpeakerFn(id)
	if err != nil {
		return fmt.Errorf("open speaker: %w", err)
	}
	m.mu.Lock()
	if m.call != call || m.media != call {
		m.mu.Unlock()
		_ = speaker.Close()
		return nil
	}
	old := m.speaker
	m.speaker = speaker
	m.mu.Unlock()
	call.Receive(speaker)
	if old != nil {
		_ = old.Close()
	}
	m.mu.Lock()
	ended := m.speaker != speaker // the call ended meanwhile (endCall took it)
	m.mu.Unlock()
	if ended {
		call.Receive(nil)
		return nil
	}
	m.notify()
	return nil
}
