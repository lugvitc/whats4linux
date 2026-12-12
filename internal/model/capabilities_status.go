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
}

// StatusService reads status updates (EventStatusUpdate announces new
// ones). Disk I/O; never call on the GTK main thread.
type StatusService interface {
	// StatusUpdates groups the last 24 h of status updates by sender, newest group first.
	StatusUpdates(ctx context.Context) ([]StatusGroup, error)
}
