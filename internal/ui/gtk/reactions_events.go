package gtkui

import (
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Live reactions: EventReaction updates the loaded message's reaction set
// in place (Host.UpdateMessage rebinds only its row; the bubble is not
// rebuilt and the pill relabels only when its text changed). Our own
// echo merges with T10's optimistic entry whatever JID form it carries;
// sets are compared by value, never by pointer, so an echo that changes
// nothing visible does not touch the row. While T10 has React calls in
// flight for a message, our own echoes are left to its optimistic state
// and rollback (emoji_reactpicker.go), so a slow echo of an earlier pick
// never flickers over a newer one. When the event carries a time (At),
// an older one for the same sender never overwrites a newer one.

const (
	reactEventsID   = "reactions"
	reactClockKey   = "m3.reactclock"
	reactClockMax   = 4096 // remembered (message, sender) times per Host
	maxSelfAliases  = 8    // our JID forms learned from the loaded window
	reactDetailsEvt = "reactions-details"
)

// reactionClockMax is the bound of a reactionClock.
const reactionClockMax = reactClockMax

func registerReactionEvents() {
	registerEventHandler(model.EventReaction, reactEventsID, onReactionEvent)
	closeOn := func(h *Host, ev model.Event) {
		if d := openDetails(h); d != nil && d.chatID == ev.ChatID && containsID(ev.MessageIDs, d.msgID) {
			d.close()
		}
	}
	registerEventHandler(model.EventMessageDeleted, reactDetailsEvt, closeOn)
	registerEventHandler(model.EventMessageRemoved, reactDetailsEvt, closeOn)
	registerEventHandler(model.EventLoggedOut, reactDetailsEvt, func(h *Host, _ model.Event) {
		if d := openDetails(h); d != nil {
			d.close()
		}
		reactionClockOf(h).reset()
	})
}

func containsID(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// onReactionEvent applies a live reaction to the loaded message (main
// thread). Unknown chats and messages outside the loaded window are
// ignored: the backend stored the reaction and a later fetch shows it.
func onReactionEvent(h *Host, ev model.Event) {
	if ev.ChatID == "" || len(ev.MessageIDs) == 0 || ev.MessageIDs[0] == "" || ev.SenderID == "" {
		return
	}
	id := ev.MessageIDs[0]
	m, ok := h.Message(ev.ChatID, id)
	if !ok {
		return
	}
	self := isSelfReactor(ev.SenderID, h.SelfJID(), func() []string { return loadedSelfAliases(h) }, m.Reactions)
	if self && reactInFlight(h, ev.ChatID, id) {
		stashOwnEcho(h, ev) // replayed when the calls finish (a change from our phone)
		return              // T10's optimistic state owns our entry until then
	}
	if !reactionClockOf(h).admit(reactionClockKey(ev.ChatID, id, ev.SenderID), ev.At) {
		return // an older reaction of this sender
	}
	if _, changed := applyReactionEvent(m.Reactions, ev.SenderID, ev.Emoji, self); !changed {
		return
	}
	h.UpdateMessage(ev.ChatID, id, func(cur model.Message) model.Message {
		if next, changed := applyReactionEvent(cur.Reactions, ev.SenderID, ev.Emoji, self); changed {
			cur.Reactions = next
		}
		return cur
	})
	if d := openDetails(h); d != nil && d.chatID == ev.ChatID && d.msgID == id {
		if cur, ok := h.Message(ev.ChatID, id); ok {
			d.refresh(cur) // no-op when the row's rebind already did it
		}
	}
}

// reactInFlight reports whether T10 has React calls in flight for the
// message.
func reactInFlight(h *Host, chatID, msgID string) bool {
	rs, ok := h.Ext(reactGenKey, nil).(*reactState)
	return ok && rs.inflight[reactKey(chatID, msgID)] != nil
}

// applyReactionEvent is set with sender's reaction set to emoji ("" =
// removed) and whether that differs by value from set. Malformed emojis
// and an empty sender change nothing; set is never mutated.
func applyReactionEvent(set *model.ReactionSet, sender, emoji string, fromMe bool) (*model.ReactionSet, bool) {
	if sender == "" || (emoji != "" && !validReactionEmoji(emoji)) {
		return set, false
	}
	next := view.ApplyReaction(set, sender, emoji, fromMe)
	if next == set || reactionsSameValue(next, set) {
		return set, false
	}
	return next, true
}

// reactionsSameValue compares two sets by value (nil equals empty). Our
// own entries match whatever JID form they carry (PN, LID, device).
func reactionsSameValue(a, b *model.ReactionSet) bool {
	var ai, bi []model.Reaction
	if a != nil {
		ai = a.Items
	}
	if b != nil {
		bi = b.Items
	}
	if len(ai) != len(bi) {
		return false
	}
	for i := range ai {
		x, y := ai[i], bi[i]
		if x.Emoji != y.Emoji || x.FromMe != y.FromMe || (x.SenderID != y.SenderID && !x.FromMe) {
			return false
		}
	}
	return true
}

// isSelfReactor reports whether sender is our account: our JID (any
// device), the JID of our own entry in set, or a JID form we were seen
// under in the loaded window. aliases (may be nil) is called only when
// the cheaper checks did not match.
func isSelfReactor(sender, self string, aliases func() []string, set *model.ReactionSet) bool {
	if sender == "" {
		return false
	}
	if sameUser(sender, self) {
		return true
	}
	if set != nil {
		for _, r := range set.Items {
			if r.FromMe && sameUser(r.SenderID, sender) {
				return true
			}
		}
	}
	if aliases == nil {
		return false
	}
	for _, a := range aliases() {
		if sameUser(sender, a) {
			return true
		}
	}
	return false
}

// selfAliases collects the JID forms our own messages and reactions
// carry in msgs (first seen first, at most maxSelfAliases).
func selfAliases(msgs []model.Message) []string {
	var out []string
	add := func(jid string) bool {
		if jid == "" {
			return true
		}
		for _, a := range out {
			if a == jid {
				return true
			}
		}
		if len(out) == maxSelfAliases {
			return false
		}
		out = append(out, jid)
		return true
	}
	for _, m := range msgs {
		if m.FromMe && !add(m.SenderID) {
			return out
		}
		if m.Reactions == nil {
			continue
		}
		for _, r := range m.Reactions.Items {
			if r.FromMe && !add(r.SenderID) {
				return out
			}
		}
	}
	return out
}

// loadedSelfAliases is selfAliases of the open chat's loaded window.
func loadedSelfAliases(h *Host) []string {
	if h == nil || h.chat == nil || h.chat.ctl == nil {
		return nil
	}
	return selfAliases(h.chat.ctl.msgs)
}

// reactionClock remembers the newest reaction time per (chat, message,
// sender) so an older event never overwrites a newer one. Bounded: when
// full it starts over (an old event arriving after that is applied, like
// one without a time). Main thread only.
type reactionClock struct {
	at map[string]time.Time
}

func reactionClockOf(h *Host) *reactionClock {
	return hostExt(h, reactClockKey, func() *reactionClock { return &reactionClock{} })
}

// reactionClockKey identifies a sender's reaction to a message (device
// suffixes folded).
func reactionClockKey(chatID, msgID, sender string) string {
	return chatID + "\x00" + msgID + "\x00" + userOf(sender)
}

// userOf is jid without its device suffix ("123:4@s.whatsapp.net" →
// "123@s.whatsapp.net").
func userOf(jid string) string {
	user, server, ok := strings.Cut(jid, "@")
	user, _, _ = strings.Cut(user, ":")
	if !ok {
		return user
	}
	return user + "@" + server
}

// admit reports whether a reaction at at may be applied, recording it.
// A zero time is always admitted (the event did not say).
func (c *reactionClock) admit(key string, at time.Time) bool {
	if at.IsZero() {
		return true
	}
	if prev, ok := c.at[key]; ok && at.Before(prev) {
		return false
	}
	if c.at == nil || len(c.at) >= reactionClockMax {
		c.at = make(map[string]time.Time)
	}
	c.at[key] = at
	return true
}

// reset forgets every time (logout).
func (c *reactionClock) reset() { c.at = nil }
