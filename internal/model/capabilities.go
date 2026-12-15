package model

import "context"

// Optional backend capabilities. The UI type-asserts them on Backend and
// degrades gracefully when a backend lacks one.

// Member is a group participant.
type Member struct {
	JID     string // canonical JID ("<digits>@s.whatsapp.net", or "<id>@lid" when unmapped)
	Name    string // best known name; "" when none is known
	Phone   string // formatted phone number; "" when not a phone-number JID
	IsAdmin bool
	// IsSuperAdmin marks the group creator/owner (IsAdmin is also set).
	IsSuperAdmin bool // group creator/owner
}

// CanMentionAll follows WhatsApp's group size and admin rule.
func CanMentionAll(count int, admin bool) bool {
	return count > 0 && (count <= 32 || admin)
}

// GroupMembers lists a group's participants (performs network I/O).
type GroupMembers interface {
	GroupMembers(ctx context.Context, chatID string) ([]Member, error)
}

// CachedGroupMembers provides immediate suggestions while GroupMembers loads.
// The result may be stale and is only for use in the mention picker.
type CachedGroupMembers interface {
	CachedGroupMembers(ctx context.Context, chatID string) []Member
}

// TypingSender sends our typing state for a chat: typing=true is
// "composing", false is "paused" (performs network I/O).
type TypingSender interface {
	SetTyping(ctx context.Context, chatID string, typing bool) error
}
