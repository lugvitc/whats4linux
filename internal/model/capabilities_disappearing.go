package model

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// DisappearingTimers are the disappearing-message durations WhatsApp
// offers, ascending; 0 turns disappearing messages off. Do not modify.
var DisappearingTimers = []time.Duration{0, 24 * time.Hour, 7 * 24 * time.Hour, 90 * 24 * time.Hour}

// CheckDisappearingTimer returns nil when d is one of DisappearingTimers,
// else an error wrapping ErrInvalid.
func CheckDisappearingTimer(d time.Duration) error {
	if !slices.Contains(DisappearingTimers, d) {
		return fmt.Errorf("%w: disappearing timer %v", ErrInvalid, d)
	}
	return nil
}

// DisappearingSetter sets a chat's disappearing-messages timer (the
// current value is GroupInfo.DisappearingTimer / ContactInfo.
// DisappearingTimer). Network I/O; never call on the GTK main thread.
type DisappearingSetter interface {
	// SetDisappearingTimer sets the timer of a direct chat or group (0 =
	// off). Errors: ErrInvalid (d not in DisappearingTimers), ErrNotFound
	// (unknown chat), ErrNotAllowed (group where only admins may change
	// settings and we are not one), ErrUnsupported (channels, broadcast
	// lists). EventGroupUpdate follows for groups, EventChatUpdate for
	// direct chats.
	SetDisappearingTimer(ctx context.Context, chatID string, d time.Duration) error
}
