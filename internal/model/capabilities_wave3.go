package model

import (
	"context"
	"errors"
	"time"
)

// Edit, forward and star (wave 3).

// ErrUnconfirmed: a request went out but its outcome is unknown (the
// server's answer timed out or the connection dropped after the write);
// the other side may have applied it.
var ErrUnconfirmed = errors.New("outcome unknown")

// ErrTooLarge: a file is larger than WhatsApp accepts for sending (e.g.
// old media a forward would have to upload again).
var ErrTooLarge = errors.New("file too large")

// ForwardedManyScore is the forwarding score from which WhatsApp labels a
// message "Forwarded many times" and lets it be forwarded to one chat at a
// time.
const ForwardedManyScore = 5

// MaxForwardChats is how many chats one forward may go to (WhatsApp's
// limit).
const MaxForwardChats = 5

// ServerClock is the backend's estimate of WhatsApp's server time (the
// local clock corrected by the offset the server reported). Local work
// only; safe on the GTK main thread.
type ServerClock interface {
	ServerNow() time.Time
}

// MessageEditor edits our own sent messages. Network and disk I/O; never
// call on the GTK main thread.
type MessageEditor interface {
	// EditMessage replaces the text (or caption) of our message with
	// markup and returns it as stored. The change is stored and announced
	// (EventMessageUpdate) before it is sent. A send that provably never
	// left restores the previous text (announced again, unless another
	// edit replaced ours meanwhile) and returns the error with the stored
	// message; a send whose outcome is unknown keeps the new text and
	// returns it with an error matching ErrUnconfirmed. ErrInvalid: blank
	// or oversized markup; ErrNotAllowed: not editable (see
	// view.CanEdit); ErrExpired: the server's edit window passed.
	EditMessage(ctx context.Context, chatID, messageID, markup string) (Message, error)
}

// MessageForwarder forwards stored messages to other chats. Network and
// disk I/O; never call on the GTK main thread.
type MessageForwarder interface {
	// ForwardMessage sends a copy of message messageID of chatID to each
	// of toChatIDs (1..MaxForwardChats unique chats; one when the message
	// was forwarded many times). It returns the copies stored (each also
	// announced like a normal send; a copy whose send failed has
	// StatusFailed) and, when some chats failed, an error naming them.
	ForwardMessage(ctx context.Context, chatID, messageID string, toChatIDs []string) ([]Message, error)
}

// MessageStarrer stars messages and lists the starred ones. Disk I/O (and
// background network I/O); never call on the GTK main thread.
type MessageStarrer interface {
	// StarMessage stars or unstars a message (local first, then synced to
	// our other devices). EventMessageUpdate (Message set) follows.
	StarMessage(ctx context.Context, chatID, messageID string, star bool) error
	// StarredMessages lists starred messages, most recently starred first:
	// of one chat, or of every chat when chatID is "".
	StarredMessages(ctx context.Context, chatID string) ([]Message, error)
}
