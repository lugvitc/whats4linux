package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// callHistory adapts the store to voip.History (which has no error
// returns and uses unix seconds): failures are logged.
type callHistory struct {
	s      *store.Store
	log    waLog.Logger
	b      *Backend
	active sync.Map // call ID -> started chat row; callbacks may arrive on different goroutines
	voice  sync.Map // the IDs of voice chats, until they end

	endedMu sync.Mutex
	ended   []model.Message // the started rows of the calls that ended last (takeRow)
}

const voiceChatTitle = "Voice chat"

// MarkVoiceChat says that the call CallStarted reports next is a voice chat.
func (h *callHistory) MarkVoiceChat(id string) { h.voice.Store(id, true) }

func (h *callHistory) CallStarted(id, peer, chatJID, direction, state string, startedAt int64, video bool) {
	if err := h.s.CallStarted(id, peer, chatJID, direction, state, time.Unix(startedAt, 0), video); err != nil {
		h.log.Warnf("call history start %s: %v", id, err)
		return
	}
	if h.b != nil && h.b.st() == h.s && chatJID != "" {
		if j, err := types.ParseJID(chatJID); err == nil {
			chatJID = h.b.canon(j).String()
		}
		title := "Voice call"
		if video {
			title = "Video call"
		}
		m := model.Message{ID: "call-log:" + id, ChatID: chatJID, At: time.Unix(startedAt, 0),
			Kind: model.KindCall, FromMe: direction == model.CallOutgoing, Status: model.StatusSent,
			Text: title + "\nCalling"}
		if direction == model.CallIncoming {
			m.Text = title + "\nRinging"
		}
		if _, ok := h.voice.Load(id); ok {
			m.Text = voiceChatTitle + "\nIn progress"
		}
		if h.saveLocalCall(m, true) {
			h.active.Store(id, m)
		}
	}
}

// SetCallVideo persists a mid-call video upgrade or rollback. The manager
// calls it only between CallStarted and CallEnded of the same call.
func (h *callHistory) SetCallVideo(id string, video bool) {
	if err := h.s.SetCallVideo(id, video); err != nil {
		h.log.Warnf("call history video %s: %v", id, err)
		return
	}
	v, ok := h.active.Load(id)
	if !ok || h.b == nil || h.b.st() != h.s {
		return
	}
	m := v.(model.Message)
	title, rest, _ := strings.Cut(m.Text, "\n")
	if title == voiceChatTitle {
		return // stays one, whatever people show in it
	}
	want := "Voice call"
	if video {
		want = "Video call"
	}
	if title != want {
		m.Text = want + "\n" + rest
		if h.saveLocalCall(m, false) {
			h.active.Store(id, m)
		}
	}
}

func (h *callHistory) CallEnded(id, state, reason string, connectedAt, endedAt int64) {
	h.voice.Delete(id)
	if err := h.s.CallEnded(id, state, reason, time.Unix(endedAt, 0)); err != nil {
		h.log.Warnf("call history end %s: %v", id, err)
		return
	}
	if m, ok := h.takeRow(id); ok && h.b != nil && h.b.st() == h.s {
		title, _, _ := strings.Cut(m.Text, "\n")
		voiceChat := title == voiceChatTitle
		elsewhere := endedElsewhere(reason, voiceChat)
		switch {
		case connectedAt <= 0 && elsewhere != "":
			m.Text = title + "\n" + elsewhere
		case connectedAt <= 0 && !m.FromMe && (reason == voip.EndRejected || reason == voip.EndHangup && !voiceChat): // here
			m.Text = title + "\nDeclined"
		case voiceChat && state == "missed":
			m.Text = "Missed voice chat\nNot joined" // there may be nothing to call back
		case voiceChat && callNeverBegan(reason), reason == voip.EndNoConnection:
			m.Text = title + "\nFailed"
		case voiceChat && connectedAt <= 0:
			m.Text = title + "\nNobody joined"
		case state == "missed", connectedAt <= 0 && !m.FromMe: // or they were gone as we answered
			m.Text = "Missed " + strings.ToLower(title) + "\nClick to call back"
		case connectedAt > 0:
			m.Text = title + "\n" + callDuration(max(1, endedAt-connectedAt))
		default:
			m.Text = title + "\nNo answer"
		}
		h.saveLocalCall(m, false)
	}
}

// callNeverBegan: the call failed, rather than that nobody came.
func callNeverBegan(reason string) bool {
	return strings.HasPrefix(reason, "server:") || reason == voip.EndNoReply || reason == voip.EndNoSpeaker
}

func (h *callHistory) saveLocalCall(m model.Message, started bool) bool {
	b := h.b
	done, err := b.op0()
	// Quitting ends the call, when no operation begins any more but the stores
	// are still open: without this its row would ring, or go on, for ever.
	quitting := errors.Is(err, ErrClosed) && !started
	if err != nil && !quitting {
		return false
	}
	defer done()
	if b.st() != h.s || m.ChatID == "" || m.At.IsZero() {
		return false
	}
	b.prepareChat(m.ChatID)
	if started {
		var inserted bool
		m.Seq, inserted, err = b.st().SaveMessageIfAbsent(m)
		if !inserted && err == nil {
			return false
		}
	} else {
		m.Seq, err = b.st().SaveMessageSeq(m)
	}
	if err != nil {
		b.log.Warnf("save local call %s/%s: %v", m.ChatID, m.ID, err)
		return false
	}
	if started {
		// Finishing a call only edits the row. Touching the chat again can
		// replace the preview of a newer message sent in the same second.
		b.warnIf(b.touchChat(m, false), "touch local call", m)
		b.publish(model.Event{Type: model.EventNewMessage, ChatID: m.ChatID, Message: &m})
	} else {
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: m.ChatID, MessageIDs: []string{m.ID}, Message: &m})
	}
	b.publishChatUpdate(m.ChatID)
	return true
}

// callFrom resolves a voip state into the UI's model.Call: the chat is the
// peer's canonical JID and the name comes from the contact store. A group call
// has the group's chat and name.
func (b *Backend) callFrom(info voip.Info) model.Call {
	c := model.Call{ID: info.ID, PeerJID: info.Peer, ChatJID: info.ChatJID, Direction: info.Direction,
		State: info.State, InputID: info.InputID, OutputID: info.OutputID,
		Video: info.Video, VideoActive: info.VideoActive, Muted: info.Muted,
		CameraOn: info.CameraOn, CameraStarting: info.CameraStarting, CameraError: info.CameraError, VideoError: info.VideoError,
		MicError: info.MicError, SpeakerError: info.SpeakerError, InputLost: info.InputLost, OutputLost: info.OutputLost,
		EndReason: b.callEndReason(info), Quality: info.Quality, PeerMuted: info.PeerMuted, PeerOnHold: info.PeerOnHold, HandRaised: info.HandRaised}
	if info.Second != nil {
		c.Second = b.secondCall(*info.Second)
	}
	c.Sharing, c.PeerSharing = info.Sharing, info.PeerSharing
	if info.Group != nil {
		c.Group = b.callGroup(info)
		if info.Link != nil {
			return b.linkCall(c, info.Link)
		}
		if info.Group.JID != "" {
			c.Name = b.storedName(info.Group.JID)
			return c
		}
	}
	raw := info.ChatJID
	if raw == "" {
		raw = info.Peer
	}
	if j, err := types.ParseJID(raw); err == nil && !j.IsEmpty() {
		canonical := b.canon(j)
		c.ChatJID = canonical.String()
		if cs := b.contactStore(); cs != nil {
			if ci, err := cs.GetContact(b.ctx, canonical); err == nil {
				c.Name = contactName(ci)
			}
			if c.Name == "" && canonical != j.ToNonAD() {
				if ci, err := cs.GetContact(b.ctx, j.ToNonAD()); err == nil {
					c.Name = contactName(ci)
				}
			}
		}
	}
	return c
}

// emitCall publishes a voip state change.
func (b *Backend) emitCall(info voip.Info) {
	c := b.callFrom(info)
	b.publish(model.Event{Type: model.EventCall, Call: &c})
}

// callOnline returns nil when the account is logged in and connected,
// else ErrNotReady (wrapped; it matches model.ErrOffline) or ErrClosed.
func (b *Backend) callOnline() error {
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	if !c.IsConnected() {
		return fmt.Errorf("%w: calls need a connection", ErrNotReady)
	}
	return nil
}

// PlaceCall starts a voice call to target (a user JID). Not logged in,
// disconnected, or a call signalling error caused by a lost connection or
// a timeout match errors.Is(err, model.ErrOffline).
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) PlaceCall(ctx context.Context, target string) error {
	return b.placeCall(ctx, target, false)
}

// PlaceVideoCall starts a video call to target (a user JID). Errors match
// PlaceCall. Performs network and audio I/O; never call it on the GTK
// main thread.
func (b *Backend) PlaceVideoCall(ctx context.Context, target string) error {
	return b.placeCall(ctx, target, true)
}

func (b *Backend) placeCall(ctx context.Context, target string, video bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	if strings.HasSuffix(target, "@g.us") { // PlaceGroupCall says whom to call
		return fmt.Errorf("group calls: %w", model.ErrUnsupported)
	}
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	place := v.Place
	if video {
		place = v.PlaceVideo
	}
	return markOffline(place(ctx, target))
}

// Seams (the tests replace them).
var (
	answerCall    = (*voip.Manager).Answer
	rejectCall    = (*voip.Manager).Reject
	hangUpCall    = (*voip.Manager).Hangup
	setMuted      = (*voip.Manager).SetMuted
	setCamera     = (*voip.Manager).SetCamera
	setScreen     = (*voip.Manager).SetScreen
	setPictures   = (*voip.Manager).SetPictures
	ringingOnline = (*Backend).callOnline
)

// AnswerCall accepts the call id, which rings or waits. Offline errors match
// model.ErrOffline as for PlaceCall; without such a call model.ErrNotAllowed.
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) AnswerCall(id string) error { return b.withRinging(id, answerCall) }

// RejectCall declines the call id, which rings or waits. Errors match
// AnswerCall.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) RejectCall(id string) error { return b.withRinging(id, rejectCall) }

func (b *Backend) withRinging(id string, do func(*voip.Manager, string) error) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := ringingOnline(b); err != nil {
		return err
	}
	return noCallError(markOffline(do(v, id)))
}

// noCallError is err for the UI: the call it named is over, or there is none.
func noCallError(err error) error {
	if errors.Is(err, voip.ErrNoActiveCall) {
		return fmt.Errorf("no such call any more: %w", model.ErrNotAllowed)
	}
	return err
}

// leaveCall ends the current call of an account that goes away. (A variable for
// the tests.)
var leaveCall = (*voip.Manager).Leave

// HangUp ends the call id. With "" that is the current one, if there is one;
// else an error matches model.ErrNotAllowed when the call is over.
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) HangUp(id string) error {
	v := b.vp()
	if v == nil {
		return nil
	}
	return noCallError(hangUpCall(v, id))
}

// SetCallMuted mutes or unmutes the local microphone of the call id.
// Performs audio I/O; never call it on the GTK main thread.
func (b *Backend) SetCallMuted(id string, muted bool) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return noCallError(setMuted(v, id, muted))
}

// SetCallCamera starts or stops sending the local camera in the call id.
// Turning it on returns once it is on or cannot be: an error matching
// model.ErrNotAllowed means that there is no call, or that the other side did
// not accept to turn a voice call into a video call; one matching
// model.ErrUnsupported that this is a group voice call, which stays one. That
// can take a while; turning it off ends such a wait and never waits itself.
// Performs device I/O; never call it on the GTK main thread.
func (b *Backend) SetCallCamera(id string, on bool) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return cameraError(setCamera(v, id, on))
}

func cameraError(err error) error {
	switch {
	case errors.Is(err, voip.ErrVideoDeclined):
		return fmt.Errorf("video not accepted: %w", model.ErrNotAllowed)
	case errors.Is(err, voip.ErrGroupVoice):
		return fmt.Errorf("video in a group voice call: %w", model.ErrUnsupported)
	}
	return noCallError(err)
}

// CallVideo returns the latest decoded inbound video frame and its
// sequence number (0 when none has arrived). Only reads memory, so it
// skips the session operation path used by blocking/media operations.
func (b *Backend) CallVideo() (model.VideoFrame, uint64) {
	v := b.vp()
	if v == nil {
		return model.VideoFrame{}, 0
	}
	f, seq := v.Frame()
	return model.VideoFrame{Data: f.Data, Width: f.Width, Height: f.Height}, seq
}

// CurrentCall returns the current call state (State "idle" without one).
func (b *Backend) CurrentCall() model.Call {
	done, opErr := b.op0()
	if opErr != nil {
		return model.Call{State: "idle"}
	}
	defer done()
	v := b.vp()
	if v == nil {
		return model.Call{State: "idle"}
	}
	return b.callFrom(v.Info())
}

// AudioDevices lists the capture and playback devices.
func (b *Backend) AudioDevices() (voip.AudioDevices, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return voip.AudioDevices{}, opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return voip.ListAudioDevices()
	}
	return v.Devices()
}

// SetAudioInput selects the microphone for calls.
func (b *Backend) SetAudioInput(id string) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return v.SetInput(id)
}

// SetAudioOutput selects the speaker for calls.
func (b *Backend) SetAudioOutput(id string) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return v.SetOutput(id)
}

// CallHistory returns recorded calls, newest first ("" = all chats).
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) CallHistory(chatID string, limit int) ([]store.Call, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	return b.st().Calls(chatID, limit)
}

var _ model.CallLog = (*Backend)(nil)
var _ model.CallVideoService = (*Backend)(nil)

func (b *Backend) DeleteCalls(ids []string, all bool) error {
	done, err := b.op0()
	if err != nil {
		return err
	}
	defer done()
	return b.st().DeleteCalls(ids, all)
}

func (b *Backend) CallFavorites() ([]string, error) {
	done, err := b.op0()
	if err != nil {
		return nil, err
	}
	defer done()
	return b.st().CallFavorites()
}

func (b *Backend) SetCallFavorite(jid string, favorite bool) error {
	done, err := b.op0()
	if err != nil {
		return err
	}
	defer done()
	return b.st().SetCallFavorite(jid, favorite)
}
