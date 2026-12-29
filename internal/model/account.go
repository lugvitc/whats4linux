package model

import (
	"context"
	"time"
)

// ProfileAbout includes a known expiry for changes made on this device.
// WhatsApp's user-info query only returns text for other updates.
type ProfileAbout struct {
	Text      string
	ExpiresAt time.Time
}

// AccountEditor changes the linked account. A nil picture removes it.
type AccountEditor interface {
	ProfileAbout(context.Context) (ProfileAbout, error)
	SetProfileName(context.Context, string) error
	SetProfileAbout(context.Context, string) error
	SetProfilePhoto(context.Context, []byte) error
}

// AboutEditor supports the emoji and expiry offered by newer linked devices.
type AboutEditor interface {
	SetTimedAbout(ctx context.Context, text, emoji string, duration time.Duration) error
}

type PrivacyKey string

const (
	PrivacyLastSeen PrivacyKey = "last"
	PrivacyOnline   PrivacyKey = "online"
	PrivacyPhoto    PrivacyKey = "profile"
	PrivacyAbout    PrivacyKey = "status"
	PrivacyGroups   PrivacyKey = "groupadd"
	PrivacyCalls    PrivacyKey = "calladd"
)

type PrivacyChoices map[PrivacyKey]string

type AccountPrivacy interface {
	PrivacyChoices(context.Context) (PrivacyChoices, error)
	SetPrivacyChoice(context.Context, PrivacyKey, string) error
	SetDefaultMessageTimer(context.Context, time.Duration) error
	BlockedContacts(context.Context) ([]string, error)
}
