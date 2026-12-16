package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.PollService = (*Backend)(nil)

// SendPoll trims the question and options, validates them and sends the
// poll (KindPoll, Text = question), like the real backend. The pending
// message is echoed as EventNewMessage. Offline (see netLocked) it fails
// with an error matching model.ErrOffline.
func (b *Backend) SendPoll(ctx context.Context, chatID string, p model.NewPoll) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	p = pollTrimmed(p)
	if err := p.Validate(); err != nil {
		return model.Message{}, err
	}
	poll := &model.Poll{Question: p.Question, Options: slices.Clone(p.Options), SelectableCount: p.SelectableCount, HideVoterNames: p.HideVoterNames, EndTime: p.EndTime}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return model.Message{}, err
	}
	return b.sendLocked(chatID, model.SendOptions{}, true, func(m *model.Message) {
		m.Kind, m.Text, m.Poll = model.KindPoll, p.Question, poll
	})
}

// SendPollVote replaces our vote (empty = withdraw): every option must
// exist, at most once, within SelectableCount (ErrInvalid). The poll
// message gets a new Poll and EventMessageUpdate carries it. Offline it
// fails with an error matching model.ErrOffline.
func (b *Backend) SendPollVote(ctx context.Context, chatID, pollID string, selected []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return err
	}
	i, err := b.msgIndexLocked(chatID, pollID)
	if err != nil {
		return err
	}
	m := &b.msgs[chatID][i]
	if m.Poll == nil {
		return fmt.Errorf("fake: message %q is not a poll: %w", pollID, model.ErrNotFound)
	}
	if m.Deleted {
		return fmt.Errorf("fake: vote on a deleted poll: %w", model.ErrNotAllowed)
	}
	old := m.Poll
	if old.SelectableCount > 0 && len(selected) > old.SelectableCount {
		return fmt.Errorf("fake: %d options selected, poll allows %d: %w", len(selected), old.SelectableCount, model.ErrInvalid)
	}
	seen := map[string]bool{}
	for _, s := range selected {
		if !slices.Contains(old.Options, s) {
			return fmt.Errorf("fake: unknown poll option %q: %w", s, model.ErrInvalid)
		}
		if seen[s] {
			return fmt.Errorf("fake: poll option %q selected twice: %w", s, model.ErrInvalid)
		}
		seen[s] = true
	}
	vote := model.PollVote{VoterID: selfJID, Options: slices.Clone(selected), At: b.opts.Now(), FromMe: true}
	votes := slices.DeleteFunc(slices.Clone(old.Votes), func(v model.PollVote) bool { return v.VoterID == selfJID })
	m.Poll = &model.Poll{Question: old.Question, Options: old.Options, SelectableCount: old.SelectableCount, HideVoterNames: old.HideVoterNames, EndTime: old.EndTime, Votes: append(votes, vote)}
	cp := *m
	b.emitLocked(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{pollID}, Message: &cp})
	return nil
}

// PollDetails returns a poll with its votes (a copy).
func (b *Backend) PollDetails(ctx context.Context, chatID, pollID string) (model.Poll, error) {
	if err := ctx.Err(); err != nil {
		return model.Poll{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, pollID)
	if err != nil {
		return model.Poll{}, err
	}
	p := b.msgs[chatID][i].Poll
	if p == nil {
		return model.Poll{}, fmt.Errorf("fake: message %q is not a poll: %w", pollID, model.ErrNotFound)
	}
	out := *p
	out.Options = slices.Clone(p.Options)
	out.Votes = slices.Clone(p.Votes)
	return out, nil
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
