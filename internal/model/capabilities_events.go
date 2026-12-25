package model

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// EventRSVP is a participant's response to a WhatsApp calendar event.
type EventRSVP int

const (
	EventRSVPNone EventRSVP = iota
	EventRSVPGoing
	EventRSVPMaybe
	EventRSVPDeclined
)

// CalendarEvent is a WhatsApp event shared inside a chat or group.
type CalendarEvent struct {
	ID          string
	ChatID      string
	ChatName    string
	HostName    string
	HostJID     string
	Title       string
	Description string
	Location    string
	JoinLink    string
	IsCall      bool
	StartAt     time.Time
	EndAt       time.Time
	Canceled    bool
	Invited     int
	Going       int
	Maybe       int
	SelfRSVP    EventRSVP
}

// NewEvent describes a calendar event to create and send in a chat.
type NewEvent struct {
	Title              string
	Description        string
	Location           string
	StartAt            time.Time
	EndAt              time.Time // optional; zero means no end time
	IsCall             bool
	ExtraGuestsAllowed bool
	HasReminder        bool
	ReminderOffsetSec  int64
}

// Validate checks n against basic event rules and wraps ErrInvalid.
func (n NewEvent) Validate() error {
	if strings.TrimSpace(n.Title) == "" {
		return fmt.Errorf("%w: event name is required", ErrInvalid)
	}
	if n.StartAt.IsZero() {
		return fmt.Errorf("%w: event start time is required", ErrInvalid)
	}
	if !n.EndAt.IsZero() && !n.EndAt.After(n.StartAt) {
		return fmt.Errorf("%w: event end time must be after start time", ErrInvalid)
	}
	return nil
}

// EventsService lists WhatsApp calendar events across chats.
// Optional interface asserted on Backend; never call on the GTK main thread.
type EventsService interface {
	ListEvents(ctx context.Context) ([]CalendarEvent, error)
}

// EventSender creates and sends a WhatsApp calendar event in a chat.
// Optional interface asserted on Backend; never call on the GTK main thread.
type EventSender interface {
	SendEvent(ctx context.Context, chatID string, ev NewEvent) (CalendarEvent, error)
}

// EventResponder records and sends the user's RSVP for a calendar event.
// Optional interface asserted on Backend; never call on the GTK main thread.
type EventResponder interface {
	RespondToEvent(ctx context.Context, chatID, eventID string, rsvp EventRSVP) (CalendarEvent, error)
}

// EventEditor edits an existing calendar event in a chat.
// Optional interface asserted on Backend; never call on the GTK main thread.
type EventEditor interface {
	EditEvent(ctx context.Context, chatID, eventID string, ev NewEvent) (CalendarEvent, error)
}
