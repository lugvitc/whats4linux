package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.CommunityService = (*Backend)(nil)
	_ model.ChannelLister    = (*Backend)(nil)
)

// ListCommunities lists the fixture communities by name; GroupCount counts
// the joined announcement group and linked groups (the real backend counts
// the stored, i.e. joined, ones).
func (b *Backend) ListCommunities(ctx context.Context) ([]model.Community, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	out := make([]model.Community, 0, len(b.x.communities))
	for _, c := range b.x.communities {
		n := 0
		for _, g := range c.Groups {
			if b.joinedLocked(g) {
				n++
			}
		}
		if c.Announcement != nil && b.joinedLocked(*c.Announcement) {
			n++
		}
		out = append(out, model.Community{JID: c.JID, Name: c.Name, GroupCount: n})
	}
	slices.SortStableFunc(out, func(a, c model.Community) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(c.Name))
	})
	return out, nil
}

// joinedLocked reports whether we are in g: a fixture group's member
// list decides (LeaveGroup removes us), else g's fixture flag.
func (b *Backend) joinedLocked(g model.CommunityGroup) bool {
	if _, ok := b.x.groups[g.JID]; ok {
		return slices.ContainsFunc(b.members[g.JID], func(m model.Member) bool { return m.JID == selfJID })
	}
	return g.IsJoined
}

// CommunityInfo returns a community with its groups (a copy); IsJoined
// follows joinedLocked.
func (b *Backend) CommunityInfo(ctx context.Context, communityJID string) (model.CommunityDetails, error) {
	if err := ctx.Err(); err != nil {
		return model.CommunityDetails{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.CommunityDetails{}, ErrClosed
	}
	for _, c := range b.x.communities {
		if c.JID != communityJID {
			continue
		}
		c.Groups = slices.Clone(c.Groups)
		for i := range c.Groups {
			c.Groups[i].IsJoined = b.joinedLocked(c.Groups[i])
		}
		if c.Announcement != nil {
			a := *c.Announcement
			a.IsJoined = b.joinedLocked(a)
			c.Announcement = &a
		}
		return c, nil
	}
	return model.CommunityDetails{}, fmt.Errorf("fake: unknown community %q: %w", communityJID, model.ErrNotFound)
}

// ListChannels returns the followed channels (Kind ChatNewsletter), newest
// first. Their messages are readable with FetchMessages.
func (b *Backend) ListChannels(ctx context.Context) ([]model.Chat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	out := slices.Clone(b.x.channels)
	if out == nil {
		out = []model.Chat{}
	}
	slices.SortStableFunc(out, func(a, c model.Chat) int { return c.LastAt.Compare(a.LastAt) })
	return out, nil
}
