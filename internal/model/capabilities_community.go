package model

import (
	"context"
	"time"
)

// Community is an entry of the communities list.
type Community struct {
	JID, Name string
	// GroupCount is the number of groups linked to the community without
	// its announcement group (WhatsApp's own count), the same groups the
	// community home lists (CommunityDetails.Groups, joined and joinable)
	// once they are known; until then the groups known locally.
	GroupCount      int
	AnnouncementJID string // default subgroup, even before its first message
}

// CommunityGroup is a group linked to a community. IsJoined: we are a
// participant; a group we are not in must not be opened (we cannot read or
// send there).
type CommunityGroup struct {
	JID, Name        string
	IsAnnouncement   bool
	IsJoined         bool
	MemberCount      int
	ApprovalRequired bool
	Pending          bool
}

// CommunityDetails is a community with its linked groups.
type CommunityDetails struct {
	JID, Name, Topic string
	CreatedAt        time.Time
	MemberCount      int             // community members (its announcement group's size); 0 = unknown
	Announcement     *CommunityGroup // nil = none known
	Groups           []CommunityGroup
}

// CommunityService lists communities and their groups. Disk and/or network
// I/O; never call on the GTK main thread.
type CommunityService interface {
	ListCommunities(ctx context.Context) ([]Community, error)
	CommunityInfo(ctx context.Context, communityJID string) (CommunityDetails, error)
}

// CommunityCache is an optional extension of CommunityService: the
// locally stored details of a community (name and linked groups; no topic
// or member count), without network I/O, to show while CommunityInfo
// waits for WhatsApp. ErrNotFound when nothing is stored. Disk I/O; never
// call it on the GTK main thread.
type CommunityCache interface {
	CachedCommunityInfo(ctx context.Context, communityJID string) (CommunityDetails, error)
}

// ChannelLister lists followed channels as chats (Kind ChatNewsletter).
// *backend.Backend already implements it (chats.go). Never call on the GTK
// main thread.
type ChannelLister interface {
	ListChannels(ctx context.Context) ([]Chat, error)
}

// CommunityManager changes community membership only after an explicit user action.
type CommunityManager interface {
	CreateCommunity(ctx context.Context, name string) (Community, error)
	CreateCommunityGroup(ctx context.Context, parent, name string) error
	LinkCommunityGroup(ctx context.Context, parent, group string) error
}
