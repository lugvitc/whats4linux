package model

import (
	"context"
	"time"
)

// StatusBroadcastJID is the chat of status updates.
const StatusBroadcastJID = "status@broadcast"

// StatusGroup is one sender's status updates.
type StatusGroup struct {
	SenderID, Name string
	Updates        []Message // oldest→newest, last 24 h; Media set for media updates
	LastAt         time.Time
	// Viewed holds the IDs of Updates shown in the story viewer this
	// session (MarkStatusViewed); the list's ring greys when every update
	// is viewed.
	Viewed []string
}

// StatusService reads status updates (EventStatusUpdate announces new
// ones). Disk I/O; never call on the GTK main thread.
type StatusService interface {
	// StatusUpdates groups the last 24 h of status updates by sender, newest group first.
	StatusUpdates(ctx context.Context) ([]StatusGroup, error)
	// MarkStatusViewed records that status statusID of posterJID was
	// displayed and sends its receipt once per update and session: type
	// "read" (the poster sees us as a viewer) when the local read-receipt
	// setting is on, else "read-self" (only our own devices learn it).
	// Our own statuses are recorded but never get a receipt. A failed send
	// is returned and may be retried by a later call. Network I/O; never
	// call it on the GTK main thread.
	MarkStatusViewed(ctx context.Context, posterJID, statusID string) error
}

// StatusResponses sends only to the author of an incoming update.
type StatusResponses interface {
	ReplyStatus(ctx context.Context, id, text string) error
	LikeStatus(ctx context.Context, id string, like bool) error
}

// StatusAudience is the current account setting. List holds the selected
// contacts (whitelist) or exceptions (blacklist), sorted by JID.
type StatusAudience struct {
	Mode string
	List []string
}

type StatusPost struct {
	Text       string
	Background uint32
	Font       int32
	Media      *Attachment
	Audience   StatusAudience
}

type StatusPublisher interface {
	StatusPrivacy(context.Context) (StatusAudience, error)
	PostStatus(context.Context, StatusPost) error
	OwnStatus(context.Context) (StatusGroup, error)
}

// StatusStyle is WhatsApp's background ARGB and font preset for a text update.
type StatusStyle struct {
	Background uint32
	Font       int32
}

// StatusVisibility hides updates on this device without blocking the sender.
type StatusVisibility interface {
	HiddenStatusSenders(context.Context) (map[string]bool, error)
	SetStatusHidden(ctx context.Context, jid string, hidden bool) error
}
