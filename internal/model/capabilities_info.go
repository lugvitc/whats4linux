package model

import (
	"context"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // Packaged installs may lack a system time zone database.
)

// GroupInfo is the metadata and membership of a group or community parent.
type GroupInfo struct {
	JID, Name, Topic  string
	OwnerJID          string
	CreatedAt         time.Time
	Locked            bool // only admins edit info
	Announce          bool // only admins send
	AdminAddOnly      bool // only admins add members
	ApproveNewMembers bool // admins review join requests
	ParentJID         string
	IsParent          bool
	IsDefaultSub      bool
	ParticipantCount  int
	Members           []Member // admins first, then by name (see Member)
	SelfIsAdmin       bool
	SelfIsMember      bool          // false after leaving
	DisappearingTimer time.Duration // 0 = off; one of DisappearingTimers
}

// ContactInfo is the profile of a user shown in the contact info panel.
type ContactInfo struct {
	JID, Phone        string
	Name, PushName    string
	About             string // "" = none / hidden
	AboutAt           time.Time
	IsBusiness        bool
	Blocked           bool
	DisappearingTimer time.Duration // of the direct chat; 0 = off; one of DisappearingTimers
}

// GroupService reads group details and leaves groups. Never call on the GTK
// main thread.
type GroupService interface {
	GroupDetails(ctx context.Context, chatID string) (GroupInfo, error) // network
	LeaveGroup(ctx context.Context, chatID string) error                // EventGroupUpdate + EventChatUpdate follow
}

// ContactInfoService reads a contact's profile. Never call on the GTK main
// thread.
type ContactInfoService interface {
	ContactDetails(ctx context.Context, jid string) (ContactInfo, error) // may use network for About
}

// BusinessProfileService is separate from AccountEditor. An unavailable
// business profile must never prevent editing the personal profile.
type BusinessProfileService interface {
	GetMyBusinessProfile(ctx context.Context) (BusinessProfile, error) // ErrNotFound when not a business account
	UpdateBusinessProfile(ctx context.Context, update BusinessProfileUpdate) error
}

// BusinessCover resolves an optional cover off the UI thread.
type BusinessCover interface {
	CoverPhotoPath(ctx context.Context, id, directPath string) (string, error)
}

// BusinessCategory is a category shown on a WhatsApp Business profile.
type BusinessCategory struct {
	ID, Name string
}

// BusinessHoursConfig is one opening-hours line of a business profile.
type BusinessHoursConfig struct {
	DayOfWeek, Mode string
	OpenTime        string
	CloseTime       string
}

// BusinessHoursDay is one opening-hours entry in an update.
type BusinessHoursDay struct {
	DayOfWeek, Mode string
	OpenTime        int
	CloseTime       int
}

// BusinessHoursUpdate replaces a business profile's opening hours.
type BusinessHoursUpdate struct {
	TimeZone string
	Days     []BusinessHoursDay
}

// BusinessProfile is the logged-in account's own WhatsApp Business profile.
type BusinessProfile struct {
	JID                   string
	Description           string
	Address               string
	Email                 string
	Websites              []string
	CoverPhotoID          string
	CoverPhotoDirectPath  string
	Categories            []BusinessCategory
	BusinessHoursTimeZone string
	BusinessHours         []BusinessHoursConfig
}

// BusinessProfileUpdate is the editable subset of a business profile. A nil
// field means leave unchanged; a non-nil empty value clears the field.
type BusinessProfileUpdate struct {
	Address     *string
	Email       *string
	Description *string
	Websites    *[]string
	Categories  *[]BusinessCategory
	Hours       *BusinessHoursUpdate
}

var businessProfileDays = map[string]struct{}{
	"sun": {}, "mon": {}, "tue": {}, "wed": {}, "thu": {}, "fri": {}, "sat": {},
}

var businessProfileHourModes = map[string]struct{}{
	"specific_hours": {}, "open_24h": {}, "appointment_only": {},
}

// Validate checks u against WhatsApp's business profile rules and wraps
// ErrInvalid.
func (u BusinessProfileUpdate) Validate() error {
	if u.Address == nil && u.Email == nil && u.Description == nil && u.Websites == nil && u.Categories == nil && u.Hours == nil {
		return fmt.Errorf("%w: business profile update is empty", ErrInvalid)
	}
	if u.Address != nil && len(*u.Address) > 512 {
		return fmt.Errorf("%w: business address exceeds 512 bytes", ErrInvalid)
	}
	if u.Description != nil && len(*u.Description) > 1024 {
		return fmt.Errorf("%w: business description exceeds 1024 bytes", ErrInvalid)
	}
	if u.Email != nil {
		if len(*u.Email) > 320 {
			return fmt.Errorf("%w: business email exceeds 320 bytes", ErrInvalid)
		}
		if *u.Email != "" {
			parsed, err := mail.ParseAddress(*u.Email)
			if err != nil || parsed.Address != *u.Email {
				return fmt.Errorf("%w: business email is invalid", ErrInvalid)
			}
		}
	}
	if u.Websites != nil {
		if len(*u.Websites) > 2 {
			return fmt.Errorf("%w: business profile must contain at most 2 websites", ErrInvalid)
		}
		for _, website := range *u.Websites {
			if len(website) > 2048 {
				return fmt.Errorf("%w: business website exceeds 2048 bytes", ErrInvalid)
			}
			parsed, err := url.ParseRequestURI(website)
			if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				return fmt.Errorf("%w: business website is not an absolute HTTP URL", ErrInvalid)
			}
		}
	}
	if u.Categories != nil {
		if len(*u.Categories) > 3 {
			return fmt.Errorf("%w: business profile must contain at most 3 categories", ErrInvalid)
		}
		for _, c := range *u.Categories {
			name := strings.TrimSpace(c.Name)
			if name == "" {
				return fmt.Errorf("%w: business category name is required", ErrInvalid)
			}
			if len(name) > 128 || len(c.ID) > 64 {
				return fmt.Errorf("%w: business category is too long", ErrInvalid)
			}
		}
	}
	if u.Hours != nil {
		if err := u.Hours.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks h against WhatsApp's business hours rules and wraps
// ErrInvalid.
func (h BusinessHoursUpdate) Validate() error {
	tz := strings.TrimSpace(h.TimeZone)
	if tz == "" || tz == "Local" || len(tz) > 128 {
		return fmt.Errorf("%w: business hours timezone is invalid", ErrInvalid)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("%w: business hours timezone is invalid", ErrInvalid)
	}
	if len(h.Days) > 7 {
		return fmt.Errorf("%w: business hours must contain at most 7 days", ErrInvalid)
	}
	seen := make(map[string]struct{}, len(h.Days))
	for _, day := range h.Days {
		if _, ok := businessProfileDays[day.DayOfWeek]; !ok {
			return fmt.Errorf("%w: invalid business hours day %q", ErrInvalid, day.DayOfWeek)
		}
		if _, ok := seen[day.DayOfWeek]; ok {
			return fmt.Errorf("%w: duplicate business hours day %q", ErrInvalid, day.DayOfWeek)
		}
		seen[day.DayOfWeek] = struct{}{}
		if _, ok := businessProfileHourModes[day.Mode]; !ok {
			return fmt.Errorf("%w: invalid business hours mode %q", ErrInvalid, day.Mode)
		}
		if day.Mode == "specific_hours" {
			if day.OpenTime < 0 || day.OpenTime > 1439 || day.CloseTime < 0 || day.CloseTime > 1439 || day.OpenTime == day.CloseTime {
				return fmt.Errorf("%w: invalid specific hours for %s", ErrInvalid, day.DayOfWeek)
			}
		} else if day.OpenTime != 0 || day.CloseTime != 0 {
			return fmt.Errorf("%w: %s mode does not accept open or close times", ErrInvalid, day.Mode)
		}
	}
	return nil
}

// Blocker blocks, unblocks and reports. Network I/O; never call on the GTK
// main thread.
type Blocker interface {
	SetBlocked(ctx context.Context, jid string, blocked bool) error // EventBlockChanged follows
	IsBlocked(ctx context.Context, jid string) (bool, error)
	ReportChat(ctx context.Context, chatID string) error // ErrUnsupported if the protocol offers no way
}

// GalleryKind selects a section of the chat info gallery. Append only.
type GalleryKind int

const (
	GalleryMedia GalleryKind = iota // images, videos, GIFs
	GalleryLinks                    // messages with URL entities
	GalleryDocs                     // documents
)

// MediaGallery pages a chat's media, links and documents. Disk I/O; never
// call on the GTK main thread.
type MediaGallery interface {
	// ChatGallery pages a chat's media/links/docs newest→oldest, strictly before `before` (nil = newest).
	ChatGallery(ctx context.Context, chatID string, kind GalleryKind, limit int, before *Cursor) ([]Message, error)
}
