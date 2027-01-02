package model

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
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
	ID                              string
	ChatID                          string
	ChatName                        string
	HostName                        string
	FromMe, Legacy                  bool
	CreatedAt                       time.Time
	ExtraGuestsAllowed, HasReminder bool
	ReminderOffsetSec               int64
	HostJID                         string
	CoverPath                       string // local cached thumbnail, only for timeline cards
	Title                           string
	Description                     string
	Location                        string
	JoinLink                        string
	IsCall                          bool
	StartAt                         time.Time
	EndAt                           time.Time
	Canceled                        bool
	Invited                         int
	Going                           int
	Maybe                           int
	SelfRSVP                        EventRSVP

	// An invite has a separate event identity and can only be opened on
	// the primary phone. ID remains the chat message ID.
	Invite, Unavailable               bool
	InviteID                          string
	InviteUpdatedUS, InviteeUpdatedUS int64
}

// PrimaryOnly also protects old text summaries with no response target.
func (e CalendarEvent) PrimaryOnly() bool { return e.Invite || e.Legacy }

// NewEvent describes a calendar event to create and send in a chat.
type NewEvent struct {
	Title              string
	Description        string
	Location           string
	StartAt            time.Time
	EndAt              time.Time // optional; zero means no end time
	IsCall             bool
	Canceled           bool
	JoinLink           string
	ExtraGuestsAllowed bool
	HasReminder        bool
	ReminderOffsetSec  int64
}

// Validate checks n against basic event rules and wraps ErrInvalid.
func (n NewEvent) Validate() error {
	if strings.TrimSpace(n.Title) == "" {
		return fmt.Errorf("%w: event name is required", ErrInvalid)
	}
	if !utf8.ValidString(n.Title) || !utf8.ValidString(n.Description) || !utf8.ValidString(n.Location) {
		return fmt.Errorf("%w: invalid event text", ErrInvalid)
	}
	if utf8.RuneCountInString(n.Title) > 100 || utf8.RuneCountInString(n.Description) > 2048 || utf8.RuneCountInString(n.Location) > 512 {
		return fmt.Errorf("%w: event text too long", ErrInvalid)
	}
	if n.JoinLink != "" && !ValidCallLink(n.JoinLink) {
		return fmt.Errorf("%w: invalid WhatsApp call link", ErrInvalid)
	}
	if n.StartAt.IsZero() || n.StartAt.Unix() <= 0 {
		return fmt.Errorf("%w: event start time is required", ErrInvalid)
	}
	if !n.EndAt.IsZero() && n.EndAt.Unix() <= n.StartAt.Unix() {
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
// A nonempty ID alongside an error identifies an existing retryable row.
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

// ValidCallLink restricts event actions to HTTPS WhatsApp call links.
func ValidCallLink(raw string) bool {
	if len(raw) > 512 || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "call.whatsapp.com") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	kind, code, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	return ok && (kind == "video" || kind == "voice" || kind == "audio") && code != "" && !strings.ContainsAny(code, "/ \t\r\n")
}

type EventGuest struct {
	JID, Name string
	Response  EventRSVP
	At        time.Time
	Self      bool
}

type EventGuests interface {
	EventGuests(context.Context, string, string) ([]EventGuest, error)
}

func (ev CalendarEvent) Draft() NewEvent {
	return NewEvent{
		Title: ev.Title, Description: ev.Description, Location: ev.Location,
		StartAt: ev.StartAt, EndAt: ev.EndAt, IsCall: ev.IsCall, JoinLink: ev.JoinLink,
		ExtraGuestsAllowed: ev.ExtraGuestsAllowed, HasReminder: ev.HasReminder,
		ReminderOffsetSec: ev.ReminderOffsetSec,
	}
}
func (ev CalendarEvent) Ended(now time.Time) bool {
	end := ev.EndAt
	if end.IsZero() {
		end = ev.StartAt
	}
	return !end.IsZero() && !end.After(now)
}
