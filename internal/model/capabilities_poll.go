package model

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Poll limits enforced by NewPoll.Validate (WhatsApp's).
const (
	pollMinOptions     = 2
	pollMaxOptions     = 12
	pollMaxQuestion    = 255 // runes
	pollMaxOptionRunes = 100 // runes
)

// NewPoll is a poll to send.
type NewPoll struct {
	Question        string
	Options         []string // 2..12 unique non-empty options
	SelectableCount int      // 1 = single choice, 0 = any number
	HideVoterNames  bool
	EndTime         time.Time // zero = no end time
}

// Validate checks p against WhatsApp's limits and wraps ErrInvalid: the
// question is non-blank valid UTF-8 of at most 255 runes; there are 2..12
// options, each non-blank valid UTF-8 of at most 100 runes and unique (exact
// match: votes reference options by name); SelectableCount is 0..len(Options).
func (p NewPoll) Validate() error {
	if err := pollText("question", p.Question, pollMaxQuestion); err != nil {
		return err
	}
	if n := len(p.Options); n < pollMinOptions || n > pollMaxOptions {
		return fmt.Errorf("%w: poll needs %d..%d options, got %d", ErrInvalid, pollMinOptions, pollMaxOptions, n)
	}
	seen := make(map[string]bool, len(p.Options))
	for i, o := range p.Options {
		if err := pollText(fmt.Sprintf("option %d", i+1), o, pollMaxOptionRunes); err != nil {
			return err
		}
		if seen[o] {
			return fmt.Errorf("%w: duplicate poll option %q", ErrInvalid, o)
		}
		seen[o] = true
	}
	if p.SelectableCount < 0 || p.SelectableCount > len(p.Options) {
		return fmt.Errorf("%w: selectable count %d outside 0..%d", ErrInvalid, p.SelectableCount, len(p.Options))
	}
	if !p.EndTime.IsZero() && !p.EndTime.After(time.Now()) {
		return fmt.Errorf("%w: poll end time must be in the future", ErrInvalid)
	}
	return nil
}

func pollText(what, s string, maxRunes int) error {
	switch {
	case !utf8.ValidString(s):
		return fmt.Errorf("%w: poll %s is not valid UTF-8", ErrInvalid, what)
	case strings.TrimSpace(s) == "":
		return fmt.Errorf("%w: poll %s is empty", ErrInvalid, what)
	case utf8.RuneCountInString(s) > maxRunes:
		return fmt.Errorf("%w: poll %s longer than %d characters", ErrInvalid, what, maxRunes)
	}
	return nil
}

// PollService sends polls and votes. Network and disk I/O; never call on
// the GTK main thread. Vote changes are announced with EventMessageUpdate.
type PollService interface {
	SendPoll(ctx context.Context, chatID string, p NewPoll) (Message, error)
	// SendPollVote replaces our vote (empty = withdraw). *backend.Backend has this exact method.
	SendPollVote(ctx context.Context, chatID, pollID string, selected []string) error
	PollDetails(ctx context.Context, chatID, pollID string) (Poll, error)
}
