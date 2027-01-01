package fake

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.VoiceChatJoinService = (*Backend)(nil)

// openVoiceChat is a voice chat that SimulateVoiceChat announced, or our own
// that we left (caller is selfJID).
type openVoiceChat struct{ group, caller string }

// JoinVoiceChat joins a voice chat that SimulateVoiceChat announced, or that we
// left: connecting, then active a StatusStep later, the others following as in
// our own.
func (b *Backend) JoinVoiceChat(ctx context.Context, group, callID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasSuffix(group, "@g.us") {
		return fmt.Errorf("fake: %q is not a group: %w", group, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return err
	}
	v, ok := b.group.open[callID]
	switch {
	case !ok || v.group != group:
		return fmt.Errorf("fake: %w", model.ErrVoiceChatOver)
	case b.callBusyLocked() && b.call.ID == callID:
		if b.call.State != model.CallStateRinging {
			return nil
		}
	case b.callBusyLocked():
		return fmt.Errorf("fake: a call is in progress: %w", model.ErrNotAllowed)
	case b.group.joinRefused:
		return fmt.Errorf("fake: %w", model.ErrVoiceChatRefused)
	default:
		b.voiceChatOfLocked(group, v.caller)
	}
	b.setCallLocked(model.CallStateConnecting)
	b.walkCallLocked(callID, model.CallStateActive)
	return nil
}

// SimulateVoiceChatJoinRefused has WhatsApp let us into the voice chats of
// others only when somebody in them rings us, or (false) at once.
func (b *Backend) SimulateVoiceChatJoinRefused(refused bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.group.joinRefused = refused
}

// voiceChatOfLocked sets up the current call as the voice chat that caller is
// in, with the ID it was announced by. Caller holds b.mu.
func (b *Backend) voiceChatOfLocked(group, caller string) {
	peer, dir, who := caller, model.CallIncoming, []string{caller}
	if caller == selfJID {
		peer, dir, who = group, model.CallOutgoing, nil
	}
	for _, m := range b.members[group] {
		if m.JID != selfJID && m.JID != caller {
			who = append(who, m.JID)
		}
	}
	b.newGroupCallLocked(group, peer, dir, false, who)
	for id, v := range b.group.open {
		if v.group == group {
			b.call.ID = id
		}
	}
	b.voiceChatLocked()
	b.setPersonLocked(0, func(p *model.CallPerson) { p.State = model.CallPersonJoined })
}

// leaveVoiceChatLocked: we go out of the current call. If it is a voice chat with
// others in it, it goes on, and the UI is told so. Caller holds b.mu.
func (b *Backend) leaveVoiceChatLocked() {
	c := b.call
	if c.Group == nil || !c.Group.VoiceChat || c.State == model.CallStateRinging || c.Group.Joined() == 0 {
		return
	}
	n := model.CallNotice{CallID: c.ID, ChatJID: c.ChatJID, Name: c.Name, Group: true, VoiceChat: true, Left: true}
	if v, ok := b.group.open[c.ID]; ok && v.caller != selfJID {
		n.Caller = b.callPersonNameLocked(v.caller)
	} else {
		b.noteVoiceChatLocked(n, selfJID)
	}
	b.emitLocked(model.Event{Type: model.EventCallNotice, CallNotice: &n})
}

// noteVoiceChatLocked keeps the voice chat n as the one to join in its group, or
// ends it, for us too. Caller holds b.mu.
func (b *Backend) noteVoiceChatLocked(n model.CallNotice, caller string) {
	if !n.Over {
		if b.group.open == nil {
			b.group.open = map[string]openVoiceChat{}
		}
		maps.DeleteFunc(b.group.open, func(_ string, v openVoiceChat) bool { return v.group == n.ChatJID })
		b.group.open[n.CallID] = openVoiceChat{group: n.ChatJID, caller: caller}
		return
	}
	delete(b.group.open, n.CallID)
	if b.callBusyLocked() && b.call.ID == n.CallID {
		b.setCallLocked(model.CallStateEnded)
		b.walkCallLocked(n.CallID, model.CallStateIdle)
	}
}
