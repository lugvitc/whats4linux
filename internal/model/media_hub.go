package model

import "context"

// GlobalMediaGallery pages media, links, and documents across all chats.
type GlobalMediaGallery interface {
	GlobalGallery(ctx context.Context, kind GalleryKind, limit int, before *Cursor) ([]Message, error)
}
