package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var _ model.ChannelService = (*Backend)(nil)

// Directory queries are missing from the high-level client. Keep the
// WhatsApp Web query IDs and response format isolated in this adapter.
const (
	channelBrowseQuery = "26125047313831973"
	channelSearchQuery = "26301059626252132"
)

type channelClient interface {
	channelDirectory(context.Context, model.ChannelQuery) (model.ChannelPage, error)
	CreateNewsletter(context.Context, whatsmeow.CreateNewsletterParams) (*types.NewsletterMetadata, error)
	FollowNewsletter(context.Context, types.JID) error
	UnfollowNewsletter(context.Context, types.JID) error
}

var _ channelClient = waAdapter{}

func channelQueryArgs(q model.ChannelQuery) (string, map[string]any) {
	params := map[string]any{"limit": q.Limit}
	if q.Cursor != "" {
		params["start_cursor"] = q.Cursor
	}
	var categories, countries = []string{}, []string{}
	if q.Category != "" {
		categories = append(categories, q.Category)
	}
	if q.Region != "" {
		countries = append(countries, q.Region)
	}
	id := channelBrowseQuery
	if q.Search != "" {
		id = channelSearchQuery
		params["search_text"] = q.Search
		params["categories"] = categories
	} else {
		params["view"] = q.View
		params["filters"] = map[string]any{"country_codes": countries, "categories": categories}
	}
	return id, map[string]any{"input": params, "fetch_status_metadata": false}
}

func (a waAdapter) channelDirectory(ctx context.Context, q model.ChannelQuery) (model.ChannelPage, error) {
	id, vars := channelQueryArgs(q)
	data, err := a.DangerousInternals().SendMexIQ(ctx, id, vars)
	if err != nil {
		return model.ChannelPage{}, err
	}
	return decodeChannelPage(data)
}

func channelSummary(meta *types.NewsletterMetadata) model.ChannelSummary {
	t := meta.ThreadMeta
	vm := meta.ViewerMeta
	summary := model.ChannelSummary{
		ID: meta.ID.ToNonAD().String(), Name: validUTF8(t.Name.Text), Description: validUTF8(t.Description.Text),
		Followers: t.SubscriberCount, Verified: t.VerificationState == types.NewsletterVerificationStateVerified,
		CanPost:   vm != nil && (vm.Role == types.NewsletterRoleOwner || vm.Role == types.NewsletterRoleAdmin),
		Owner:     vm != nil && vm.Role == types.NewsletterRoleOwner,
		CreatedAt: t.CreationTime.Time, Reactions: strings.ToLower(string(t.Settings.ReactionCodes.Value)), HasPhoto: newsletterPicture(meta) != nil,
	}
	if code := t.InviteCode; code != "" && !strings.ContainsAny(code, "/?# \t\n") {
		summary.Link = whatsmeow.NewsletterLinkPrefix + code
	}
	return summary
}

// List and search have different response keys but share the same page.
func decodeChannelPage(data []byte) (model.ChannelPage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return model.ChannelPage{}, err
	}
	for _, raw := range fields {
		var page struct {
			Items []json.RawMessage `json:"result"`
			Page  struct {
				More   bool   `json:"hasNextPage"`
				Cursor string `json:"endCursor"`
			} `json:"page_info"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Items == nil {
			continue
		}
		var result model.ChannelPage
		if page.Page.More {
			result.Next = page.Page.Cursor
		}
		for _, item := range page.Items {
			var m types.NewsletterMetadata
			if json.Unmarshal(item, &m) != nil || m.ID.Server != types.NewsletterServer || m.ID.User == "" || blankName(m.ThreadMeta.Name.Text) {
				continue
			}
			result.Items = append(result.Items, channelSummary(&m))
		}
		if len(page.Items) > 0 && len(result.Items) == 0 {
			return model.ChannelPage{}, model.ErrInvalid
		}
		return result, nil
	}
	return model.ChannelPage{}, model.ErrInvalid
}

func (b *Backend) directoryClient() (channelClient, error) {
	c, err := b.loggedIn()
	if err != nil {
		return nil, err
	}
	client, ok := c.(channelClient)
	if !ok {
		return nil, model.ErrUnsupported
	}
	return client, nil
}

func (b *Backend) DiscoverChannels(ctx context.Context, q model.ChannelQuery) (model.ChannelPage, error) {
	q.Search = strings.TrimSpace(q.Search)
	if q.View == "" {
		q.View = "RECOMMENDED"
	}
	if !slices.Contains([]string{"RECOMMENDED", "TRENDING", "POPULAR", "NEW"}, q.View) ||
		!slices.Contains([]string{"", "BUSINESS", "ENTERTAINMENT", "LIFESTYLE", "NEWS", "ORGANIZATIONS", "PEOPLE", "SPORTS"}, q.Category) ||
		(q.Region != "" && len(q.Region) != 2) || len(q.Cursor) > 4096 || utf8.RuneCountInString(q.Search) > 128 {
		return model.ChannelPage{}, model.ErrInvalid
	}
	if q.Limit <= 0 || q.Limit > 50 {
		q.Limit = 30
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.ChannelPage{}, err
	}
	defer done()
	c, err := b.directoryClient()
	if err != nil {
		return model.ChannelPage{}, err
	}
	return c.channelDirectory(ctx, q)
}

func (b *Backend) SetChannelFollowed(ctx context.Context, item model.ChannelSummary, follow bool) error {
	j, err := types.ParseJID(item.ID)
	if err != nil || j.Server != types.NewsletterServer || j.User == "" || j.ToNonAD().String() != item.ID {
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	s := b.cur()
	c, err := b.directoryClient()
	if err != nil {
		return err
	}
	if follow {
		err = c.FollowNewsletter(ctx, j)
	} else {
		err = c.UnfollowNewsletter(ctx, j)
	}
	if err != nil {
		return err
	}
	if s != b.cur() {
		return ErrClosed
	}
	// Use the same path as changes synced from a phone. The notification
	// can arrive before or after the response, or be omitted entirely.
	if follow {
		meta := types.NewsletterMetadata{ID: j}
		meta.ThreadMeta.Name.Text = item.Name
		meta.ThreadMeta.Description.Text = item.Description
		meta.ThreadMeta.SubscriberCount = item.Followers
		if strings.HasPrefix(item.Link, whatsmeow.NewsletterLinkPrefix) {
			meta.ThreadMeta.InviteCode = strings.TrimPrefix(item.Link, whatsmeow.NewsletterLinkPrefix)
		}
		meta.ThreadMeta.CreationTime.Time = item.CreatedAt
		if item.Verified {
			meta.ThreadMeta.VerificationState = types.NewsletterVerificationStateVerified
		}
		channelEventHook(b, s, &events.NewsletterJoin{NewsletterMetadata: meta})
		b.startBackground(func() { b.refreshChannelPosts(s, j) })
	} else {
		channelEventHook(b, s, &events.NewsletterLeave{ID: j})
	}
	return nil
}

func (b *Backend) CreateChannel(ctx context.Context, name, description string, photo []byte) (model.Chat, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if blankName(name) || utf8.RuneCountInString(name) > 100 || utf8.RuneCountInString(description) > 2048 || len(photo) > 5<<20 {
		return model.Chat{}, model.ErrInvalid
	}
	if len(photo) != 0 {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(photo))
		if err != nil || cfg.Width != cfg.Height || cfg.Width < 192 {
			return model.Chat{}, model.ErrInvalid
		}
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Chat{}, err
	}
	defer done()
	s := b.cur()
	c, err := b.directoryClient()
	if err != nil {
		return model.Chat{}, err
	}
	meta, err := c.CreateNewsletter(ctx, whatsmeow.CreateNewsletterParams{Name: name, Description: description, Picture: photo})
	if err != nil {
		return model.Chat{}, err
	}
	if meta == nil || meta.ID.Server != types.NewsletterServer || meta.ID.User == "" {
		return model.Chat{}, model.ErrInvalid
	}
	if s != b.cur() {
		return model.Chat{}, ErrClosed
	}
	if blankName(meta.ThreadMeta.Name.Text) {
		meta.ThreadMeta.Name.Text = name
	}
	if meta.ViewerMeta == nil {
		meta.ViewerMeta = &types.NewsletterViewerMetadata{}
	}
	meta.ViewerMeta.Role = types.NewsletterRoleOwner
	summary := channelSummary(meta)
	summary.Complete = true
	if summary.Description == "" {
		summary.Description = description
	}
	summary.HasPhoto = summary.HasPhoto || len(photo) > 0
	channelEventHook(b, s, &events.NewsletterJoin{NewsletterMetadata: *meta})
	st := channelsOf(s)
	st.mu.Lock()
	if _, exists := st.summaries[summary.ID]; exists {
		st.summaries[summary.ID] = summary
	}
	st.mu.Unlock()
	return model.Chat{ID: meta.ID.ToNonAD().String(), Name: summary.Name, Kind: model.ChatNewsletter, Channel: &summary}, nil
}
