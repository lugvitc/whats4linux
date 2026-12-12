package model

import (
	"context"
	"time"
)

// Community is an entry of the communities list.
type Community struct {
	JID, Name  string
	GroupCount int // linked groups known locally
}

// CommunityGroup is a group linked to a community.
type CommunityGroup struct {
	JID, Name      string
	IsAnnouncement bool
}

// CommunityDetails is a community with its linked groups.
type CommunityDetails struct {
	JID, Name, Topic string
	CreatedAt        time.Time
	MemberCount      int
	Announcement     *CommunityGroup // nil = none known
	Groups           []CommunityGroup
}

// CommunityService lists communities and their groups. Disk and/or network
// I/O; never call on the GTK main thread.
type CommunityService interface {
	ListCommunities(ctx context.Context) ([]Community, error)
	CommunityInfo(ctx context.Context, communityJID string) (CommunityDetails, error)
}

// ChannelLister lists followed channels as chats (Kind ChatNewsletter).
// *backend.Backend already implements it (chats.go). Never call on the GTK
// main thread.
type ChannelLister interface {
	ListChannels(ctx context.Context) ([]Chat, error)
}
