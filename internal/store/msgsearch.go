package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// SelfSender is how MessageSenders lists our own messages (model.SenderSelf).
const SelfSender = model.SenderSelf

// SearchQuery selects messages of one chat for SearchMessages.
type SearchQuery struct {
	// Term is matched as a substring of FoldSearch forms (see
	// model.FoldSearch) after trimming; "" = filters only. More than
	// model.MaxSearchTermRunes runes or invalid UTF-8 is model.ErrInvalid.
	Term string
	// Self keeps only our own messages; Senders is then ignored.
	Self bool
	// Senders keeps only incoming messages stored with one of these sender
	// JIDs (a canonical JID and its stored aliases); nil = anyone.
	Senders []string
	// From (inclusive) and Before (exclusive) bound the message time; the
	// zero time leaves that side open. The store keeps whole seconds, so a
	// sub-second bound rounds up.
	From, Before time.Time
	// Limit caps the hits: 1..model.MaxSearchResults; anything else is
	// model.MaxSearchResults.
	Limit int
	// Mentions are JIDs whose current display name matches Term (resolved
	// by the backend; names are never stored): a message with a Mention
	// entity naming one of them matches too. Ignored without a Term.
	Mentions []string
}

// searchRowHook runs before each scanned row (tests cancel mid-scan).
var searchRowHook func()

// unixCeil is t in whole Unix seconds, rounded up.
func unixCeil(t time.Time) int64 {
	if t.Nanosecond() > 0 {
		return t.Unix() + 1
	}
	return t.Unix()
}

// searchTerm validates and trims a search term (model.ErrInvalid).
func searchTerm(term string) (string, error) {
	term = strings.TrimSpace(term)
	if !utf8.ValidString(term) {
		return "", fmt.Errorf("%w: search term is not valid UTF-8", model.ErrInvalid)
	}
	if n := utf8.RuneCountInString(term); n > model.MaxSearchTermRunes {
		return "", fmt.Errorf("%w: search term of %d runes (max %d)", model.ErrInvalid, n, model.MaxSearchTermRunes)
	}
	return term, nil
}

// SearchMessages returns the messages of chatJID matching q, newest first
// (time, arrival sequence, ID), as full messages with entities (no aux
// data). Only visible messages count: not Hidden, not deleted, not pin
// notices. A term matches the folded text or caption, a document's file
// name, a poll's question or option texts, or a mention of one of
// q.Mentions. No term and no filter (sender, self, time) returns nil
// without reading anything; an empty time range (Before <= From) has no
// hits. Matching happens in Go (SQLite's LIKE folds ASCII only), checking
// ctx before every row. An empty chatJID is model.ErrInvalid.
// Never logs the term or message text.
func (s *Store) SearchMessages(ctx context.Context, chatJID string, q SearchQuery) ([]model.Message, error) {
	if chatJID == "" {
		return nil, fmt.Errorf("%w: empty chat JID", model.ErrInvalid)
	}
	term, err := searchTerm(q.Term)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if term == "" && !q.Self && len(q.Senders) == 0 && q.From.IsZero() && q.Before.IsZero() {
		return nil, nil
	}
	if !q.From.IsZero() && !q.Before.IsZero() && unixCeil(q.Before) <= unixCeil(q.From) {
		return nil, nil
	}
	limit := q.Limit
	if limit < 1 || limit > model.MaxSearchResults {
		limit = model.MaxSearchResults
	}
	var match *searchMatcher
	if term != "" {
		match = newSearchMatcher(term, q.Mentions)
	}
	ids, err := s.searchScan(ctx, chatJID, q, match, limit)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return s.messagesByID(chatJID, ids)
}

// searchMatcher matches one folded term against a row's searchable parts.
type searchMatcher struct {
	term     string          // FoldSearch form
	mentions map[string]bool // JIDs whose display name matches
}

func newSearchMatcher(term string, mentions []string) *searchMatcher {
	m := &searchMatcher{term: model.FoldSearch(term)}
	if len(mentions) > 0 {
		m.mentions = make(map[string]bool, len(mentions))
		for _, j := range mentions {
			m.mentions[j] = true
		}
	}
	return m
}

func (m *searchMatcher) text(s string) bool {
	return s != "" && strings.Contains(model.FoldSearch(s), m.term)
}

// searchRow is the searchable content of one scanned row.
type searchRow struct {
	id, text, fileName, pollName, pollOptions string
	kind                                      model.MessageKind
	mentions                                  sql.NullString // unit-separated Mention JIDs
}

// matches reports whether row matches the term (see SearchMessages).
func (m *searchMatcher) matches(r searchRow) bool {
	if m.text(r.text) {
		return true
	}
	if r.kind == model.KindDocument && m.text(r.fileName) {
		return true
	}
	if r.kind == model.KindPoll {
		if m.text(r.pollName) {
			return true
		}
		if r.pollOptions != "" {
			if opts, err := decodeOptions(r.pollOptions); err == nil { // corrupt options: question only
				for _, o := range opts {
					if m.text(o) {
						return true
					}
				}
			}
		}
	}
	if r.mentions.Valid && len(m.mentions) > 0 {
		for _, j := range strings.Split(r.mentions.String, "\x1f") {
			if m.mentions[j] {
				return true
			}
		}
	}
	return false
}

// searchScan walks the chat's candidate rows newest first and returns the
// IDs of the first limit matches (every candidate when match is nil).
func (s *Store) searchScan(ctx context.Context, chatJID string, q SearchQuery, match *searchMatcher, limit int) ([]string, error) {
	cols := `m.id, m.kind, m.text, '', '', '', NULL`
	from := `FROM messages m`
	if match != nil {
		cols = `m.id, m.kind, m.text, COALESCE(mm.file_name, ''), COALESCE(p.name, ''), COALESCE(p.options_json, ''), NULL`
		from = `FROM messages m
			LEFT JOIN message_media mm ON mm.chat_jid = m.chat_jid AND mm.message_id = m.id
			LEFT JOIN polls p ON p.chat_jid = m.chat_jid AND p.message_id = m.id`
		if len(match.mentions) > 0 {
			cols = strings.TrimSuffix(cols, `NULL`) + fmt.Sprintf(`(SELECT group_concat(e.data, char(31))
				FROM message_entities e WHERE e.chat_jid = m.chat_jid AND e.message_id = m.id
				AND e.type = %d AND e.data IS NOT NULL)`, int(textfmt.Mention))
		}
	}
	where := ` WHERE m.chat_jid = ? AND ` + visibleRow("m") + fmt.Sprintf(` AND m.deleted = 0 AND m.kind <> %d`, int(model.KindPinNotice))
	args := []any{chatJID}
	switch {
	case q.Self:
		where += ` AND m.from_me <> 0`
	case len(q.Senders) > 0:
		where += ` AND m.from_me = 0 AND m.sender_jid IN (` + placeholders(len(q.Senders)) + `)`
		for _, j := range q.Senders {
			args = append(args, j)
		}
	}
	if !q.From.IsZero() {
		where += ` AND m.ts >= ?`
		args = append(args, unixCeil(q.From))
	}
	if !q.Before.IsZero() {
		where += ` AND m.ts < ?`
		args = append(args, unixCeil(q.Before))
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` `+from+where+` ORDER BY m.ts DESC, m.seq DESC, m.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		if searchRowHook != nil {
			searchRowHook()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var r searchRow
		if err := rows.Scan(&r.id, &r.kind, &r.text, &r.fileName, &r.pollName, &r.pollOptions, &r.mentions); err != nil {
			return nil, err
		}
		if match != nil && !match.matches(r) {
			continue
		}
		if ids = append(ids, r.id); len(ids) == limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, ctx.Err()
}

// messagesByID reads the listed messages of a chat (with entities) in the
// order of ids. IDs no longer stored are left out.
func (s *Store) messagesByID(chatJID string, ids []string) ([]model.Message, error) {
	byID := make(map[string]model.Message, len(ids))
	err := inChunks(ids, func(chunk []any, marks string) error {
		rows, err := s.db.Query(`SELECT `+messageCols+` `+messageFrom+`
			WHERE m.chat_jid = ? AND m.id IN (`+marks+`)`, append([]any{chatJID}, chunk...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanMessage(rows)
			if err != nil {
				return err
			}
			byID[m.ID] = m
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	out := make([]model.Message, 0, len(ids))
	for _, id := range ids {
		if m, ok := byID[id]; ok {
			out = append(out, m)
		}
	}
	if err := s.loadEntities(chatJID, out); err != nil {
		return nil, err
	}
	return out, nil
}

// MessageSenders returns who wrote the visible, not deleted messages of
// chatJID (pin notices left out), most recent activity first (time, then
// arrival sequence; ties by JID): the stored sender JIDs of incoming
// messages, and SelfSender once for all of our own. Senders are as stored
// (the backend canonicalises them); empty ones are left out.
func (s *Store) MessageSenders(ctx context.Context, chatJID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT CASE WHEN m.from_me <> 0 THEN ? ELSE m.sender_jid END AS who
		FROM messages m WHERE m.chat_jid = ? AND `+visibleRow("m")+fmt.Sprintf(` AND m.deleted = 0 AND m.kind <> %d`, int(model.KindPinNotice))+`
		GROUP BY who HAVING who <> ''
		ORDER BY MAX(m.ts) DESC, MAX(COALESCE(m.seq, 0)) DESC, who`, SelfSender, chatJID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var j string
		if err := rows.Scan(&j); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, errors.Join(rows.Err(), ctx.Err())
}
