package model

import "context"

// Sticker identifies a WebP by content, independent of the source chat.
// Download references never leave the backend.
type Sticker struct {
	ID       string
	Favorite bool
	LastSent int64 // Unix seconds, zero for stickers only received
}

// StickerLibrary is optional. Paths refer to the account media cache.
// A local favorite overrides the synced value on this desktop only.
type StickerLibrary interface {
	Stickers(context.Context) ([]Sticker, error)
	StickerPath(context.Context, string) (string, error)
	SetStickerFavorite(context.Context, string, bool) error
}
