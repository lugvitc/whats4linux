package store

import (
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/query"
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
	olderRows, err := ms.db.Query(query.SelectMessagesByChatBeforeCursor, chatJID, timestamp.Unix(), messageID, radius+1)
	if err != nil {
		return nil, err
	}
	older, err := ms.decodeMessagePage(chatJID, olderRows, radius+1)
	if err != nil {
		return nil, err
	}
	hasOlder := len(older) > radius || len(older) == 0
	if len(older) > radius {
		older = older[1:]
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
		HasOlder: hasOlder,
		HasNewer: hasNewer,
	}, nil
}

// GetDecodedMessagesAfter returns the next local page after a message cursor.
func (ms *MessageStore) GetDecodedMessagesAfter(chatJID string, afterTimestamp int64, afterID string, limit int) ([]DecodedMessage, bool, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := ms.db.Query(query.SelectMessagesByChatAfterCursor, chatJID, afterTimestamp, afterID, limit+1)
	if err != nil {
		return nil, false, err
	}
	messages, err := ms.decodeMessagePage(chatJID, rows, limit+1)
	if err != nil {
		return nil, false, err
	}
	hasNewer := len(messages) > limit
	if hasNewer {
		messages = messages[:limit]
	}
	return messages, hasNewer, nil
}
