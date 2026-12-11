package store

import (
	"database/sql"
	"io"
	"strings"

	xhtml "golang.org/x/net/html"
)

// MessageSearchResult is a text match in one chat's locally stored history.
type MessageSearchResult struct {
	MessageID string `json:"message_id"`
	Timestamp int64  `json:"timestamp"`
	Snippet   string `json:"snippet"`
}

// SearchMessages searches stored message text and media captions, newest first.
// The stored text contains markup, so matching is done against visible text.
// A nonzero time range limits results to [fromTimestamp, beforeTimestamp).
func (ms *MessageStore) SearchMessages(chatJID, term, sender string, fromTimestamp, beforeTimestamp int64, limit int) ([]MessageSearchResult, error) {
	results := make([]MessageSearchResult, 0)
	term = strings.ToLower(strings.TrimSpace(term))
	if chatJID == "" || (term == "" && sender == "" && fromTimestamp == 0 && beforeTimestamp == 0) {
		return results, nil
	}
	if fromTimestamp < 0 || beforeTimestamp < 0 || (beforeTimestamp != 0 && beforeTimestamp <= fromTimestamp) {
		return results, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}

	statement := `
		SELECT message_id, timestamp, text FROM messages
		WHERE chat_jid = ?`
	args := []any{chatJID}
	if term != "" {
		statement += " AND text IS NOT NULL AND text != ''"
	}
	if sender == "me" {
		statement += " AND is_from_me = 1"
	} else if sender != "" {
		statement += " AND is_from_me = 0 AND sender_jid = ?"
		args = append(args, sender)
	}
	if fromTimestamp != 0 {
		statement += " AND timestamp >= ?"
		args = append(args, fromTimestamp)
	}
	if beforeTimestamp != 0 {
		statement += " AND timestamp < ?"
		args = append(args, beforeTimestamp)
	}
	statement += " ORDER BY timestamp DESC, message_id DESC"
	rows, err := ms.db.Query(statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var result MessageSearchResult
		var storedText sql.NullString
		if err := rows.Scan(&result.MessageID, &result.Timestamp, &storedText); err != nil {
			return nil, err
		}
		plain := visibleMessageText(storedText.String)
		if term != "" && !strings.Contains(strings.ToLower(plain), term) {
			continue
		}
		if plain == "" {
			result.Snippet = "Media message"
		} else {
			result.Snippet = searchSnippet(plain, term)
		}
		results = append(results, result)
		if len(results) == limit {
			break
		}
	}
	return results, rows.Err()
}

// ListMessageSenders returns the authors present in one chat's stored history.
// Own messages use a stable "me" key even if the account's JID has changed.
func (ms *MessageStore) ListMessageSenders(chatJID string) ([]string, error) {
	rows, err := ms.db.Query(`
		SELECT CASE WHEN is_from_me = 1 THEN 'me' ELSE sender_jid END AS sender
		FROM messages
		WHERE chat_jid = ?
		GROUP BY sender
		ORDER BY MAX(timestamp) DESC`, chatJID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	senders := make([]string, 0)
	for rows.Next() {
		var sender string
		if err := rows.Scan(&sender); err != nil {
			return nil, err
		}
		if sender != "" {
			senders = append(senders, sender)
		}
	}
	return senders, rows.Err()
}

func visibleMessageText(storedText string) string {
	var builder strings.Builder
	tokenizer := xhtml.NewTokenizer(strings.NewReader(storedText))
	for {
		switch tokenizer.Next() {
		case xhtml.ErrorToken:
			if tokenizer.Err() == io.EOF {
				return strings.Join(strings.Fields(builder.String()), " ")
			}
			return strings.Join(strings.Fields(builder.String()), " ")
		case xhtml.TextToken:
			builder.Write(tokenizer.Text())
		case xhtml.StartTagToken, xhtml.EndTagToken, xhtml.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "br" || string(name) == "div" || string(name) == "p" {
				builder.WriteByte(' ')
			}
		}
	}
}

func searchSnippet(plain, term string) string {
	runes := []rune(plain)
	if len(runes) <= 240 {
		return plain
	}
	match := strings.Index(strings.ToLower(plain), term)
	if match < 0 {
		match = 0
	}
	start := len([]rune(plain[:match])) - 60
	if start < 0 {
		start = 0
	}
	end := min(start+240, len(runes))
	snippet := string(runes[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet += "…"
	}
	return snippet
}
