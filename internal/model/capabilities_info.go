package model

import (
	"context"
	"time"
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
