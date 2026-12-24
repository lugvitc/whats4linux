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

	mu           sync.Mutex // serializes per-call history transitions
	pendingVideo map[string]bool
	ended        map[string]uint64
	endedSeq     uint64
	endedOrder   []endedCall
}

const maxEndedCalls = 1024

type endedCall struct {
	id  string
	seq uint64
}

// markEndedLocked remembers that a call ended so late SetCallVideo callbacks
// cannot resurrect or rewrite it. The ring bounds memory in long sessions.
func (h *callHistory) markEndedLocked(id string) {
	if h.ended == nil {
		h.ended = map[string]uint64{}
	}
	h.endedSeq++
	h.ended[id] = h.endedSeq
	h.endedOrder = append(h.endedOrder, endedCall{id: id, seq: h.endedSeq})
	if len(h.endedOrder) > maxEndedCalls {
		old := h.endedOrder[0]
		h.endedOrder = h.endedOrder[1:]
		if h.ended[old.id] == old.seq {
			delete(h.ended, old.id)
		}
	}
}

func (h *callHistory) CallStarted(id, peer, chatJID, direction, state string, startedAt int64, video bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.s.CallStarted(id, peer, chatJID, direction, state, time.Unix(startedAt, 0), video); err != nil {
		h.log.Warnf("call history start %s: %v", id, err)
		delete(h.pendingVideo, id)
		return
	}
	delete(h.ended, id)
	if pending, ok := h.pendingVideo[id]; ok {
		delete(h.pendingVideo, id)
		if pending && !video {
			if err := h.s.SetCallVideo(id, true); err != nil {
				h.log.Warnf("call history video %s: %v", id, err)
			} else {
				video = true
			}
		}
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
		if h.saveLocalCall(m, true) {
			h.active.Store(id, m)
		}
	}
}

// SetCallVideo persists a mid-call video upgrade or rollback. An upgrade
// arriving before CallStarted is remembered and applied when the call row
// is created; an ended call's local message is never resurrected.
func (h *callHistory) SetCallVideo(id string, video bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ended := h.ended[id]; ended {
		return // the call already ended: keep the log and timeline consistent
	}
	if err := h.s.SetCallVideo(id, video); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if video {
				if h.pendingVideo == nil {
					h.pendingVideo = map[string]bool{}
				}
				h.pendingVideo[id] = true
			} else {
				delete(h.pendingVideo, id)
			}
			return
		}
		h.log.Warnf("call history video %s: %v", id, err)
		return
	}
	if !video {
		delete(h.pendingVideo, id)
	}
	if h.b == nil || h.b.st() != h.s {
		return
	}
	v, ok := h.active.Load(id)
	if !ok {
		return // ended or not started locally: never resurrect it
	}
	m := v.(model.Message)
	title, rest, _ := strings.Cut(m.Text, "\n")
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
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.s.CallEnded(id, state, reason, time.Unix(endedAt, 0)); err != nil {
		h.log.Warnf("call history end %s: %v", id, err)
		delete(h.pendingVideo, id)
		h.markEndedLocked(id)
		return
	}
	h.markEndedLocked(id)
	delete(h.pendingVideo, id)
	if v, ok := h.active.LoadAndDelete(id); ok && h.b != nil && h.b.st() == h.s {
		m := v.(model.Message)
		title, _, _ := strings.Cut(m.Text, "\n")
		if state == "missed" {
			m.Text = "Missed " + strings.ToLower(title) + "\nClick to call back"
		} else if connectedAt > 0 {
			m.Text = title + "\n" + callDuration(max(1, endedAt-connectedAt))
		} else {
			m.Text = title + "\nNo answer"
		}
		h.saveLocalCall(m, false)
	}
}

func (h *callHistory) saveLocalCall(m model.Message, started bool) bool {
	b := h.b
	done, err := b.op0()
	if err != nil {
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
// peer's canonical JID and the name comes from the contact store.
func (b *Backend) callFrom(info voip.Info) model.Call {
	c := model.Call{ID: info.ID, PeerJID: info.Peer, ChatJID: info.ChatJID, Direction: info.Direction,
		State: info.State, InputID: info.InputID, OutputID: info.OutputID,
		Video: info.Video, VideoActive: info.VideoActive, Muted: info.Muted,
		CameraOn: info.CameraOn, CameraError: info.CameraError, VideoError: info.VideoError}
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
	if strings.HasSuffix(target, "@g.us") {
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

// AnswerCall accepts the ringing incoming call. Offline errors match
// model.ErrOffline as for PlaceCall.
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) AnswerCall() error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	return markOffline(v.Answer())
}

// RejectCall declines the ringing incoming call. Offline errors match
// model.ErrOffline as for PlaceCall.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) RejectCall() error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	return markOffline(v.Reject())
}

// HangUp ends the current call (no-op without one).
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) HangUp() error {
	v := b.vp()
	if v == nil {
		return nil
	}
	return v.Hangup()
}

// SetCallMuted mutes or unmutes the local microphone of the current call.
// Performs audio I/O; never call it on the GTK main thread.
func (b *Backend) SetCallMuted(muted bool) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	err := v.SetMuted(muted)
	if errors.Is(err, voip.ErrNoActiveCall) {
		return fmt.Errorf("no active call: %w", model.ErrNotAllowed)
	}
	return err
}

// SetCallCamera starts or stops sending the local camera in the current
// call. Turning it on returns once it is on or cannot be: an error matching
// model.ErrNotAllowed means that there is no call, or that the other side did
// not accept to turn a voice call into a video call. That can take a while;
// turning it off ends such a wait and never waits itself. Performs device
// I/O; never call it on the GTK main thread.
func (b *Backend) SetCallCamera(on bool) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return cameraError(v.SetCamera(on))
}

func cameraError(err error) error {
	switch {
	case errors.Is(err, voip.ErrNoActiveCall):
		return fmt.Errorf("no active call: %w", model.ErrNotAllowed)
	case errors.Is(err, voip.ErrVideoDeclined):
		return fmt.Errorf("video not accepted: %w", model.ErrNotAllowed)
	}
	return err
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
