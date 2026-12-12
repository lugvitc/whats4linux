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
// the announcement group and the linked groups.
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
		n := len(c.Groups)
		if c.Announcement != nil {
			n++
		}
		out = append(out, model.Community{JID: c.JID, Name: c.Name, GroupCount: n})
	}
	slices.SortStableFunc(out, func(a, c model.Community) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(c.Name))
	})
	return out, nil
}

// CommunityInfo returns a community with its groups (a copy).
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
		if c.Announcement != nil {
			a := *c.Announcement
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
