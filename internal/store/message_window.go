package store

import (
	"fmt"
	"time"
)

type MessageWindow struct {
	Messages []DecodedMessage `json:"messages"`
	HasOlder bool             `json:"has_older"`
	HasNewer bool             `json:"has_newer"`
}

// GetMessageWindow returns a small, contiguous slice of local history around
// a message so search results can open without paging through the whole chat.
func (ms *MessageStore) GetMessageWindow(chatJID, messageID string, radius int) (*MessageWindow, error) {
	if radius <= 0 || radius > 50 {
		radius = 25
	}
	target, err := ms.GetDecodedMessage(chatJID, messageID)
	if err != nil {
		return nil, fmt.Errorf("load target message: %w", err)
	}
	timestamp, err := time.Parse(time.RFC3339, target.Info.Timestamp)
	if err != nil {
		return nil, err
	}
	older, err := ms.GetDecodedMessagesPaged(chatJID, timestamp.Unix(), messageID, radius)
	if err != nil {
		return nil, err
	}
	newer, hasNewer, err := ms.GetDecodedMessagesAfter(chatJID, timestamp.Unix(), messageID, radius)
	if err != nil {
		return nil, err
	}
	messages := make([]DecodedMessage, 0, len(older)+1+len(newer))
	messages = append(messages, older...)
	messages = append(messages, *target)
	messages = append(messages, newer...)
	return &MessageWindow{
		Messages: messages,
		HasOlder: len(older) > 0,
		HasNewer: hasNewer,
	}, nil
}

// GetDecodedMessagesAfter returns the next local page after a message cursor.
func (ms *MessageStore) GetDecodedMessagesAfter(chatJID string, afterTimestamp int64, afterID string, limit int) ([]DecodedMessage, bool, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	ids, hasNewer, err := ms.getMessageIDsAfter(chatJID, afterTimestamp, afterID, limit)
	if err != nil {
		return nil, false, err
	}
	messages := make([]DecodedMessage, 0, len(ids))
	for _, id := range ids {
		msg, err := ms.GetDecodedMessage(chatJID, id)
		if err != nil {
			return nil, false, err
		}
		messages = append(messages, *msg)
	}
	return messages, hasNewer, nil
}

func (ms *MessageStore) getMessageIDsAfter(chatJID string, afterTimestamp int64, afterID string, limit int) ([]string, bool, error) {
	rows, err := ms.db.Query(`
		SELECT message_id FROM messages
		WHERE chat_jid = ? AND (timestamp > ? OR (timestamp = ? AND message_id > ?))
		ORDER BY timestamp ASC, message_id ASC
		LIMIT ?`, chatJID, afterTimestamp, afterTimestamp, afterID, limit+1)
	if err != nil {
		return nil, false, err
	}
	ids := make([]string, 0, limit+1)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, false, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, false, err
	}
	hasNewer := len(ids) > limit
	if hasNewer {
		ids = ids[:limit]
	}
	return ids, hasNewer, nil
}
