package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

var _ model.PollService = (*Backend)(nil)

// SendPoll sends a poll to chatID. The question and options are trimmed
// (what is sent, stored and voted on), blank options dropped (an empty
// row left in a dialog), and then validated with
// model.NewPoll.Validate: a failure wraps model.ErrInvalid and nothing is
// sent or stored.
//
// The poll goes through Send (OutPoll): it is stored as StatusPending and
// announced with EventNewMessage, then EventMessageStatus follows once the
// server acknowledged it (or it failed). The returned message carries Poll
// (options, SelectableCount, no votes yet).
//
// Errors: model.ErrInvalid, ErrNotReady (not logged in), ErrClosed, the
// context's error, or the send error (the message is then StatusFailed or StatusUnconfirmed).
// ErrNotReady and a send error caused by a lost connection or a timeout
// match errors.Is(err, model.ErrOffline).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendPoll(ctx context.Context, chatID string, p model.NewPoll) (model.Message, error) {
	p = pollTrimmed(p)
	if err := p.Validate(); err != nil {
		return model.Message{}, err
	}
	m, err := b.Send(ctx, chatID, Outgoing{Kind: OutPoll, Text: p.Question,
		PollOptions: slices.Clone(p.Options), SelectableCount: p.SelectableCount, HideVoterNames: p.HideVoterNames, EndTime: p.EndTime})
	if m.Kind == model.KindPoll && m.Poll == nil { // the poll row could not be stored
		m.Poll = &model.Poll{Question: p.Question, Options: slices.Clone(p.Options), SelectableCount: p.SelectableCount, HideVoterNames: p.HideVoterNames, EndTime: p.EndTime}
	}
	return m, markOffline(err)
}

// pollTrimmed returns p with its question and options trimmed and empty
// (blank) options dropped, keeping their order (a copy; validation still
// follows: fewer than 2 options left, duplicates or a SelectableCount above
// what is left are invalid).
func pollTrimmed(p model.NewPoll) model.NewPoll {
	out := model.NewPoll{Question: strings.TrimSpace(p.Question), SelectableCount: p.SelectableCount, HideVoterNames: p.HideVoterNames, EndTime: p.EndTime}
	if p.Options != nil {
		out.Options = make([]string, 0, len(p.Options))
		for _, o := range p.Options {
			if o = strings.TrimSpace(o); o != "" {
				out.Options = append(out.Options, o)
			}
		}
	}
	return out
}

// PollDetails returns the stored poll pollID of chatID with every known
// vote (withdrawn votes have empty Options; ours have FromMe set).
//
// Errors: model.ErrNotFound (wrapped) when no poll is stored under that ID,
// ErrClosed, the context's error, or a store error. Works before login (our
// votes are then not marked FromMe). Performs disk I/O; never call it on
// the GTK main thread.
func (b *Backend) PollDetails(ctx context.Context, chatID, pollID string) (model.Poll, error) {
	_, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Poll{}, opErr
	}
	defer done()
	st := b.st()
	if st == nil {
		return model.Poll{}, ErrNotReady
	}
	p, err := st.Poll(chatID, pollID)
	if errors.Is(err, store.ErrNotFound) {
		return model.Poll{}, fmt.Errorf("backend: poll %s in %s: %w", pollID, chatID, model.ErrNotFound)
	}
	if err != nil {
		return model.Poll{}, fmt.Errorf("backend: poll %s: %w", pollID, err)
	}
	return pollFromStore(p, b.ownJID()), nil
}

// pollFromStore converts a stored poll: Question = Name, each vote's voter
// is its (already canonical) sender, FromMe when it is ownJID ("" = no
// vote is ours) and At = the vote's update time. Slices are copied.
func pollFromStore(p store.Poll, ownJID string) model.Poll {
	out := model.Poll{Question: p.Name, Options: slices.Clone(p.Options), SelectableCount: p.SelectableCount, HideVoterNames: p.HideVoterNames, EndTime: p.EndTime}
	if len(p.Votes) > 0 {
		out.Votes = make([]model.PollVote, len(p.Votes))
		for i, v := range p.Votes {
			out.Votes[i] = model.PollVote{VoterID: v.SenderJID, Options: slices.Clone(v.Options),
				At: v.UpdatedAt, FromMe: ownJID != "" && v.SenderJID == ownJID}
		}
	}
	return out
}
