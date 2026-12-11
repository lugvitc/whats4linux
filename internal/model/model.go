// Package model defines the UI-facing domain types and backend contract.
package model

import "time"

// ChatKind distinguishes direct chats from groups.
type ChatKind int

const (
	ChatDirect ChatKind = iota
	ChatGroup
)

// MessageStatus is the delivery state of a message; ordered by progress.
type MessageStatus int

const (
	StatusPending MessageStatus = iota
	StatusSent
	StatusDelivered
	StatusRead
)

// MessageKind is the content type of a message.
type MessageKind int

const (
	KindText MessageKind = iota
	KindImage
	KindVideo
	KindAudio
	KindDocument
	KindSticker
	KindPoll
	KindLocation
	KindContact
	KindDeleted
	KindUnsupported
)

// Chat is a conversation list entry.
type Chat struct {
	ID, Name    string
	Kind        ChatKind
	LastMessage string // plain text; caption or "" for media
	LastKind    MessageKind
	LastSender  string // display name of group sender; "" for direct chats
	LastFromMe  bool
	LastStatus  MessageStatus
	LastAt      time.Time
	Unread      int
	Pinned      bool
	Muted       bool
	Archived    bool
}

// Message is a single chat message.
type Message struct {
	ID, ChatID           string
	SenderID, SenderName string
	FromMe               bool
	At                   time.Time
	Kind                 MessageKind
	Text                 string // plain text or caption
	FileName             string
	Status               MessageStatus
	Edited, Forwarded    bool
}

// Cursor is a pagination position ordered by time, then ID.
type Cursor struct {
	At time.Time
	ID string
}

// CursorOf returns the cursor positioned at message m.
func CursorOf(m Message) Cursor { return Cursor{At: m.At, ID: m.ID} }

// Before reports whether c sorts strictly before other (At, then ID).
func (c Cursor) Before(other Cursor) bool {
	if c.At.Equal(other.At) {
		return c.ID < other.ID
	}
	return c.At.Before(other.At)
}

// Profile identifies the logged-in account.
type Profile struct{ JID, Name string }

// LoginStatus is the login flow state.
type LoginStatus string

const (
	LoginQR        LoginStatus = "qr"
	LoginLoggedIn  LoginStatus = "logged_in"
	LoginLoggedOut LoginStatus = "logged_out"
	LoginTimeout   LoginStatus = "timeout"
)

// EventType discriminates Event payloads.
type EventType int

const (
	EventQR EventType = iota
	EventStatus
	EventNewMessage
	EventChatListRefresh
	EventMessageStatus
	EventChatMuted
)

// Event is an asynchronous notification from the backend.
type Event struct {
	Type       EventType
	QR         string
	Status     LoginStatus
	Message    *Message
	ChatID     string
	MessageIDs []string
	NewStatus  MessageStatus
	Muted      bool
}
