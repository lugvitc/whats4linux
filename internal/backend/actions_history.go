package backend

import (
	"errors"
	"time"

	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
)

// History aux (M3): history sync ships the reactions and (decrypted) poll
// votes of a message inside its WebMessageInfo instead of as separate
// messages. The "aux" history hook stores them quietly (no events: the
// conversation's messages are announced by the chat-list refresh).

func init() { registerHistoryHook(historyAux) }

// reactorKey is one sender's reaction or vote on one message.
type reactorKey struct{ target, sender string }

// historyAux stores the reactions and poll votes of conv's messages (see
// storeHistoryReactions and storeHistoryVotes). Local I/O only.
func historyAux(b *Backend, s *session, conv *waHistorySync.Conversation) {
	st := s.store
	if st == nil || conv == nil {
		return
	}
	j, err := types.ParseJID(conv.GetID())
	if err != nil || j.IsEmpty() || j.User == "" {
		return
	}
	chat := b.canon(j.ToNonAD())
	b.storeHistoryReactions(st, chat, conv)
	b.storeHistoryVotes(st, chat, conv)
}

// historySender is the canonical sender of an aux entry with key k in
// chat: us when k is from us, else the participant in groups and the
// chat itself in direct chats. "" when unknown.
func (b *Backend) historySender(chat types.JID, k *waCommon.MessageKey, own string) string {
	switch {
	case k.GetFromMe():
		return own
	case chat.Server == types.GroupServer, chat.Server == types.BroadcastServer:
		p, err := types.ParseJID(k.GetParticipant())
		if err != nil || p.IsEmpty() || p.User == "" {
			return ""
		}
		return b.canon(p.ToNonAD()).String()
	case chat.Server == types.DefaultUserServer, chat.Server == types.HiddenUserServer:
		return chat.String()
	}
	return ""
}

// storeHistoryReactions stores, per message and reactor, the newest
// reaction (by SenderTimestampMS) listed in conv; an empty one removes the
// reactor's stored reaction. A reaction recorded live (or our own) that is
// as new or newer is kept (reactionTimes). Reactions to messages that are not stored,
// from unknown senders, or rejected by validReaction (invalid UTF-8,
// whitespace or control characters, more than maxReactionBytes) are
// skipped.
func (b *Backend) storeHistoryReactions(st *store.Store, chat types.JID, conv *waHistorySync.Conversation) {
	own := b.ownJID()
	type pick struct {
		emoji string
		at    int64
	}
	newest := map[reactorKey]pick{}
	var order []reactorKey
	for _, hm := range conv.GetMessages() {
		web := hm.GetMessage()
		target := web.GetKey().GetID()
		if target == "" {
			continue
		}
		for _, r := range web.GetReactions() {
			emoji := r.GetText()
			if validReaction(emoji) != nil {
				continue
			}
			sender := b.historySender(chat, r.GetKey(), own)
			if sender == "" {
				continue
			}
			k := reactorKey{target, sender}
			at := r.GetSenderTimestampMS()
			if p, ok := newest[k]; ok && p.at > at {
				continue
			} else if !ok {
				order = append(order, k)
			}
			newest[k] = pick{emoji, at}
		}
	}
	id := chat.String()
	times, hist := b.reactTimes(), b.historyReactTimes()
	for _, k := range order {
		key := reactionTimeKey(id, k.target, k.sender)
		if times.covers(key, newest[k].at) {
			continue // a live (or our own) reaction as new or newer is stored
		}
		err := st.AddReaction(id, k.target, k.sender, newest[k].emoji)
		if err == nil {
			hist.record(key, newest[k].at) // apart from the live times
		}
		switch {
		case errors.Is(err, store.ErrNotFound):
			b.log.Debugf("history reaction on unstored message %s/%s skipped", id, k.target)
		case err != nil:
			b.log.Warnf("history reaction %s/%s: %v", id, k.target, err)
		}
	}
}

// storeHistoryVotes stores, per poll and voter, the newest vote (by
// SenderTimestampMS, else ServerTimestampMS) listed in conv: the selected
// option hashes (SHA-256 of the option names) mapped to the stored poll's
// options. An empty selection is stored as a withdrawn vote (the store
// keeps a newer vote already recorded); a selection whose hashes all are
// unknown is ignored, as are votes on polls that are not stored and votes
// without a time or voter. One PollsFor read per conversation.
func (b *Backend) storeHistoryVotes(st *store.Store, chat types.JID, conv *waHistorySync.Conversation) {
	type vote struct {
		hashes [][]byte
		at     int64
	}
	newest := map[reactorKey]vote{}
	var order []reactorKey
	var pollIDs []string
	own := b.ownJID()
	for _, hm := range conv.GetMessages() {
		web := hm.GetMessage()
		target := web.GetKey().GetID()
		if target == "" || len(web.GetPollUpdates()) == 0 {
			continue
		}
		pollIDs = append(pollIDs, target)
		for _, u := range web.GetPollUpdates() {
			at := u.GetSenderTimestampMS()
			if at <= 0 {
				at = u.GetServerTimestampMS()
			}
			voter := b.historySender(chat, u.GetPollUpdateMessageKey(), own)
			if at <= 0 || voter == "" || u.GetVote() == nil {
				continue
			}
			k := reactorKey{target, voter}
			if v, ok := newest[k]; ok && v.at > at {
				continue
			} else if !ok {
				order = append(order, k)
			}
			newest[k] = vote{u.GetVote().GetSelectedOptions(), at}
		}
	}
	if len(order) == 0 {
		return
	}
	id := chat.String()
	polls, err := pollsForSeam(st, id, pollIDs)
	if err != nil {
		b.log.Warnf("history poll votes of %s: %v", id, err)
		return
	}
	for _, k := range order {
		poll, ok := polls[k.target]
		if !ok {
			b.log.Debugf("history vote on unstored poll %s/%s skipped", id, k.target)
			continue
		}
		v := newest[k]
		selected := selectedOptions(poll.Options, v.hashes)
		if len(selected) == 0 && len(v.hashes) > 0 {
			continue // only unknown options: not a withdrawal
		}
		if err := st.UpsertPollVote(id, k.target, k.sender, selected, time.UnixMilli(v.at)); err != nil {
			b.log.Warnf("history poll vote %s/%s: %v", id, k.target, err)
		}
	}
}
