package backend

import (
	"context"
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

var (
	_ model.CommunityService = (*Backend)(nil)
	_ model.CommunityCache   = (*Backend)(nil)
)

// ListCommunities lists the communities the user belongs to (see
// Communities: from the local store, refreshed once from WhatsApp while it
// is still empty), sorted by name. Errors: ErrClosed, ErrNotReady after
// logout, context, store and group-sync errors. Disk and possibly network
// I/O; never call it on the GTK main thread.
func (b *Backend) ListCommunities(ctx context.Context) ([]model.Community, error) {
	list, err := b.Communities(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.Community, len(list))
	for i, c := range list {
		out[i] = model.Community{JID: c.JID, Name: c.Name, GroupCount: c.GroupCount, AnnouncementJID: c.AnnouncementJID}
	}
	return out, nil
}

// CommunityInfo returns a community's details and linked groups (see
// CommunityDetails: live from WhatsApp, the stored links when offline).
// Errors: model.ErrInvalid unless communityJID is a group JID, ErrClosed,
// ErrNotReady after logout, context and store errors. Network and disk
// I/O; never call it on the GTK main thread.
func (b *Backend) CommunityInfo(ctx context.Context, communityJID string) (model.CommunityDetails, error) {
	if _, err := validCommunityJID(communityJID); err != nil {
		return model.CommunityDetails{}, err
	}
	d, err := b.CommunityDetails(ctx, communityJID)
	if err != nil {
		return model.CommunityDetails{}, err
	}
	return toModelCommunity(d), nil
}

// CachedCommunityInfo returns the stored details of a community (see
// cachedCommunity: name and linked groups, no network I/O), to show
// before CommunityInfo answers. Errors: model.ErrInvalid unless
// communityJID is a group JID, model.ErrNotFound when nothing is stored,
// ErrClosed, ErrNotReady after logout, context and store errors. Disk I/O;
// never call it on the GTK main thread.
func (b *Backend) CachedCommunityInfo(ctx context.Context, communityJID string) (model.CommunityDetails, error) {
	jid, err := validCommunityJID(communityJID)
	if err != nil {
		return model.CommunityDetails{}, err
	}
	d, err := b.cachedCommunity(ctx, jid)
	if errors.Is(err, store.ErrNotFound) {
		return model.CommunityDetails{}, fmt.Errorf("%w: community %s not stored", model.ErrNotFound, communityJID)
	}
	if err != nil {
		return model.CommunityDetails{}, err
	}
	return toModelCommunity(d), nil
}

// validCommunityJID parses a community JID argument (model.ErrInvalid
// unless it is a group JID of sane length).
func validCommunityJID(communityJID string) (types.JID, error) {
	if communityJID == "" || len(communityJID) > maxGalleryChatLen {
		return types.JID{}, fmt.Errorf("%w: community JID of %d bytes", model.ErrInvalid, len(communityJID))
	}
	j, err := parseJID(communityJID)
	if err != nil || j.Server != types.GroupServer || j.User == "" {
		return types.JID{}, fmt.Errorf("%w: %q is not a community JID", model.ErrInvalid, communityJID)
	}
	return j, nil
}

// toModelCommunity converts d; the result shares no memory with it.
func toModelCommunity(d CommunityDetails) model.CommunityDetails {
	out := model.CommunityDetails{JID: d.JID, Name: d.Name, Topic: d.Topic, CreatedAt: d.CreatedAt, MemberCount: d.MemberCount}
	if d.Announcement != nil {
		a := toModelCommunityGroup(*d.Announcement)
		out.Announcement = &a
	}
	if len(d.Groups) > 0 {
		out.Groups = make([]model.CommunityGroup, len(d.Groups))
		for i, g := range d.Groups {
			out.Groups[i] = toModelCommunityGroup(g)
		}
	}
	return out
}

func toModelCommunityGroup(g CommunityGroup) model.CommunityGroup {
	return model.CommunityGroup{JID: g.JID, Name: g.Name, IsAnnouncement: g.IsAnnouncement, IsJoined: g.IsJoined}
}
