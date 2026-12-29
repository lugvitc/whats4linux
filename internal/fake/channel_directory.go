package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Standalone demo data. No directory calls leave a fake session.
func (b *Backend) DiscoverChannels(ctx context.Context, q model.ChannelQuery) (model.ChannelPage, error) {
	if err := ctx.Err(); err != nil {
		return model.ChannelPage{}, err
	}
	entries := []struct {
		name, category string
		followers      int
	}{
		{"The Daily Sketch", "ENTERTAINMENT", 9023100}, {"Pitchside", "SPORTS", 6424000}, {"Small Wonders", "LIFESTYLE", 700010}, {"The Morning Wire", "NEWS", 1200456},
		{"Screen Notes", "ENTERTAINMENT", 398020}, {"The Green Room", "ENTERTAINMENT", 903618}, {"Funny Pages", "ENTERTAINMENT", 5288123}, {"City Runners", "SPORTS", 189221}, {"Clubhouse", "SPORTS", 481211}, {"Open Goal", "SPORTS", 57911}, {"In Good Company", "BUSINESS", 33233}, {"Park Foundation", "ORGANIZATIONS", 20901}, {"Meet the Makers", "PEOPLE", 612020},
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.ChannelPage{}, ErrClosed
	}
	var page model.ChannelPage
	for i, e := range entries {
		if q.Category != "" && q.Category != e.category || !strings.Contains(strings.ToLower(e.name), strings.ToLower(q.Search)) {
			continue
		}
		id := fmt.Sprintf("demo%d@newsletter", i)
		if _, ok := b.msgs[id]; !ok {
			b.msgs[id] = []model.Message{{ID: "welcome", ChatID: id, SenderID: id, SenderName: e.name, At: time.Now().Add(-time.Hour), Text: "Welcome to " + e.name + "! Follow this channel to see new updates."}}
		}
		page.Items = append(page.Items, model.ChannelSummary{ID: id, Name: e.name, Verified: i%3 != 2, Followers: e.followers, Link: "https://whatsapp.com/channel/demo"})
	}
	switch q.View {
	case "NEW":
		slices.Reverse(page.Items)
	case "POPULAR":
		slices.SortStableFunc(page.Items, func(a, b model.ChannelSummary) int { return cmp.Compare(b.Followers, a.Followers) })
	case "TRENDING":
		if len(page.Items) > 1 {
			page.Items[1], page.Items[0] = page.Items[0], page.Items[1]
		}
	}
	if q.Limit > 0 && len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
	}
	return page, nil
}

func (b *Backend) SetChannelFollowed(ctx context.Context, c model.ChannelSummary, follow bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	items := b.x.channels
	i := slices.IndexFunc(items, func(m model.Chat) bool { return m.ID == c.ID })
	if follow && i < 0 {
		b.x.channels = append(items, model.Chat{ID: c.ID, Name: c.Name, Kind: model.ChatNewsletter, Channel: &c})
		if _, ok := b.msgs[c.ID]; !ok {
			b.msgs[c.ID] = nil
		}
	}
	if !follow && i >= 0 {
		b.x.channels = slices.Delete(items, i, i+1)
	}
	b.emitLocked(model.Event{Type: model.EventChatListRefresh})
	return nil
}

func (b *Backend) CreateChannel(ctx context.Context, name, description string, photo []byte) (model.Chat, error) {
	c := model.Chat{ID: fmt.Sprintf("%d@newsletter", time.Now().UnixNano()), Name: strings.TrimSpace(name), Kind: model.ChatNewsletter}
	if c.Name == "" {
		return model.Chat{}, model.ErrInvalid
	}
	c.Channel = &model.ChannelSummary{ID: c.ID, Name: c.Name, Description: description, CanPost: true, Owner: true, Complete: true, CreatedAt: time.Now(), Reactions: "all", Link: "https://whatsapp.com/channel/demo", HasPhoto: len(photo) != 0}
	return c, b.SetChannelFollowed(ctx, *c.Channel, true)
}

func (b *Backend) ChannelDetails(ctx context.Context, id string) (model.ChannelSummary, error) {
	if err := ctx.Err(); err != nil {
		return model.ChannelSummary{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.x.channels {
		if c.ID == id && c.Channel != nil {
			m := *c.Channel
			m.Complete = true
			return m, nil
		}
	}
	return model.ChannelSummary{}, errUnknownChat(id)
}

func (b *Backend) UpdateChannel(ctx context.Context, id string, e model.ChannelEdit) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, c := range b.x.channels {
		if c.ID != id || c.Channel == nil || !c.Channel.CanPost {
			continue
		}
		m := *c.Channel
		if e.Description != nil {
			m.Description = *e.Description
		}
		if e.Name != nil {
			m.Name = *e.Name
			c.Name = *e.Name
		}
		if e.Photo != nil {
			m.HasPhoto = true
		}
		if e.Reactions != "" {
			m.Reactions = e.Reactions
		}
		c.Channel = &m
		b.x.channels[i] = c
		b.emitLocked(model.Event{Type: model.EventChatListRefresh})
		return nil
	}
	return model.ErrUnsupported
}
