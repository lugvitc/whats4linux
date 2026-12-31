package voip

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/voip/echo"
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
	// MicError: no microphone could be opened, so nobody hears us.
	MicError bool `json:"mic_error"`
	// SpeakerError: no speaker works, so we hear nobody.
	SpeakerError bool `json:"speaker_error"`
	// InputLost and OutputLost: the chosen device went away, and the system's
	// default is used instead (InputID or OutputID is "").
	InputLost  bool `json:"input_lost"`
	OutputLost bool `json:"output_lost"`
	// EndReason says why the call is over, if there is more to say than that:
	// EndRefused and the constants beside it, EndMissed, EndNoConnection.
	EndReason string `json:"end_reason"`
	// EndedAt is when the call was over, by the server's clock; zero when it did
	// not say.
	EndedAt time.Time `json:"ended_at"`
	// Quality says how well the others are received: QualityWeak and the
	// constants beside it.
	Quality   string `json:"quality"`
	PeerMuted bool   `json:"peer_muted"` // in a call between two; else Person.Muted
	// PeerOnHold: in a call between two, they put it on hold.
	PeerOnHold bool `json:"peer_on_hold"`
	// HandRaised is our own hand in a group call.
	HandRaised bool `json:"hand_raised"`
	// Sharing: our video shows our screen. PeerSharing: theirs does; in a
	// group call Person.Sharing says it.
	Sharing     bool `json:"sharing"`
	PeerSharing bool `json:"peer_sharing"`
	// CameraStarting: the camera will be on in a moment, because the user asked
	// for it or because our screen is not shared in its place any more.
	CameraStarting bool `json:"camera_starting"`
	// Group is set in a group call only. There VideoActive says that at least
	// one camera is on, and VideoError nothing: see Person.
	Group *Group `json:"group"`
	// Second is somebody who calls while this call goes on.
	Second *Second `json:"second"`
	// Link is set in a call that we joined by its link (call_link.go).
	Link *LinkCall `json:"link"`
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

var errAnswered = errors.New("voip: the call was already answered")

// errLeft: no call begins after Leave.
var errLeft = errors.New("voip: closed")

type Manager struct {
	client    *meowcaller.Client
	wa        *whatsmeow.Client
	self      func() []types.JID // our own account, by phone number and by LID
	mu        sync.Mutex
	call      *meowcaller.Call
	player    *meowcaller.Player
	mic       meowcaller.AudioSource
	speaker   meowcaller.AudioSink
	direction string
	chatJID   string
	peer      string // "": the library's call says it
	inputID   string
	outputID  string
	cameraID  string // see SetCameraDevice
	onChange  func(Info)
	history   History
	// media is the call whose audio was started (answered or placed).
	// The microphone and speaker are opened only for it: a device picked
	// while a call still rings is stored and used when it is answered.
	media      *meowcaller.Call
	mediaReady bool // OnReady fired for the current call
	answering  bool // the current call is being answered, or was
	micFailed  bool // Info.MicError
	endReason  string
	endedAt    time.Time // Info.EndedAt
	elsewhere  bool      // another device of ours took or declined the current call
	status     callStatus
	connect    connectWatch
	// Whatever became of calls that were not answered here (unanswered.go).
	taken       takenCall
	missedEntry *missedEntry
	// missed records that the current call was not answered.
	missed func(reason string)
	record *callRecord // of the current call
	// Calls that ring while another one goes on (waiting.go): the first one is
	// Info.Second. taking is on its way from there to being the current call.
	waiting  []*waitingCall
	taking   *waitingCall
	onMissed func(Info)
	left     bool // Leave was called
	// micMu and speakerMu serialise the rewires of each device: two picks
	// racing would otherwise both install a device and leak one of them.
	micMu, speakerMu sync.Mutex
	// audioMu serialises player swaps with mute/unmute and device rewires.
	audioMu sync.Mutex
	// histMu orders video-state history writes with the state decisions
	// that produced them, and bg tracks background device rewires.
	histMu sync.Mutex
	bg     sync.WaitGroup

	// The devices of media, see audio_watch.go. inputID and outputID stay what
	// the user chose.
	speakerFailed bool
	inputLost     bool
	outputLost    bool
	audioOver     chan struct{} // closed when media ends
	echo          *echo.Canceller

	// video is the current call's inbound video sink; videoActive tracks
	// whether the peer is sending video; frame is the latest decoded frame.
	videoSink       *videoReceiver
	video           bool
	videoBase       bool
	videoActive     bool
	videoAccepting  bool
	videoUpgradeGen uint64
	videoFailed     bool // the peer's video cannot be decoded
	muted           bool
	frame           VideoFrame
	frameSeq        uint64

	// earlyVideo is the last video state of a voice call that was still
	// ringing; it counts once the call is answered.
	earlyVideo *meowcaller.VideoState

	// group is set while the current call is a group call (group.go). heard
	// are the newest group calls this device was told about.
	group    *groupCall
	pictures int // see SetPictures; 0: groupPictures
	heard    []*heardCall
	onNotice func(Notice)
	noticeMu sync.Mutex       // serializes the calls of onNotice; taken before mu
	joined   *meowcaller.Call // the voice chat we asked to be let into (voice_chat_join.go)

	asked    []*askedPerson // rung from within the current call (people.go)
	gestures gestures       // reactions and raised hands (gestures.go)

	// link is set while the current call is one that we joined by its link
	// (call_link.go), joining until such a call is the current one.
	link, joining *linkCall
	linkMu        sync.Mutex // one JoinLink at a time; taken before mu

	// Our own camera (camera_control.go). camera is the latest run of the
	// current call, cameraLive the one whose pictures go out.
	camera       *cameraRun
	cameraLive   *cameraRun
	cameraFailed bool
	cameraChosen bool          // SetCamera was used in this call
	cameraLast   chan struct{} // released of the latest run, of any call
	wireMu       sync.Mutex    // orders what the other side is told about our video
	changed      chan struct{} // see await

	// Shared screens (screen_control.go): ours, how many times the others were
	// told about it, and who else shares theirs. cameraAfter: the camera comes
	// on again when our screen goes.
	screen       *screenShare
	cameraAfter  bool
	shareChanges uint32
	peerShares   map[types.JID]bool

	// Mute states the peer was not told yet, and whether sendMutes runs.
	muteQueue   []muteState
	muteSending bool

	// notifications not delivered yet, and whether somebody delivers them.
	notifications []Info
	notifying     bool
}

// Seams (tests replace them): opening the audio devices, answering,
// rejecting and inspecting meowcaller calls.
var (
	openMicFn        = openMic
	openSpeakerFn    = openSpeaker
	answerFn         = answerCall
	rejectFn         = rejectCall
	hangupFn         = func(c *meowcaller.Call) error { return c.Hangup() }
	muteFn           = func(c *meowcaller.Call, muted bool) error { return c.SetMuted(muted) }
	callIsVideoFn    = func(c *meowcaller.Call) bool { return c.IsVideo() }
	callGroupStateFn = func(c *meowcaller.Call) (meowcaller.GroupCallState, bool) { return c.GroupState() }
	acceptVideoFn    = func(c *meowcaller.Call) error { return c.AcceptVideo() }
	callEndedFn      = func(c *meowcaller.Call) bool { return c.State() == meowcaller.CallPhaseEnded }
	engageFn         = (*Manager).engage
)

// answerCall accepts a ringing call; stray Answer calls are refused.
func answerCall(c *meowcaller.Call) error {
	if !waitsForAnswer(c) {
		return errors.New("voip: no ringing call to answer")
	}
	return c.Answer()
}

// rejectCall declines a ringing call; stray Reject calls are refused.
func rejectCall(c *meowcaller.Call) error {
	if !waitsForAnswer(c) {
		return errors.New("voip: no ringing call to reject")
	}
	return c.Reject()
}

// waitsForAnswer: an incoming call can be connecting before it is answered,
// when the relay for its media is known early.
func waitsForAnswer(c *meowcaller.Call) bool {
	st := c.State()
	return st == meowcaller.CallPhaseRinging || st == meowcaller.CallPhaseConnecting
}

func Attach(wa *whatsmeow.Client) *Manager {
	if wa == nil {
		return nil
	}
	m := &Manager{wa: wa, self: func() []types.JID { return []types.JID{wa.Store.GetJID(), wa.Store.GetLID()} }}
	// Before the library's own handler: when it asks about an offer we must
	// know the group already.
	wa.AddEventHandler(m.onCallEvent)
	m.client = meowcaller.NewClient(wa, meowcaller.WithOfferGate(func(o meowcaller.IncomingOffer) bool { return engageFn(m, o) }))
	// The library has no logger, so it fails silently if a whatsmeow update
	// broke its hook.
	if err := m.client.HookError(); err != nil {
		log.Printf("voip: calls cannot be placed: %v", err)
	}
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
	return m.start(ctx, target, video, func() (*meowcaller.Call, error) {
		return m.client.CallWithOptions(ctx, target, meowcaller.CallOptions{Video: video})
	})
}

// start makes the call that dial places the current one. chat is where it
// belongs.
func (m *Manager) start(ctx context.Context, chat string, video bool, dial func() (*meowcaller.Call, error)) error {
	if m == nil || m.client == nil {
		return errors.New("voip is not ready")
	}
	if err := m.ensureIdle(); err != nil {
		return err
	}
	call, err := dial()
	if err != nil {
		return err
	}
	if err := m.adopt(call, "outgoing", chat); err != nil {
		_ = hangupFn(call)
		return err
	}
	m.startCallCamera(call)
	m.startAudio(call, true)
	log.Printf("voip: placed call %s to %s (video %v)", call.ID(), chat, video)
	return nil
}

// namedLocked returns the current call if id is its ID, or "": nil means that
// the call is over which the user saw when they clicked. Whatever is done to a
// call begins with this, under the lock that also takes the call: another one
// may have become the current one since.
func (m *Manager) namedLocked(id string) *meowcaller.Call {
	if m.call == nil || callEndedFn(m.call) || id != "" && m.call.ID() != id {
		return nil
	}
	return m.call
}

// Answer answers the call id. If it waits it takes the place of the current one,
// which is ended or, if it only rings, waits in turn.
func (m *Manager) Answer(id string) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	call := m.namedLocked(id)
	if call != nil {
		m.mu.Unlock()
		return m.answerCurrent(call)
	}
	i := m.waitingIndexLocked(id)
	if i < 0 || m.taking != nil || m.left || callEndedFn(m.waiting[i].call) { // nothing is ended for it
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	w, before := m.takeWaitingLocked(i), m.call
	m.mu.Unlock()
	if err := m.takePlace(w, before); err != nil {
		return err
	}
	return m.answerCurrent(w.call)
}

func (m *Manager) answerCurrent(call *meowcaller.Call) error {
	if err := m.answer(call); err != nil {
		return err
	}
	m.startCallCamera(call)
	m.startAudio(call, false)
	log.Printf("voip: answered call %s", call.ID())
	m.notify()
	return nil
}

// answer accepts call. Meanwhile it does not stop ringing by itself.
func (m *Manager) answer(call *meowcaller.Call) error {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	if m.media == call || m.answering {
		m.mu.Unlock()
		return errAnswered
	}
	m.answering = true
	m.mu.Unlock()
	err := answerFn(call)
	if err != nil {
		m.mu.Lock()
		if m.call == call {
			m.answering = false
		}
		m.mu.Unlock()
	}
	return err
}

// Reject declines the call id, also if it waits.
func (m *Manager) Reject(id string) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	call := m.namedLocked(id)
	if call == nil {
		w := m.waitingLocked(id)
		if w == nil {
			m.mu.Unlock()
			return ErrNoActiveCall
		}
		w.over = EndRejected // its turn may come meanwhile, when nobody listens
		m.mu.Unlock()
		return m.rejectWaiting(w)
	}
	answered := m.media == call
	m.mu.Unlock()
	if answered {
		return errAnswered
	}
	if err := rejectFn(call); err != nil {
		return err
	}
	log.Printf("voip: rejected call %s", call.ID())
	return nil
}

// Hangup ends the call id. Without any call "" is no error.
func (m *Manager) Hangup(id string) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	call := m.namedLocked(id)
	m.mu.Unlock()
	switch {
	case call != nil:
		return hangupFn(call)
	case id == "":
		return nil
	}
	return ErrNoActiveCall
}

// muteState is what the peer of call is to be told about our microphone.
type muteState struct {
	call  *meowcaller.Call
	muted bool
}

// tellMutedLocked has the peer of call told that our microphone is muted, or no
// longer. It never waits for the network: sendMutes does, so that a stuck
// connection cannot keep the user from muting or unmuting again.
func (m *Manager) tellMutedLocked(call *meowcaller.Call, muted bool) {
	m.muteQueue = append(m.muteQueue, muteState{call, muted})
	if !m.muteSending {
		m.muteSending = true
		go m.sendMutes()
	}
}

// sendMutes sends the queued mute states one at a time and in order. A state
// that cannot be sent changes nothing here: we stay muted, or unmuted.
func (m *Manager) sendMutes() {
	for {
		m.mu.Lock()
		if len(m.muteQueue) == 0 {
			m.muteQueue = nil
			m.muteSending = false
			m.mu.Unlock()
			return
		}
		next := m.muteQueue[0]
		m.muteQueue = m.muteQueue[1:]
		over := m.call != next.call
		m.mu.Unlock()
		if over {
			continue
		}
		if err := muteFn(next.call, next.muted); err != nil {
			log.Printf("voip: announce that we are muted (%v): %v", next.muted, err)
		}
	}
}

// SetMuted mutes or unmutes the local microphone for the call id.
// While muted the player sends silence and keeps the relay alive; captured
// audio is discarded at the source so nothing stale is sent after unmute.
// The peer is told in the background; in a call that still rings, once it is
// answered (startAudio).
func (m *Manager) SetMuted(id string, muted bool) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.audioMu.Lock()
	m.mu.Lock()
	call := m.namedLocked(id)
	if call == nil {
		m.mu.Unlock()
		m.audioMu.Unlock()
		return ErrNoActiveCall
	}
	m.muted = muted
	if m.media == call {
		m.tellMutedLocked(call, muted)
	}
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
		devs.InputID, devs.OutputID = m.shownDevicesLocked()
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
	chat := peer
	_, group := callGroupStateFn(call)
	m.mu.Lock()
	if c := m.heardLocked(call.ID()); c != nil {
		group = true // also if the library knows nobody in it yet
		if c.group != "" {
			chat = c.group
		}
	}
	m.mu.Unlock()
	if err := m.adopt(call, "incoming", chat); err != nil {
		if group {
			// engage keeps group calls away during a call. One that gets here
			// all the same is left alone: rejecting it would stop the ringing
			// on the user's phone too.
			log.Printf("voip: ignoring group call %s: %v", call.ID(), err)
			return
		}
		log.Printf("voip: call %s waits: %v", call.ID(), err)
		m.letWait(call)
		return
	}
	log.Printf("voip: incoming call %s from %s (video %v, group %v)", call.ID(), peer, callIsVideoFn(call), group)
}

// callMedia owns the resources of one call so they can be detached from
// the manager and closed exactly once when that call ends or is replaced.
type callMedia struct {
	call    *meowcaller.Call
	player  *meowcaller.Player
	mic     meowcaller.AudioSource
	speaker meowcaller.AudioSink
	video   *videoReceiver
	camera  *cameraRun
	screen  *screenShare
	group   *groupCall
}

func (c *callMedia) close() {
	if c == nil {
		return
	}
	if c.call != nil {
		c.call.ReceiveVideo(nil)
		c.call.OnParticipantVideoFrame(nil)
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
	c.group.close()
	if c.camera != nil {
		<-c.camera.released // clearLocked stopped it
	}
	c.screen.wait()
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
		group:   m.group,
		screen:  m.clearScreenLocked(),
	}
	m.call = nil
	m.group = nil
	m.pictures = 0
	m.clearPeopleLocked()
	m.gestures.clearLocked()
	m.link = nil
	m.media = nil
	m.mediaReady = false
	m.answering = false
	m.micFailed = false
	m.clearAudioLocked()
	m.endReason = ""
	m.endedAt, m.elsewhere = time.Time{}, false
	m.status.clear()
	m.connect.clear()
	m.missed = nil
	m.record = nil
	m.player = nil
	m.mic = nil
	m.speaker = nil
	m.videoSink = nil
	if m.camera != nil {
		m.camera.stop(ErrNoActiveCall)
	}
	m.camera = nil
	m.cameraLive = nil
	m.cameraFailed = false
	m.cameraChosen = false
	m.earlyVideo = nil
	m.video = false
	m.videoBase = false
	m.videoActive = false
	m.videoAccepting = false
	m.videoUpgradeGen = 0
	m.videoFailed = false
	m.muted = false
	m.frame = VideoFrame{}
	m.frameSeq = 0
	m.direction = ""
	m.chatJID = ""
	m.peer = ""
	return old
}

// busyLocked: there is a call, or one of those who wait is about to be it.
func (m *Manager) busyLocked() bool {
	return m.taking != nil || m.call != nil && !callEndedFn(m.call)
}

func (m *Manager) ensureIdle() error {
	m.mu.Lock()
	if m.left {
		m.mu.Unlock()
		return errLeft
	}
	if m.busyLocked() {
		m.mu.Unlock()
		return errors.New("already in a call")
	}
	old := m.clearLocked()
	m.mu.Unlock()
	old.close()
	return nil
}

func (m *Manager) adopt(call *meowcaller.Call, direction, chatJID string) error {
	return m.adoptCall(call, direction, chatJID, nil)
}

// adoptWaiting is adopt for a call that waited: the history has it already.
func (m *Manager) adoptWaiting(w *waitingCall) error {
	return m.adoptCall(w.call, "incoming", w.peer, w)
}

func (m *Manager) adoptCall(call *meowcaller.Call, direction, chatJID string, waited *waitingCall) error {
	video := callIsVideoFn(call)
	if waited != nil {
		video = waited.video // the library's word changes with what the caller does
	}
	st, group := callGroupStateFn(call)
	m.mu.Lock()
	if m.left {
		m.mu.Unlock()
		return errLeft
	}
	if m.taking != waited || m.call != nil && !callEndedFn(m.call) {
		m.mu.Unlock()
		return errors.New("already in a call")
	}
	old := m.clearLocked()
	m.link = m.takeLinkLocked(call)
	group = group || m.link != nil // also while the library knows nobody in it
	record := newCallRecord()
	if waited != nil {
		record, m.endedAt, m.elsewhere = waited.record, waited.endedAt, waited.elsewhere
		m.earlyVideo = waited.earlyVideo
	}
	m.record = record
	peer := call.Peer().String()
	var sink *videoReceiver
	heard := m.heardLocked(call.ID())
	voiceChat := heard != nil && heard.VoiceChat
	if group || voiceChat { // the library may know nobody in it yet
		jid := ""
		if chatJID != peer {
			jid = chatJID
		}
		m.group = m.newGroupCall(st, jid, voiceChat)
		m.group.answered = direction == "incoming" || m.joined == call
		if direction == "outgoing" {
			peer = chatJID // the library names one of the people we call
		}
		if m.link != nil {
			peer = linkPeer(call.ID())
		}
	} else {
		sink = newVideoReceiver(func(f VideoFrame) { m.setFrame(call, f) }, func() { m.videoTrouble(call) })
	}
	m.call = call
	m.peer = peer
	m.direction = direction
	m.chatJID = chatJID
	m.videoSink = sink
	m.video = video
	m.videoBase = video
	m.videoActive = video && m.group == nil // there the pictures say it
	m.missed = func(reason string) { m.finishUnanswered(call, record, reason) }
	if direction == "incoming" && waited == nil {
		m.limitRingLocked(call)
	}
	hist := m.history
	m.mu.Unlock()
	old.close()
	if sink != nil {
		call.ReceiveVideo(sink)
	}
	call.OnParticipantVideoFrame(func(f meowcaller.ParticipantVideoFrame) { m.onPersonVideo(call, f) })
	// Install callbacks before doing disk I/O, but serialize the history
	// writes if the remote side hangs up while CallStarted is running.
	m.watch(call, direction, record)
	if waited != nil {
		m.notify()
		return nil
	}
	if hist != nil {
		if vh, ok := hist.(historyVoiceChat); ok && voiceChat {
			vh.MarkVoiceChat(call.ID())
		}
		hist.CallStarted(call.ID(), peer, chatJID, direction, phaseName(call.State()), time.Now().Unix(), video)
	}
	close(record.started)
	m.notify()
	return nil
}

func (m *Manager) watch(call *meowcaller.Call, direction string, record *callRecord) {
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
		m.letIn(call)
		m.notify()
	})
	call.OnReady(func() {
		connected()
		log.Printf("voip: call %s media flowing", call.ID())
		m.mediaFlows(call)
	})
	call.OnVideoState(func(st meowcaller.VideoState) {
		<-record.started // history/CallStarted must exist before an upgrade is persisted
		m.onVideoState(call, st)
	})
	// The library reports the people it knows of right here, before this
	// returns: waiting for started would be waiting for ourselves.
	call.OnGroupState(func(st meowcaller.GroupCallState) { m.onGroupState(call, st) })
	watchMutesFn(call, func(who types.JID, muted bool) { m.onFlag(call, &m.status.mutes, who, muted) })
	watchAcceptFn(call, func() { m.onAccepted(call) })
	watchHoldsFn(call, func(who types.JID, held bool) { m.onFlag(call, &m.status.holds, who, held) })
	m.watchGestures(call)
	call.OnScreenShare(func(st meowcaller.ScreenShareState) { m.onScreenShare(call, st) })
	call.OnEnd(func(reason string) {
		log.Printf("voip: call %s ended: %s", call.ID(), reason)
		m.noteEndReason(call, reason)
		m.noteLinkEnd(call, reason)
		if direction == "incoming" && !answered.Load() && !m.hasJoined(call) {
			m.noteMissed(call, reason)
			m.finishUnanswered(call, record, reason)
			return
		}
		endedAt := time.Now().Unix()
		if why := m.ownEndReason(call); why != "" {
			reason = why
		}
		m.finish(call, record.started, func(hist History) {
			record.end(hist, call.ID(), "ended", reason, connectedAt.Load(), endedAt)
		})
	})
}

// mediaFlows: the first sound of the peer arrived.
func (m *Manager) mediaFlows(call *meowcaller.Call) {
	m.mu.Lock()
	if m.call == call {
		m.mediaReady = true
		m.connect.clear()
		m.watchQualityLocked(call)
		m.wakeLocked()
	}
	m.mu.Unlock()
	m.tellCameraOff(call)
	m.notify()
}

// finish forgets the ended call and records it.
func (m *Manager) finish(call *meowcaller.Call, started <-chan struct{}, record func(History)) {
	if hist := m.endCall(call); hist != nil {
		<-started
		// A video change decided before endCall may still be on its way to
		// the history; none is decided after it.
		m.histMu.Lock()
		record(hist)
		m.histMu.Unlock()
	}
	m.notify()
	m.ringNext()
}

// onVideoState follows the peer's video state. A mid-call upgrade is accepted
// automatically, receive-only: their video shows, our camera stays as it is.
// The call is marked video only once acceptance succeeds, or when the peer
// accepts our own request; reject/cancel rolls a voice call back to voice,
// turns our camera off, and resets the acceptance gate.
func (m *Manager) onVideoState(call *meowcaller.Call, st meowcaller.VideoState) {
	log.Printf("voip: call %s video state active=%v upgrade=%v orientation=%d", call.ID(), st.Active, st.Upgrade, st.Orientation)
	cancelUpgrade := st.Raw == signaling.VideoStateUpgradeReject || st.Raw == signaling.VideoStateUpgradeCancel
	peerAccepts := st.Raw == signaling.VideoStateUpgradeAccept
	// Hold histMu across the state decision and its history write so the
	// persisted flag follows decision order and cannot overwrite a later
	// rollback or the accept goroutine's success.
	m.histMu.Lock()
	m.mu.Lock()
	if m.call != call || m.group != nil {
		// In a group call it does not say whose camera it is about:
		// onPersonVideo finds out.
		m.mu.Unlock()
		m.histMu.Unlock()
		if peerAccepts {
			m.tellCameraOff(call) // see below
		}
		return
	}
	if m.media != call && !m.videoBase {
		// Still ringing as a voice call: it stays one until it is answered.
		m.earlyVideo = &st
		m.mu.Unlock()
		m.histMu.Unlock()
		return
	}
	accept := false
	var acceptGen uint64
	persist := 0 // +1 mark video, -1 roll back to voice, 0 unchanged
	asked := m.cameraWantedLocked() && m.camera.asked
	if cancelUpgrade {
		m.videoAccepting = false
		m.videoUpgradeGen++
		m.videoActive = false
		if m.video && !m.videoBase {
			m.video = false
			persist = -1
		}
		if (asked || persist < 0) && m.cameraWantedLocked() {
			// Our own request was refused, or the video call is a voice
			// call again.
			m.camera.stop(ErrVideoDeclined)
		}
	} else {
		if st.Upgrade && !m.videoAccepting && !m.video {
			m.videoUpgradeGen++
			acceptGen = m.videoUpgradeGen
			m.videoAccepting = true
			accept = true
		}
		if st.Active || !st.Upgrade && !peerAccepts {
			m.videoActive = st.Active
			if !st.Active {
				m.videoFailed = false
			}
		}
		if asked && (peerAccepts || st.Active) {
			m.camera.asked = false
		}
		if (st.Active || peerAccepts && asked) && !m.video {
			m.video = true
			persist = 1
		}
	}
	m.wakeLocked()
	sink := m.videoSink
	hist := m.history
	m.mu.Unlock()
	if persist != 0 && hist != nil {
		if vh, ok := hist.(historyVideo); ok {
			vh.SetCallVideo(call.ID(), persist > 0)
		}
	}
	m.histMu.Unlock()
	if peerAccepts {
		// The library announces our video on every acceptance, also on one
		// nobody asked for.
		m.tellCameraOff(call)
	}
	if accept {
		go m.acceptVideo(call, acceptGen)
	}
	// Only camera-on stanzas carry a trustworthy device_orientation; state
	// stanzas such as stopped/upgrade often omit it, which meowcaller parses
	// as 0 and would otherwise reset a learned rotation.
	if sink != nil && (st.Active || (st.Upgrade && st.Orientation != 0)) {
		sink.SetSignalingOrientation(st.Orientation)
	}
	m.notify()
}

// acceptVideo answers the peer's upgrade request number gen. Our camera is
// not touched: turning it on is up to the user.
func (m *Manager) acceptVideo(call *meowcaller.Call, gen uint64) {
	err := acceptVideoFn(call)
	if err != nil {
		log.Printf("voip: accept video upgrade %s: %v", call.ID(), err)
	}
	m.histMu.Lock()
	m.mu.Lock()
	upgraded := false
	if m.call == call && m.videoAccepting && m.videoUpgradeGen == gen {
		m.videoAccepting = false
		if err != nil {
			m.videoUpgradeGen++
		} else if !m.video {
			m.video = true
			upgraded = true
		}
		m.wakeLocked()
	}
	hist := m.history
	m.mu.Unlock()
	if upgraded && hist != nil {
		if vh, ok := hist.(historyVideo); ok {
			vh.SetCallVideo(call.ID(), true)
		}
	}
	m.histMu.Unlock()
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
	recovered := m.videoFailed
	m.videoFailed = false
	m.mu.Unlock()
	if recovered {
		m.notifyAsync()
	}
}

// videoTrouble reports that the peer's video cannot be shown, until a frame
// arrives after all.
func (m *Manager) videoTrouble(call *meowcaller.Call) {
	m.mu.Lock()
	changed := m.call == call && !m.videoFailed
	if changed {
		m.videoFailed = true
	}
	m.mu.Unlock()
	if changed {
		m.notifyAsync()
	}
}

// endCall forgets call when it is the current one and closes its audio and
// video; it returns the history to record the end in.
func (m *Manager) endCall(call *meowcaller.Call) History {
	m.mu.Lock()
	hist := m.history
	var old *callMedia
	if m.call == call {
		m.leftVoiceChatLocked()
		old = m.clearLocked()
	}
	m.mu.Unlock()
	old.close()
	return hist
}

// notify reports the current state to the listener. States are delivered one
// at a time and in order: when another goroutine is delivering, it delivers
// this one too. (Called from inside the listener, notify only queues.)
func (m *Manager) notify() {
	if m.queueNotification() {
		m.deliverNotifications()
	}
}

// notifyAsync is notify for goroutines that a listener may wait for, such as
// the one that owns the camera: the listener is called on its own goroutine.
func (m *Manager) notifyAsync() {
	if m.queueNotification() {
		go m.deliverNotifications()
	}
}

// queueNotification queues the current state and reports whether the caller
// has to deliver it.
func (m *Manager) queueNotification() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := Info{State: "idle", InputID: m.inputID, OutputID: m.outputID}
	if m.call != nil {
		info = m.infoLocked(m.call)
	}
	m.notifications = append(m.notifications, info)
	if m.notifying {
		return false
	}
	m.notifying = true
	return true
}

func (m *Manager) deliverNotifications() {
	for {
		m.mu.Lock()
		if len(m.notifications) == 0 {
			m.notifications = nil
			m.notifying = false
			m.mu.Unlock()
			return
		}
		info, fn := m.notifications[0], m.onChange
		m.notifications = m.notifications[1:]
		m.mu.Unlock()
		if fn != nil {
			fn(info)
		}
	}
}

func (m *Manager) infoLocked(call *meowcaller.Call) Info {
	peer := m.peer
	if peer == "" {
		peer = call.Peer().String()
	}
	group := m.group.infoLocked()
	active := m.videoActive
	if group != nil {
		active = len(m.group.video)+len(m.group.more) > 0
		m.markSharesLocked(group.People)
	}
	camera, screen := m.liveLocked()
	info := m.audioInfoLocked(Info{
		ID:          call.ID(),
		Peer:        peer,
		ChatJID:     m.chatJID,
		Direction:   m.direction,
		State:       phaseName(call.State()),
		Video:       m.video,
		VideoActive: active,
		Muted:       m.muted,
		CameraOn:    camera,
		CameraError: m.cameraFailed,
		VideoError:  m.videoFailed,
		MicError:    m.micFailed,
		EndReason:   m.endReason,
		EndedAt:     m.endedAt,
		HandRaised:  m.gestures.raised,
		Sharing:     screen,
		PeerSharing: group == nil && len(m.peerShares) > 0,
		Group:       group,
		Link:        m.link.infoLocked(),
		Second:      m.secondLocked(),

		CameraStarting: m.cameraStartsLocked(),
	})
	m.addStatusLocked(&info)
	return info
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
// or Place, never before): from now on device picks switch them live. Without a
// microphone the call goes on: the user is told, can listen and pick another
// one. Without a speaker it does only if it was answered (needSpeaker false).
func (m *Manager) startAudio(call *meowcaller.Call, needSpeaker bool) {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	m.media = call
	if m.muted { // while it rang; the library announces only outgoing calls
		m.tellMutedLocked(call, true)
	}
	m.watchDevicesLocked(call)
	m.watchAloneLocked(call)
	m.watchConnectLocked(call)
	early := m.earlyVideo
	m.earlyVideo = nil
	m.wakeLocked()
	m.mu.Unlock()
	m.tellCameraOff(call)
	if early != nil {
		m.onVideoState(call, *early)
	}
	go func() {
		m.rewireMicLogged(call)
		if err := m.rewireSpeaker(call); err != nil {
			log.Printf("voip: speaker: %v", err)
			if needSpeaker {
				m.mu.Lock()
				if m.call == call {
					m.endReason = EndNoSpeaker
				}
				m.mu.Unlock()
				_ = hangupFn(call)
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

// rewireMic opens the microphone that the user chose for call.
func (m *Manager) rewireMic(call *meowcaller.Call) error {
	changed, err := m.switchMic(call, switchChosen, nil)
	if changed {
		m.notify()
	}
	return err
}

// rewireSpeaker opens the speaker that the user chose for call.
func (m *Manager) rewireSpeaker(call *meowcaller.Call) error {
	changed, err := m.switchSpeaker(call, switchChosen, nil)
	if changed {
		m.notify()
	}
	return err
}
