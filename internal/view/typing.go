package view

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TypingTimeout is how long a "composing" presence stays valid without a
// refresh. It must outlast the sender's refresh interval with a margin:
// this app repeats "composing" every 10 s (the composer's typingRefresh),
// so a shorter expiry would make the line blink off mid-typing.
const TypingTimeout = 12 * time.Second

// maxTypers bounds the senders tracked per chat (a hostile or broken peer
// cannot grow the state without limit).
const maxTypers = 64

type typer struct {
	id    string
	until time.Time
	audio bool // recording a voice message
}

// TypingState tracks who is typing in one chat. The zero value is a direct
// chat with nobody typing; set Group for group wording. Not safe for
// concurrent use.
type TypingState struct {
	Group  bool
	typers []typer // in the order they started typing
}

// Clone copies the active chat's presence without extending any deadlines.
func (s TypingState) Clone() TypingState {
	s.typers = slices.Clone(s.typers)
	return s
}

// Apply handles an EventTyping (other events are ignored) and reports
// whether the set of typers changed. Expired entries are dropped.
func (s *TypingState) Apply(ev model.Event, now time.Time) bool {
	if ev.Type != model.EventTyping || ev.SenderID == "" {
		return false
	}
	changed := s.prune(now)
	if !ev.Typing {
		return s.Stop(ev.SenderID) || changed
	}
	until := now.Add(TypingTimeout)
	for i := range s.typers {
		if s.typers[i].id == ev.SenderID {
			s.typers[i].until = until
			if s.typers[i].audio != ev.Recording {
				s.typers[i].audio = ev.Recording
				return true // typing <-> recording changes the line
			}
			return changed
		}
	}
	if len(s.typers) >= maxTypers {
		return changed
	}
	s.typers = append(s.typers, typer{id: ev.SenderID, until: until, audio: ev.Recording})
	return true
}

// Stop forgets sender (e.g. their message arrived) and reports whether it
// was typing.
func (s *TypingState) Stop(sender string) bool {
	for i := range s.typers {
		if s.typers[i].id == sender {
			s.typers = append(s.typers[:i:i], s.typers[i+1:]...)
			return true
		}
	}
	return false
}

// Reset forgets everyone and sets the chat kind.
func (s *TypingState) Reset(group bool) {
	s.Group, s.typers = group, nil
}

// prune drops entries expired at now and reports whether any were dropped.
func (s *TypingState) prune(now time.Time) bool {
	kept := s.typers[:0]
	for _, t := range s.typers {
		if now.Before(t.until) {
			kept = append(kept, t)
		}
	}
	dropped := len(kept) != len(s.typers)
	clear(s.typers[len(kept):])
	s.typers = kept
	return dropped
}

// Active lists everyone typing or recording, in the order they started.
func (s *TypingState) Active(now time.Time) []string {
	return s.active(now, false)
}

// TextTypers lists active text senders for the animated typing bubble.
// Voice recording presence belongs only in the header and sidebar.
func (s *TypingState) TextTypers(now time.Time) []string {
	return s.active(now, true)
}

func (s *TypingState) active(now time.Time, textOnly bool) []string {
	var out []string
	for _, t := range s.typers {
		if (!textOnly || !t.audio) && now.Before(t.until) {
			out = append(out, t.id)
		}
	}
	return out
}

// NextExpiry is the earliest time an active entry expires; ok is false when
// nobody is typing at now.
func (s *TypingState) NextExpiry(now time.Time) (at time.Time, ok bool) {
	for _, t := range s.typers {
		if now.Before(t.until) && (!ok || t.until.Before(at)) {
			at, ok = t.until, true
		}
	}
	return at, ok
}

// Text is the header line for the typers at now ("" when nobody types):
// "typing…" in a direct chat; in a group "Alice is typing…", "Alice and Bob
// are typing…" or "3 people are typing…". names resolves a sender JID to a
// display name; an unknown name ("" or nil names) falls back to the phone
// number, or "Someone".
//
// When everyone active is recording a voice message the line says
// "recording audio…" instead ("Alice is recording audio…" and so on).
func (s *TypingState) Text(names func(jid string) string, now time.Time) string {
	active := s.Active(now)
	verb := "typing…"
	if s.allRecording(now) {
		verb = "recording audio…"
	}
	switch {
	case len(active) == 0:
		return ""
	case !s.Group:
		return verb
	case len(active) == 1:
		return typerName(names, active[0]) + " is " + verb
	case len(active) == 2:
		return typerName(names, active[0]) + " and " + typerName(names, active[1]) + " are " + verb
	}
	return fmt.Sprintf("%d people are %s", len(active), verb)
}

// allRecording reports whether every sender active at now is recording
// audio (false when nobody is active).
func (s *TypingState) allRecording(now time.Time) bool {
	n := 0
	for _, t := range s.typers {
		if now.Before(t.until) {
			if !t.audio {
				return false
			}
			n++
		}
	}
	return n > 0
}

func typerName(names func(string) string, jid string) string {
	if names != nil {
		// Isolate after trimming; a name consisting only of bidi controls
		// isolates to "" and must fall through to the phone/generic label.
		if n := isolateName(strings.TrimSpace(names(jid))); n != "" {
			return n
		}
	}
	if d := phoneOfUserJID(jid); d != "" {
		return "+" + d
	}
	return "Someone"
}

// phoneOfUserJID is the phone number of a user JID ("919876543210@s.whatsapp.net"
// or with a device suffix "…:12@…"), or "" when jid is not a phone-number JID
// (LIDs, groups, malformed input).
func phoneOfUserJID(jid string) string {
	user, server, ok := strings.Cut(jid, "@")
	if !ok || server != "s.whatsapp.net" {
		return ""
	}
	user, _, _ = strings.Cut(user, ":")
	user, _, _ = strings.Cut(user, ".")
	if user == "" || strings.Trim(user, "0123456789") != "" {
		return ""
	}
	return user
}
