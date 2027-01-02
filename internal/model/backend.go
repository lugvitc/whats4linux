package model

import "context"

// Auth is the account half of the backend contract.
type Auth interface {
	// Linked reports whether the device is linked to an account, which
	// tells what to show before Login has answered. It does no I/O.
	Linked() bool
	// Login starts the login flow; progress arrives as EventQR/EventStatus.
	Login(ctx context.Context) error
	// Logout unlinks the device; EventLoggedOut follows.
	Logout(ctx context.Context) error
	Self(ctx context.Context) (Profile, error)
}

// Chats lists conversations and acknowledges reading them.
type Chats interface {
	ListChats(ctx context.Context) ([]Chat, error)
	MarkRead(ctx context.Context, chatID string, messageIDs []string) error
}

// Messages reads and sends chat messages.
type Messages interface {
	// FetchMessages returns up to limit messages strictly older than before
	// (nil = latest), ordered oldest→newest.
	FetchMessages(ctx context.Context, chatID string, limit int, before *Cursor) ([]Message, error)
	// SendText sends WhatsApp markup; the returned message carries the
	// plain text and entities from textfmt.Parse.
	SendText(ctx context.Context, chatID, markup string) (Message, error)
}

// Avatars resolves locally cached profile pictures.
type Avatars interface {
	AvatarPath(ctx context.Context, jid string) (string, error) // "" → draw initials
}

// Backend is the contract between the UI and the messaging layer.
type Backend interface {
	Auth
	Chats
	Messages
	Avatars
	Events() <-chan Event
	Close() error
}
