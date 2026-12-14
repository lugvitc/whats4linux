package view

import (
	"strconv"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ReactionGroup is the senders of one emoji on a message.
type ReactionGroup struct {
	Emoji   string
	Senders []string // canonical JIDs in arrival order
	Mine    bool
}

// GroupReactions groups a set by emoji in order of first appearance; nil or
// empty yields nil.
func GroupReactions(set *model.ReactionSet) []ReactionGroup {
	if set == nil {
		return nil
	}
	var out []ReactionGroup
	idx := map[string]int{}
	for _, r := range set.Items {
		if r.Emoji == "" {
			continue
		}
		i, ok := idx[r.Emoji]
		if !ok {
			i = len(out)
			idx[r.Emoji] = i
			out = append(out, ReactionGroup{Emoji: r.Emoji})
		}
		out[i].Senders = append(out[i].Senders, r.SenderID)
		out[i].Mine = out[i].Mine || r.FromMe
	}
	return out
}

// PillLabel is the pill text of each group: the emoji, plus " <count>" when
// more than one sender used it.
func PillLabel(groups []ReactionGroup) []string {
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = g.Emoji
		if n := len(g.Senders); n > 1 {
			out[i] += " " + strconv.Itoa(n)
		}
	}
	return out
}

// MyReaction is our current reaction ("" = none).
func MyReaction(set *model.ReactionSet) string {
	if set == nil {
		return ""
	}
	for _, r := range set.Items {
		if r.FromMe && r.Emoji != "" {
			return r.Emoji
		}
	}
	return ""
}

// ApplyReaction returns a new set with sender's reaction replaced (keeping
// its position), added, or removed ("" removes). It returns set itself when
// nothing changes and never mutates set. Our own reaction (fromMe) matches
// our earlier entry whatever JID form it was stored under, so an optimistic
// entry and its echo never double up. A removal leaving no items returns an
// empty non-nil set.
func ApplyReaction(set *model.ReactionSet, senderID, emoji string, fromMe bool) *model.ReactionSet {
	if senderID == "" && !fromMe {
		return set
	}
	var items []model.Reaction
	if set != nil {
		items = set.Items
	}
	match := func(r model.Reaction) bool {
		return (senderID != "" && r.SenderID == senderID) || (fromMe && r.FromMe)
	}
	first := -1
	for i, r := range items {
		if match(r) {
			first = i
			break
		}
	}
	if first < 0 {
		if emoji == "" {
			return set
		}
		out := make([]model.Reaction, len(items), len(items)+1)
		copy(out, items)
		return &model.ReactionSet{Items: append(out, model.Reaction{SenderID: senderID, Emoji: emoji, FromMe: fromMe})}
	}
	cur := items[first]
	if emoji != "" && cur.Emoji == emoji && cur.FromMe == fromMe && cur.SenderID == senderID && !hasDup(items, first, match) {
		return set
	}
	out := make([]model.Reaction, 0, len(items))
	for i, r := range items {
		switch {
		case i == first && emoji != "":
			out = append(out, model.Reaction{SenderID: senderID, Emoji: emoji, FromMe: fromMe})
		case i == first, i > first && match(r):
			// removed, or a duplicate of the same sender
		default:
			out = append(out, r)
		}
	}
	return &model.ReactionSet{Items: out}
}

func hasDup(items []model.Reaction, first int, match func(model.Reaction) bool) bool {
	for _, r := range items[first+1:] {
		if match(r) {
			return true
		}
	}
	return false
}

// ToggleReaction is the reaction to send when the user picks picked while
// current is set: picking the same emoji removes it.
func ToggleReaction(current, picked string) string {
	if picked == current {
		return ""
	}
	return picked
}
