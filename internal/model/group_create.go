package model

import "context"

// GroupCreator creates a new standalone WhatsApp group chat.
type GroupCreator interface {
	CreateGroup(ctx context.Context, name string, participants []string) (Chat, error)
}
