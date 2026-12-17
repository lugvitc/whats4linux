package backend

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

type communityWriter interface {
	CreateGroup(context.Context, whatsmeow.ReqCreateGroup) (*types.GroupInfo, error)
	LinkGroup(context.Context, types.JID, types.JID) error
}

var _ communityWriter = waAdapter{}
var _ model.CommunityManager = (*Backend)(nil)

func (b *Backend) CreateCommunity(ctx context.Context, name string) (model.Community, error) {
	return b.createLinked(ctx, types.JID{}, name)
}

func (b *Backend) CreateCommunityGroup(ctx context.Context, parent, name string) error {
	jid, err := validCommunityJID(parent)
	if err != nil {
		return err
	}
	_, err = b.createLinked(ctx, jid, name)
	return err
}

func (b *Backend) createLinked(ctx context.Context, parent types.JID, name string) (model.Community, error) {
	name = strings.TrimSpace(name)
	if blankName(name) || utf8.RuneCountInString(name) > 25 {
		return model.Community{}, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Community{}, err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Community{}, err
	}
	writer, ok := client.(communityWriter)
	if !ok {
		return model.Community{}, model.ErrUnsupported
	}
	req := whatsmeow.ReqCreateGroup{Name: name}
	req.IsParent = parent.IsEmpty()
	req.LinkedParentJID = parent
	info, err := writer.CreateGroup(ctx, req)
	if err != nil {
		return model.Community{}, err
	}
	if info == nil || info.JID.IsEmpty() {
		return model.Community{}, model.ErrInvalid
	}
	b.storeGroup(info.JID.String(), name, parent, req.IsParent, false)
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return model.Community{JID: info.JID.String(), Name: name}, nil
}

func (b *Backend) LinkCommunityGroup(ctx context.Context, parent, group string) error {
	p, err := validCommunityJID(parent)
	if err != nil {
		return err
	}
	g, err := validCommunityJID(group)
	if err != nil {
		return err
	}
	if g == p {
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	writer, ok := client.(communityWriter)
	if !ok {
		return model.ErrUnsupported
	}
	if err = writer.LinkGroup(ctx, p, g); err != nil {
		return err
	}
	// A link can require approval. Let the server's group update establish it.
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return nil
}
