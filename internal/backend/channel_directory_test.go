package backend

import (
	"context"
	"errors"
	"testing"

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
