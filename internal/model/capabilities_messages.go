package model

import (
	"context"
	"time"
)

// SendOptions modifies how a message is sent.
type SendOptions struct {
	QuoteSelection string // exact substring of the original plain text or caption
	QuotedID       string // message being replied to; "" = none
}

// IsZero reports whether o requests a plain send.
func (o SendOptions) IsZero() bool { return o == SendOptions{} }

// PinnedMessage is an active pin in a chat.
type PinnedMessage struct {
	MessageID string
	SenderID  string // who pinned it
	PinnedAt  time.Time
	ExpiresAt time.Time // zero = never
	Kind      MessageKind
	Text      string
	Entities  []Entity
}

// RecipientStatus is one recipient's delivery state of a message we sent.
type RecipientStatus struct {
	JID, Name                     string
	Status                        MessageStatus
	DeliveredAt, ReadAt, PlayedAt time.Time // zero = not yet / unknown
}

// MessageInfo is the delivery report of a message we sent.
type MessageInfo struct {
	ChatID, MessageID string
	SentAt            time.Time
	Status            MessageStatus // aggregate (messages.status)
	// Recipients: groups — one entry per member except us; direct chats —
	// exactly one entry, the peer (its delivered/read/played times).
	Recipients []RecipientStatus
}

// MessageActions: reply, react, pin, delete, info. All perform disk and/or
// network I/O; never call on the GTK main thread. Unknown chats or messages
// return ErrNotFound.
type MessageActions interface {
	// SendTextWith is SendText with options; the echo/result carries ReplyToID and Quote.
	SendTextWith(ctx context.Context, chatID, markup string, opts SendOptions) (Message, error)
	// React sets our reaction; "" removes it. EventReaction follows.
	React(ctx context.Context, chatID, messageID, emoji string) error
	// PinMessage pins (7 days, WhatsApp default) or unpins for everyone. EventPinsChanged follows.
	PinMessage(ctx context.Context, chatID, messageID string, pin bool) error
	// ListPinned returns active pins, oldest pin first.
	ListPinned(ctx context.Context, chatID string) ([]PinnedMessage, error)
	// DeleteForMe removes messages locally (and syncs to our devices). EventMessageRemoved follows.
	DeleteForMe(ctx context.Context, chatID string, messageIDs []string) error
	// Revoke deletes for everyone: ErrNotAllowed (not ours / not admin), ErrExpired (window passed).
	// EventMessageDeleted follows.
	Revoke(ctx context.Context, chatID, messageID string) error
	// MessageInfoOf reports delivery state; ErrNotAllowed for messages not from us.
	MessageInfoOf(ctx context.Context, chatID, messageID string) (MessageInfo, error)
}

// LinkPreviewer downloads a preview poster when only a reference was shipped.
// *backend.Backend already implements it (media.go). It returns the cached
// file path ("" when the preview has no poster). Network and disk I/O; never
// call on the GTK main thread.
type LinkPreviewer interface {
	LinkPreviewImagePath(ctx context.Context, chatID, messageID string) (string, error)
}

// MessageRetrier resubmits one failed outgoing row with its original ID.
type MessageRetrier interface {
	RetryMessage(ctx context.Context, chatID, messageID string) error
}
