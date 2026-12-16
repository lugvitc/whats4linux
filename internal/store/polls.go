package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Poll is a poll creation message's question and options, with its votes.
type Poll struct {
	Name            string
	Options         []string
	SelectableCount int // 0 = any number of options
	HideVoterNames  bool
	EndTime         time.Time
	Votes           []PollVote // filled by reads, ignored by SavePoll
}

// PollVote is one voter's current selection.
type PollVote struct {
	SenderJID string
	Options   []string // selected option names; empty when the vote was cleared
	UpdatedAt time.Time
}

func encodeOptions(opts []string) string {
	if opts == nil {
		opts = []string{}
	}
	b, _ := json.Marshal(opts) // []string always marshals
	return string(b)
}

func decodeOptions(s string) ([]string, error) {
	var opts []string
	if err := json.Unmarshal([]byte(s), &opts); err != nil {
		return nil, fmt.Errorf("store: corrupt poll options %q: %w", s, err)
	}
	if opts == nil {
		opts = []string{}
	}
	return opts, nil
}

// SavePoll inserts or replaces the poll data of poll message (chatJID, id).
// ErrMessageNotFound if the message is not stored.
func (s *Store) SavePoll(chatJID, id string, p Poll) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	var endMS int64
	if !p.EndTime.IsZero() {
		endMS = p.EndTime.UnixMilli()
	}
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO polls (chat_jid, message_id, name, options_json, selectable_count, hide_voter_names, end_time)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (chat_jid, message_id) DO UPDATE SET
			name = excluded.name, options_json = excluded.options_json,
			selectable_count = excluded.selectable_count, hide_voter_names = excluded.hide_voter_names,
			end_time = excluded.end_time`,
			chatJID, id, p.Name, encodeOptions(p.Options), p.SelectableCount, p.HideVoterNames, endMS)
		return err
	})
}

// Poll returns the poll of message (chatJID, id) with its votes, or
// ErrNotFound when no poll is stored for it.
func (s *Store) Poll(chatJID, id string) (Poll, error) {
	m, err := s.PollsFor(chatJID, []string{id})
	if err != nil {
		return Poll{}, err
	}
	p, ok := m[id]
	if !ok {
		return Poll{}, ErrNotFound
	}
	return p, nil
}

// PollsFor returns the polls (with votes) among the listed messages of a
// chat, keyed by message ID. Messages without a poll are absent.
func (s *Store) PollsFor(chatJID string, ids []string) (map[string]Poll, error) {
	out := make(map[string]Poll)
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT message_id, name, options_json, selectable_count, hide_voter_names, end_time FROM polls
			WHERE chat_jid = ? AND message_id IN (`+marks+`)`, append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, opts string
			var endMS int64
			var hidden bool
			var p Poll
			if err := rows.Scan(&id, &p.Name, &opts, &p.SelectableCount, &hidden, &endMS); err != nil {
				return err
			}
			p.HideVoterNames = hidden
			if endMS != 0 {
				p.EndTime = time.UnixMilli(endMS)
			}
			if p.Options, err = decodeOptions(opts); err != nil {
				return err
			}
			out[id] = p
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	pollIDs := make([]string, 0, len(out))
	for id := range out {
		pollIDs = append(pollIDs, id)
	}
	votes, err := s.votesFor(chatJID, pollIDs)
	if err != nil {
		return nil, err
	}
	for id, v := range votes {
		p := out[id]
		p.Votes = v
		out[id] = p
	}
	return out, nil
}

// PollVotes returns the votes on a poll message, oldest update first.
func (s *Store) PollVotes(chatJID, pollID string) ([]PollVote, error) {
	m, err := s.votesFor(chatJID, []string{pollID})
	return m[pollID], err
}

func (s *Store) votesFor(chatJID string, ids []string) (map[string][]PollVote, error) {
	out := make(map[string][]PollVote)
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT poll_message_id, sender_jid, options_json, updated_at
			FROM poll_votes WHERE chat_jid = ? AND poll_message_id IN (`+marks+`)
			ORDER BY updated_at, sender_jid`, append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, opts string
			var ms int64
			var v PollVote
			if err := rows.Scan(&id, &v.SenderJID, &opts, &ms); err != nil {
				return err
			}
			if v.Options, err = decodeOptions(opts); err != nil {
				return err
			}
			v.UpdatedAt = time.UnixMilli(ms)
			out[id] = append(out[id], v)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpsertPollVote records senderJID's selection on poll message (chatJID,
// pollID) as of at (stored in milliseconds). A vote older than the stored
// one is ignored, so out-of-order delivery keeps the latest selection.
// ErrMessageNotFound if the poll message is not stored; the poll row itself
// need not exist yet.
func (s *Store) UpsertPollVote(chatJID, pollID, senderJID string, options []string, at time.Time) error {
	if err := validKey(chatJID, pollID); err != nil {
		return err
	}
	if senderJID == "" {
		return errors.New("store: empty poll voter")
	}
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, pollID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO poll_votes (chat_jid, poll_message_id, sender_jid, options_json, updated_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT (chat_jid, poll_message_id, sender_jid) DO UPDATE SET
			options_json = excluded.options_json, updated_at = excluded.updated_at
			WHERE excluded.updated_at >= poll_votes.updated_at`,
			chatJID, pollID, senderJID, encodeOptions(options), at.UnixMilli())
		return err
	})
}

// DeletePollVote removes senderJID's vote on a poll (no-op when absent).
func (s *Store) DeletePollVote(chatJID, pollID, senderJID string) error {
	if err := validKey(chatJID, pollID); err != nil {
		return err
	}
	if senderJID == "" {
		return errors.New("store: empty poll voter")
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM poll_votes WHERE chat_jid = ? AND poll_message_id = ? AND sender_jid = ?`,
			chatJID, pollID, senderJID)
		return err
	})
}
