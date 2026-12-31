package voip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// Joining a voice chat that was only announced to us. Its announcement cannot be
// accepted (error 403): the library asks the server to let us in first, as
// WhatsApp Web does. Nobody has seen the real server answer that yet.

// EndJoinRefused is the EndReason of a voice chat that WhatsApp let us into and
// then did not.
const EndJoinRefused = "join_refused"

// joinTimeout is the library's reason for the end of a joined voice chat that
// never got any media.
const joinTimeout = "join_timeout"

var (
	ErrVoiceChatOver    = errors.New("voip: the voice chat is over")
	ErrVoiceChatRefused = errors.New("voip: WhatsApp did not let us into the voice chat")
)

// Variables for the tests.
var (
	joinVoiceChatFn = func(ctx context.Context, c *meowcaller.Client, id string) (*meowcaller.Call, error) {
		return c.JoinVoiceChat(ctx, id)
	}
	// rungMeanwhileFor is how long after the library a call that rings may
	// reach us.
	rungMeanwhileFor = 3 * time.Second
	// unheardEnd is how long the library may take to report an end.
	unheardEnd = time.Second
)

// JoinVoiceChat joins the running voice chat id of the WhatsApp group, whether
// somebody in it rings us or not. It is a call like one that was answered.
func (m *Manager) JoinVoiceChat(ctx context.Context, group, id string) error {
	if m == nil || m.client == nil {
		return errors.New("voip is not ready")
	}
	if ours, err := m.answerVoiceChat(id); ours {
		return err
	}
	m.mu.Lock()
	c := m.heardLocked(id)
	known := c != nil && c.VoiceChat && !c.ended && c.group == group
	m.mu.Unlock()
	if !known {
		return ErrVoiceChatOver
	}
	if err := m.ensureIdle(); err != nil {
		return err
	}
	call, err := joinVoiceChatFn(ctx, m.client, id)
	if errors.Is(err, meowcaller.ErrVoiceChatJoined) {
		return m.answerRungMeanwhile(ctx, id)
	}
	if err != nil {
		return m.joinFailed(c, err)
	}
	if err = m.enterVoiceChat(ctx, call, group); err != nil {
		_ = hangupFn(call)
		return err
	}
	log.Printf("voip: joined voice chat %s", id)
	return nil
}

// enterVoiceChat makes the voice chat that let us in the current call.
func (m *Manager) enterVoiceChat(ctx context.Context, call *meowcaller.Call, group string) error {
	if err := ctx.Err(); err != nil { // called off meanwhile
		return err
	}
	m.mu.Lock()
	m.joined = call
	m.mu.Unlock()
	direction := "incoming"
	if m.isSelf(call.Peer()) { // we started it, and left it since
		direction = "outgoing"
	}
	if err := m.adopt(call, direction, group); err != nil {
		return err
	}
	m.startAudio(call, false)
	m.notify()
	if callEndedFn(call) {
		time.AfterFunc(unheardEnd, func() { m.endUnheard(call) })
	}
	return nil
}

// hasJoined tells whether call is a voice chat that we asked to be let into, so
// that nobody can say that we missed it.
func (m *Manager) hasJoined(call *meowcaller.Call) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.joined == call
}

// endUnheard forgets a call that ended before we listened for its end.
func (m *Manager) endUnheard(call *meowcaller.Call) {
	m.mu.Lock()
	over := m.call != call
	m.mu.Unlock()
	if over {
		return
	}
	started := make(chan struct{})
	close(started)
	m.finish(call, started, func(h History) { h.CallEnded(call.ID(), "ended", "", 0, time.Now().Unix()) })
}

// answerVoiceChat answers the voice chat id if it rings here. ours tells whether
// it is our current call at all: then there is nothing to join.
func (m *Manager) answerVoiceChat(id string) (ours bool, err error) {
	m.mu.Lock()
	call := m.call
	if call == nil || call.ID() != id || callEndedFn(call) {
		m.mu.Unlock()
		return false, nil
	}
	answered := m.media == call || m.answering
	m.mu.Unlock()
	if answered {
		return true, nil
	}
	return true, m.Answer(id)
}

// answerRungMeanwhile answers the voice chat that began to ring while we asked
// to be let in. The library knows of it a moment before we do.
func (m *Manager) answerRungMeanwhile(ctx context.Context, id string) error {
	look := time.NewTicker(10 * time.Millisecond)
	defer look.Stop()
	late := time.After(rungMeanwhileFor)
	for {
		if ours, err := m.answerVoiceChat(id); ours {
			return err
		}
		select {
		case <-look.C:
		case <-late:
			return meowcaller.ErrVoiceChatJoined
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// joinFailed says why we did not get into the voice chat c. One that is over is
// over for everybody who was told of it.
func (m *Manager) joinFailed(c *heardCall, err error) error {
	var refused *meowcaller.VoiceChatRefusedError
	switch {
	case errors.As(err, &refused) && refused.Code != "404":
		log.Printf("voip: WhatsApp did not let us into voice chat %s (%s)", c.id, refused.Code)
		return fmt.Errorf("%w (%s)", ErrVoiceChatRefused, refused.Code)
	case refused != nil || errors.Is(err, meowcaller.ErrVoiceChatOver):
		// By the server's clock, which ours may not agree with: whoever rings
		// us from it later starts it anew.
		m.noteEnd(c.id, c.At)
		return ErrVoiceChatOver
	}
	return fmt.Errorf("join the voice chat: %w", err)
}

// placeLargeVoiceChat starts a voice chat in a group with more members than an
// offer can name. The library sends a hash of them instead, so it needs them
// all; nobody is left out, reachable or not.
func (m *Manager) placeLargeVoiceChat(ctx context.Context, group string, members []string) error {
	return m.start(ctx, group, false, func() (*meowcaller.Call, error) {
		call, err := placeGroupFn(ctx, m.client, members, meowcaller.GroupCallOptions{GroupJID: group, VoiceChat: true})
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil { // called off meanwhile
			_ = hangupFn(call)
			return nil, ctx.Err()
		}
		m.rememberVoiceChat(call, group)
		return call, nil
	})
}
