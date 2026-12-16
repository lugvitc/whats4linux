package gtkui

import (
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Keep transient activity separate from the last message, unread state and
// sort key. A single timer covers all chats, including rows scrolled away.
func (s *Sidebar) applyTyping(ev model.Event) {
	id := eventChatID(ev)
	state := s.typing[id]
	now := s.now()
	var changed bool
	switch ev.Type {
	case model.EventTyping:
		if ev.SenderID == "" || sameUser(ev.SenderID, s.c.host().SelfJID()) {
			return
		}
		if state == nil {
			chat, ok := s.list.chat(id)
			if !ok || !ev.Typing {
				return
			}
			if s.typing == nil {
				s.typing = make(map[string]*view.TypingState)
			}
			state = &view.TypingState{Group: chat.Kind == model.ChatGroup}
			s.typing[id] = state
		}
		changed = state.Apply(ev, now)
	case model.EventNewMessage:
		if state == nil || ev.Message == nil || ev.Message.FromMe {
			return
		}
		changed = state.Stop(ev.Message.SenderID)
	}
	if changed {
		s.refreshTyping(id, now)
	}
	// Refreshes can only extend an existing deadline. An early wake-up
	// after a refresh simply schedules the next remaining expiry.
	s.armTypingTimer(now)
}

func (s *Sidebar) refreshTyping(id string, now time.Time) {
	if _, active := s.typing[id].NextExpiry(now); !active {
		delete(s.typing, id)
	}
	chat, ok := s.list.chat(id)
	if !ok {
		return
	}
	s.eachRow(func(p *sidebarPage, r *chatRow) {
		if r.id == id {
			p.bindChatRow(r, chat)
		}
	})
}

func (s *Sidebar) armTypingTimer(now time.Time) {
	if len(s.typing) == 0 {
		s.clearTyping()
		return
	}
	if s.typingTimer != 0 {
		return
	}
	var next time.Time
	for _, state := range s.typing {
		if at, ok := state.NextExpiry(now); ok && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	if next.IsZero() {
		return
	}
	s.typingTimer = coreglib.TimeoutAdd(muteWaitMillis(next.Sub(now)), func() bool {
		s.typingTimer = 0
		now := s.now()
		for id := range s.typing {
			s.refreshTyping(id, now)
		}
		s.armTypingTimer(now)
		return false
	})
}

func (s *Sidebar) clearTyping() {
	if s.typingTimer != 0 {
		coreglib.SourceRemove(s.typingTimer)
		s.typingTimer = 0
	}
	s.typing = nil
}

func (p *sidebarPage) bindChatRow(r *chatRow, chat model.Chat) {
	s := p.owner
	now := s.now()
	var activity string
	if state := s.typing[chat.ID]; state != nil {
		activity = state.Text(func(jid string) string {
			if h := s.c.host(); h != nil && h.chat != nil {
				return h.chat.ctl.typingName(chat.ID, jid)
			}
			name, _ := s.mentionName(jid)
			return name
		}, now)
	}
	r.bindWithActivity(chat, chat.ID == s.list.selected, p.list.archivedTag(chat), now, activity)
	if r.item != nil {
		r.item.SetAccessibleLabel(r.a11y)
	}
}
