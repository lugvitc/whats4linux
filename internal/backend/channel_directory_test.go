package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

func TestChannelDirectoryPage(t *testing.T) {
	page, err := decodeChannelPage([]byte(`{"directory":{"result":[{"id":"9@g.us"},{"id":"123@newsletter","thread_metadata":{"name":{"text":"News"},"verification":"VERIFIED","subscribers_count":"12345"}}],"page_info":{"hasNextPage":true,"endCursor":"more"}}}`))
	if err != nil || len(page.Items) != 1 || page.Next != "more" || page.Items[0].Name != "News" || !page.Items[0].Verified || page.Items[0].Followers != 12345 {
		t.Fatalf("page %+v: %v", page, err)
	}
	for _, bad := range []string{"null", "{}", `{"directory":{"result":[{"id":"9@g.us"}]}}`} {
		if _, err := decodeChannelPage([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	id, v := channelQueryArgs(model.ChannelQuery{Category: "NEWS", Region: "IN", View: "NEW", Limit: 16, Cursor: "next"})
	args := v["input"].(map[string]any)
	filters := args["filters"].(map[string]any)
	if id != channelBrowseQuery || args["view"] != "NEW" || args["start_cursor"] != "next" || filters["categories"].([]string)[0] != "NEWS" || filters["country_codes"].([]string)[0] != "IN" {
		t.Fatalf("browse %+v", args)
	}
	id, v = channelQueryArgs(model.ChannelQuery{Search: "Local", Limit: 15})
	if id != channelSearchQuery || v["input"].(map[string]any)["search_text"] != "Local" {
		t.Fatalf("search %+v", v)
	}
}

type directoryProbe struct {
	*channelFakeWA
	public               *types.NewsletterMetadata
	changes              map[string]any
	followed, unfollowed string
	created              whatsmeow.CreateNewsletterParams
	fail                 error
}

func (c *directoryProbe) channelDirectory(ctx context.Context, q model.ChannelQuery) (model.ChannelPage, error) {
	return model.ChannelPage{Items: []model.ChannelSummary{{Name: q.Search, ID: "5@newsletter"}}}, ctx.Err()
}

func (c *directoryProbe) FollowNewsletter(_ context.Context, j types.JID) error {
	c.followed = j.String()
	return c.fail
}

func (c *directoryProbe) UnfollowNewsletter(_ context.Context, j types.JID) error {
	c.unfollowed = j.String()
	return c.fail
}

func (c *directoryProbe) CreateNewsletter(_ context.Context, p whatsmeow.CreateNewsletterParams) (*types.NewsletterMetadata, error) {
	c.created = p
	return channelMeta("6@newsletter", p.Name, false), c.fail
}

func TestChannelDirectoryActions(t *testing.T) {
	b, wa := newChannelFake(t, []*types.NewsletterMetadata{}, nil)
	c := &directoryProbe{channelFakeWA: wa}
	setClient(b, c)
	ctx := context.Background()
	assertList := func(want string) {
		t.Helper()
		chats, err := b.ListChannels(ctx)
		if err != nil || want == "" && len(chats) != 0 || want != "" && (len(chats) != 1 || chats[0].Name != want) {
			t.Fatalf("want %q got %+v, err %v", want, chats, err)
		}
	}
	assertList("")
	if _, err := b.DiscoverChannels(ctx, model.ChannelQuery{Category: "!bad"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("accepted invalid category")
	}
	page, err := b.DiscoverChannels(ctx, model.ChannelQuery{Search: " Local "})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "Local" {
		t.Fatalf("search %+v %v", page, err)
	}
	item := page.Items[0]
	assertList("")
	if err = b.SetChannelFollowed(ctx, model.ChannelSummary{ID: "9@g.us"}, true); !errors.Is(err, model.ErrInvalid) || c.followed != "" {
		t.Fatal("non-channel followed")
	}
	c.fail = errors.New("offline")
	if err = b.SetChannelFollowed(ctx, item, true); err == nil {
		t.Fatal("accepted failure")
	}
	assertList("")
	c.fail = nil
	if err = b.SetChannelFollowed(ctx, item, true); err != nil || c.followed != item.ID {
		t.Fatalf("follow: %v", err)
	}
	assertList("Local")
	if err = b.SetChannelFollowed(ctx, item, false); err != nil || c.unfollowed != item.ID {
		t.Fatalf("unfollow: %v", err)
	}
	assertList("")
	if _, err = b.CreateChannel(ctx, "  ", "", nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("blank name")
	}
	chat, err := b.CreateChannel(ctx, " Weekend ", " Updates ", nil)
	if err != nil || chat.Channel == nil || !chat.Channel.CanPost || chat.ID != "6@newsletter" || chat.Kind != model.ChatNewsletter || c.created.Description != "Updates" {
		t.Fatalf("create: %+v %v", chat, err)
	}
	assertList("Weekend")
}

// Simulate network responses arriving out of order. A list requested before
// the action cannot be allowed to undo the local follow or unfollow.
func TestChannelDirectoryDuringRefresh(t *testing.T) {
	b, wa := newChannelFake(t, nil, nil)
	c := &directoryProbe{channelFakeWA: wa}
	setClient(b, c)
	item := model.ChannelSummary{ID: "5@newsletter", Name: "Sketch", Verified: true, Followers: 420}
	for _, follow := range []bool{true, false} {
		wa.cmu.Lock()
		wa.subscribed = func(ctx context.Context) ([]*types.NewsletterMetadata, error) {
			if err := b.SetChannelFollowed(ctx, item, follow); err != nil {
				return nil, err
			}
			if follow {
				return []*types.NewsletterMetadata{}, nil
			}
			return []*types.NewsletterMetadata{channelMeta(item.ID, item.Name, false)}, nil
		}
		wa.cmu.Unlock()
		if err := b.syncChannelList(context.Background(), b.cur()); err != nil {
			t.Fatal(err)
		}
		chats, err := b.ListChannels(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if follow {
			if len(chats) != 1 || chats[0].Channel == nil || *chats[0].Channel != item {
				t.Fatalf("lost channel metadata after follow: %+v", chats)
			}
		} else if len(chats) != 0 {
			t.Fatalf("channel reappeared: %+v", chats)
		}
	}
}

func (c *directoryProbe) GetNewsletterInfoWithInvite(ctx context.Context, link string) (*types.NewsletterMetadata, error) {
	if link != whatsmeow.NewsletterLinkPrefix+"abc" {
		return nil, model.ErrInvalid
	}
	return c.public, ctx.Err()
}

func TestChannelMissingSubscriberCount(t *testing.T) {
	const id = "5@newsletter"
	ctx := context.Background()
	listed := channelMeta(id, "Daily", false)
	b, wa := newChannelFake(t, []*types.NewsletterMetadata{listed}, nil)
	public := channelMeta(id, "Daily", false)
	public.ViewerMeta = nil
	public.ThreadMeta.SubscriberCount = 19000
	probe := &directoryProbe{channelFakeWA: wa, public: public}
	setClient(b, probe)
	if err := b.syncChannelList(ctx, b.cur()); err != nil {
		t.Fatal(err)
	}
	wa.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) {
		m := channelMeta(id, "Daily", false)
		m.ThreadMeta.InviteCode = "abc"
		return m, nil
	}
	got, err := b.ChannelDetails(ctx, id)
	if err != nil || got.Followers != 19000 || got.CanPost {
		t.Fatalf("public total: %+v, %v", got, err)
	}
}

func (c *directoryProbe) editChannel(_ context.Context, _ types.JID, updates map[string]any) error {
	c.changes = updates
	return c.fail
}

func TestChannelDetailsPreserveFullCounts(t *testing.T) {
	const id = "5@newsletter"
	ctx := context.Background()
	sparse := channelMeta(id, "Daily", false)
	b, wa := newChannelFake(t, []*types.NewsletterMetadata{sparse}, nil)
	probe := &directoryProbe{channelFakeWA: wa}
	setClient(b, probe)
	created := time.Unix(1700000000, 0)
	wa.newsletter = func(ctx context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		m := channelMeta(j.String(), "Daily", false)
		m.ThreadMeta.SubscriberCount = 7101485
		m.ThreadMeta.InviteCode = "abc"
		m.ThreadMeta.CreationTime.Time = created
		return m, nil
	}
	list, err := b.ListChannels(ctx)
	if err != nil || len(list) != 1 || list[0].Channel == nil || list[0].Channel.Complete {
		t.Fatalf("sparse list = %+v, %v", list, err)
	}
	m, err := b.ChannelDetails(ctx, id)
	if err != nil || m.ID != id || !m.Complete || m.Followers != 7101485 || m.Link != whatsmeow.NewsletterLinkPrefix+"abc" || !m.CreatedAt.Equal(created) || m.CanPost {
		t.Fatalf("details = %+v, %v", m, err)
	}
	if err = b.syncChannelList(ctx, b.cur()); err != nil {
		t.Fatal(err)
	}
	list, err = b.ListChannels(ctx)
	if err != nil || len(list) != 1 || list[0].Channel == nil || *list[0].Channel != m {
		t.Fatalf("sparse refresh lost details: %+v, %v", list, err)
	}
	if err = b.UpdateChannel(ctx, id, model.ChannelEdit{Reactions: "basic"}); !errors.Is(err, model.ErrUnsupported) || probe.changes != nil {
		t.Fatalf("subscriber edited channel: %v", err)
	}
	wa.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) {
		return channelMeta("6@newsletter", "Other", false), nil
	}
	for _, bad := range []string{id, "5@g.us", "@newsletter"} {
		if _, err = b.ChannelDetails(ctx, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("accepted mismatched id %q: %v", bad, err)
		}
	}
}

func TestChannelOwnerDetailsAndEdits(t *testing.T) {
	const id = "4@newsletter"
	ctx := context.Background()
	sparse := channelMeta(id, "Weather", false)
	sparse.ViewerMeta.Role = types.NewsletterRoleOwner
	b, wa := newChannelFake(t, []*types.NewsletterMetadata{sparse}, nil)
	probe := &directoryProbe{channelFakeWA: wa}
	setClient(b, probe)
	if err := b.syncChannelList(ctx, b.cur()); err != nil {
		t.Fatal(err)
	}
	wa.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) {
		m := channelMeta(id, "Weather", false)
		m.ViewerMeta = nil
		return m, nil
	}
	m, err := b.ChannelDetails(ctx, id)
	if err != nil || !m.Complete || !m.CanPost || !m.Owner || m.Followers != 0 {
		t.Fatalf("owner details = %+v, %v", m, err)
	}
	empty := "  "
	for _, bad := range []model.ChannelEdit{{}, {Name: &empty}, {Reactions: "invalid"}, {Photo: []byte("bad")}} {
		if err = b.UpdateChannel(ctx, id, bad); !errors.Is(err, model.ErrInvalid) || probe.changes != nil {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}
	desc := "  Forecasts  "
	if err = b.UpdateChannel(ctx, id, model.ChannelEdit{Description: &desc}); err != nil || probe.changes["description"] != "Forecasts" {
		t.Fatalf("description: %+v, %v", probe.changes, err)
	}
	if err = b.UpdateChannel(ctx, id, model.ChannelEdit{Reactions: "none"}); err != nil || probe.changes["settings"].(map[string]any)["reaction_codes"].(map[string]string)["value"] != "none" {
		t.Fatalf("reaction preference: %+v, %v", probe.changes, err)
	}
	probe.fail = errors.New("offline")
	if err = b.UpdateChannel(ctx, id, model.ChannelEdit{Reactions: "all"}); !errors.Is(err, probe.fail) {
		t.Fatal(err)
	}
	list, err := b.ListChannels(ctx)
	if err != nil || len(list) != 1 || list[0].Channel == nil || list[0].Channel.Description != "Forecasts" || list[0].Channel.Reactions != "none" {
		t.Fatalf("saved before success: %+v, %v", list, err)
	}
}
