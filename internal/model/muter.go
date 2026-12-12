package model

import (
	"context"
	"time"
)

// TimedMuter is an optional backend capability: mute a chat until a time
// (zero = forever), like WhatsApp's 8 hours / 1 week / Always choices. The
// mute is announced with EventChatMuted, whose Chat carries MutedUntil.
// It performs network and disk I/O; never call it on the GTK main thread.
type TimedMuter interface {
	MuteChatFor(ctx context.Context, chatID string, until time.Time) error
}
