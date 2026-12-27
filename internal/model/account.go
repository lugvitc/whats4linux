package model

import (
	"context"
	"time"
)

// AccountEditor changes the linked account. A nil picture removes it.
type AccountEditor interface {
	ProfileAbout(context.Context) (string, error)
	SetProfileName(context.Context, string) error
	SetProfileAbout(context.Context, string) error
	SetProfilePhoto(context.Context, []byte) error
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
