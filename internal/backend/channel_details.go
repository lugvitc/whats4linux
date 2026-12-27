package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

var _ model.ChannelManager = (*Backend)(nil)

type channelInviteReader interface {
	GetNewsletterInfoWithInvite(context.Context, string) (*types.NewsletterMetadata, error)
}

// Fetch full metadata only for the channel being viewed. GetSubscribedNewsletters
// can return names and roles without subscribers_count, even for large channels.
func (b *Backend) ChannelDetails(ctx context.Context, id string) (model.ChannelSummary, error) {
	var empty model.ChannelSummary
	j, err := types.ParseJID(id)
	if err != nil || j.Server != types.NewsletterServer || j.User == "" || j.ToNonAD().String() != id {
		return empty, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return empty, err
	}
	defer done()
	s := b.cur()
	client, err := b.loggedIn()
	if err != nil {
		return empty, err
	}
	meta, err := client.GetNewsletterInfo(ctx, j)
	if err != nil {
		return empty, err
	}
	if meta == nil || meta.ID.ToNonAD() != j {
		return empty, model.ErrInvalid
	}
	summary := channelSummary(meta)
	summary.Complete = true
	st := channelsOf(s)
	// A channel we follow has at least one subscriber. Some responses
	// include the invite but omit the count. Try its public metadata in
	// that case only, keeping the viewer role from the private lookup.
	if reader, ok := client.(channelInviteReader); ok && summary.Followers == 0 && !summary.CanPost && summary.Link != "" {
		st.mu.Lock()
		prev, joined := st.summaries[id]
		st.mu.Unlock()
		if joined && !prev.CanPost && prev.Followers == 0 {
			public, lookupErr := reader.GetNewsletterInfoWithInvite(ctx, summary.Link)
			if lookupErr == nil && public != nil && public.ID.ToNonAD() == j {
				summary.Followers = public.ThreadMeta.SubscriberCount
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if b.cur() != s {
		return empty, ErrClosed
	}
	st.mu.Lock()
	if prev, ok := st.summaries[id]; ok {
		if meta.ViewerMeta == nil || meta.ViewerMeta.Role == "" {
			summary.CanPost, summary.Owner = prev.CanPost, prev.Owner
		}
		if blankName(summary.Name) {
			summary.Name = prev.Name
		}
		if summary.Link == "" {
			summary.Link = prev.Link
		}
		if summary.CreatedAt.IsZero() {
			summary.CreatedAt = prev.CreatedAt
		}
		if summary.Followers == 0 && !summary.CanPost {
			summary.Followers = prev.Followers
		}
		st.summaries[id] = summary
	}
	st.mu.Unlock()
	if pic := newsletterPicture(meta); pic != nil {
		b.queueChannelPicture(id, pic)
	}
	return summary, nil
}

type channelUpdater interface {
	editChannel(context.Context, types.JID, map[string]any) error
}

func (a waAdapter) editChannel(ctx context.Context, j types.JID, updates map[string]any) error {
	// The same mutation is also mapped to the platform-specific query ID by whatsmeow.
	data, err := a.DangerousInternals().SendMexIQ(ctx, "7150902998257522", map[string]any{"newsletter_id": j.String(), "updates": updates})
	if err != nil {
		return err
	}
	var response struct {
		Updated *struct {
			ID types.JID `json:"id"`
		} `json:"xwa2_newsletter_update"`
	}
	if err = json.Unmarshal(data, &response); err != nil {
		return err
	}
	if response.Updated == nil || response.Updated.ID != j {
		return model.ErrInvalid
	}
	return nil
}

func channelEditFields(edit model.ChannelEdit) (map[string]any, error) {
	updates := map[string]any{"settings": nil}
	if edit.Name != nil {
		name := strings.TrimSpace(*edit.Name)
		if blankName(name) || utf8.RuneCountInString(name) > 100 {
			return nil, model.ErrInvalid
		}
		updates["name"] = name
	}
	if edit.Description != nil {
		desc := strings.TrimSpace(*edit.Description)
		if utf8.RuneCountInString(desc) > 2048 {
			return nil, model.ErrInvalid
		}
		updates["description"] = desc
	}
	if edit.Photo != nil {
		c, err := jpeg.DecodeConfig(bytes.NewReader(edit.Photo))
		if err != nil || c.Width != c.Height || c.Width < 192 || len(edit.Photo) > 5<<20 {
			return nil, model.ErrInvalid
		}
		updates["picture"] = edit.Photo
	}
	switch edit.Reactions {
	case "all", "basic", "none":
		updates["settings"] = map[string]any{"reaction_codes": map[string]string{"value": edit.Reactions}}
	case "":
		if len(updates) == 1 {
			return nil, model.ErrInvalid
		}
	default:
		return nil, model.ErrInvalid
	}
	return updates, nil
}

func (b *Backend) UpdateChannel(ctx context.Context, id string, edit model.ChannelEdit) error {
	updates, err := channelEditFields(edit)
	if err != nil {
		return err
	}
	j, err := types.ParseJID(id)
	if err != nil || j.Server != types.NewsletterServer || j.User == "" || j.ToNonAD().String() != id {
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	s := b.cur()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	updater, ok := client.(channelUpdater)
	if !ok {
		return model.ErrUnsupported
	}
	st := channelsOf(s)
	st.mu.Lock()
	summary := st.summaries[id]
	st.mu.Unlock()
	if !summary.CanPost {
		return model.ErrUnsupported
	}
	if err = updater.editChannel(ctx, j, updates); err != nil {
		return err
	}
	if b.cur() != s {
		return ErrClosed
	}
	st.mu.Lock()
	if cur, ok := st.summaries[id]; ok {
		if name, ok := updates["name"].(string); ok {
			cur.Name = name
		}
		if desc, ok := updates["description"].(string); ok {
			cur.Description = desc
		}
		if edit.Reactions != "" {
			cur.Reactions = edit.Reactions
		}
		if edit.Photo != nil {
			cur.HasPhoto = true
		}
		st.summaries[id] = cur
	}
	st.mu.Unlock()
	if edit.Name != nil {
		meta := types.NewsletterMetadata{ID: j}
		meta.ThreadMeta.Name.Text = updates["name"].(string)
		b.storeChannelMeta(&meta)
	}
	if edit.Photo != nil {
		if _, err = s.store.SaveAvatar(id, edit.Photo, "image/jpeg"); err == nil {
			b.publish(model.Event{Type: model.EventPictureUpdate, JID: id})
		}
	}
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return nil
}
