package backend

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

var _ model.GroupCreator = (*Backend)(nil)

// CreateGroup creates a standalone WhatsApp group with the given name and
// optional initial participant JIDs.
func (b *Backend) CreateGroup(ctx context.Context, name string, participants []string) (model.Chat, error) {
	name = strings.TrimSpace(name)
	if blankName(name) || utf8.RuneCountInString(name) > 100 {
		return model.Chat{}, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Chat{}, err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Chat{}, err
	}
	writer, ok := client.(communityWriter)
	if !ok {
		return model.Chat{}, model.ErrUnsupported
	}
	req := whatsmeow.ReqCreateGroup{Name: name}
	for _, raw := range participants {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		jid, err := types.ParseJID(raw)
		if err != nil || jid.User == "" {
			return model.Chat{}, model.ErrInvalid
		}
		req.Participants = append(req.Participants, jid)
	}
	info, err := writer.CreateGroup(ctx, req)
	if err != nil {
		return model.Chat{}, markOffline(err)
	}
	if info == nil || info.JID.IsEmpty() {
		return model.Chat{}, model.ErrInvalid
	}
	b.storeGroup(info.JID.String(), name, types.JID{}, false, false)
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return model.Chat{
		ID:   info.JID.String(),
		Name: name,
		Kind: model.ChatGroup,
	}, nil
}
