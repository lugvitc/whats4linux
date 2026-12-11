package model

import "context"

// Backend is the contract between the UI and the messaging layer.
type Backend interface {
	Login(ctx context.Context) error
	Self(ctx context.Context) (Profile, error)
	ListChats(ctx context.Context) ([]Chat, error)
	// FetchMessages returns up to limit messages strictly older than before
	// (nil = latest), ordered oldest→newest.
	FetchMessages(ctx context.Context, chatID string, limit int, before *Cursor) ([]Message, error)
	SendText(ctx context.Context, chatID, text string) (Message, error)
	MarkRead(ctx context.Context, chatID string, messageIDs []string) error
	AvatarPath(ctx context.Context, jid string) (string, error) // "" → draw initials
	Events() <-chan Event
	Close() error
}
