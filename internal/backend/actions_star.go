package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Starred messages (wave 3): stars are local first and synced to our
// other devices with the "star" app-state mutation (regular_high, like
// whatsmeow's appstate.BuildStar), through the queued app-state flow of
// chat pins, archives and mutes. Stars from our other devices (and full
// app-state syncs) arrive as events.Star.

// starVersion is the app-state version of star mutations.
const starVersion = 2

var _ model.MessageStarrer = (*Backend)(nil)

func init() {
	registerEventHook(func(b *Backend, _ *session, evt any) {
		if v, ok := evt.(*events.Star); ok && v != nil {
			b.onStar(v)
		}
	})
}

// StarMessage stars or unstars a stored message (model.MessageStarrer):
// the store changes at once (EventMessageUpdate with the stored message
// when the state changed), then the star mutation is queued and sent when
// connected (resent after the next Connected when it cannot be sent now).
// Starring a deleted message or a notice is model.ErrNotAllowed;
// unstarring is always allowed. Unknown messages are model.ErrNotFound,
// malformed IDs model.ErrInvalid. Performs disk I/O (and network I/O to
// sync); never call it on the GTK main thread.
func (b *Backend) StarMessage(ctx context.Context, chatID, messageID string, star bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	chat, err := b.actionChat(chatID)
	if err != nil {
		return err
	}
	id := chat.String()
	m, err := b.storedMessage(id, messageID)
	if err != nil {
		return err
	}
	if star && (m.Deleted || m.Kind == model.KindDeleted || m.Kind == model.KindPinNotice) {
		return fmt.Errorf("%w: star a deleted message or notice", model.ErrNotAllowed)
	}
	at := b.serverNow()
	apply := func() error { return b.applyStar(id, messageID, star, at) }
	if err := apply(); err != nil {
		return err
	}
	b.syncChatState(ctx, "star", id+"/"+messageID, b.starPatch(ctx, chat, m, star, at), apply)
	return nil
}

// starPatch is the app-state patch starring (or unstarring) m of chat
// at at (the mutation's time; EncodePatch stamps it).
// The participant is "0" for our own messages and direct chats, else the
// sender in the group's addressing (targetParticipant: may fetch the
// roster).
func (b *Backend) starPatch(ctx context.Context, chat types.JID, m model.Message, star bool, at time.Time) appstate.PatchInfo {
	fromMe, participant := "0", "0"
	if m.FromMe {
		fromMe = "1"
	} else if chat.Server == types.GroupServer && m.SenderID != "" {
		participant = b.targetParticipant(ctx, chat, m.SenderID)
	}
	return appstate.PatchInfo{Timestamp: at, Type: appstate.WAPatchRegularHigh, Mutations: []appstate.MutationInfo{{
		Index:   []string{appstate.IndexStar, chat.String(), m.ID, fromMe, participant},
		Version: starVersion,
		Value:   &waSyncAction.SyncActionValue{StarAction: &waSyncAction.StarAction{Starred: proto.Bool(star)}},
	}}}
}

// applyStar records the star of (chat, id) and, when it changed and the
// message is stored, publishes the message (EventMessageUpdate). Local
// I/O only.
func (b *Backend) applyStar(chat, id string, star bool, at time.Time) error {
	changed, err := b.st().SetStarred(chat, id, star, at)
	if err != nil || !changed {
		return err
	}
	m, err := b.st().Message(chat, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil // starred before history sync stored it
	} else if err != nil {
		return err
	}
	one := []model.Message{m}
	b.fillSenderNames(one)
	pub := one[0]
	b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chat, MessageIDs: []string{id}, Message: &pub})
	return nil
}

// onStar applies a star made on another of our devices (events.Star, also
// replayed by app-state full syncs). A star of a message we do not have
// yet is kept and shows once the message is stored. Runs on whatsmeow's
// event goroutine (local I/O only).
//
// Known limit: a full app-state sync only dispatches the stars that are
// SET in the snapshot (whatsmeow emits no event for an index that is
// absent), so a star removed on another device while we missed the patch
// stays here until it is unstarred again.
func (b *Backend) onStar(v *events.Star) {
	if v.ChatJID.User == "" || validMessageID(v.MessageID) != nil || v.Action == nil {
		return
	}
	chat := b.canon(v.ChatJID.ToNonAD()).String()
	at := v.Timestamp
	if at.IsZero() {
		at = b.clock()
	}
	if err := b.applyStar(chat, v.MessageID, v.Action.GetStarred(), at); err != nil {
		b.log.Warnf("star %s/%s: %v", chat, v.MessageID, err)
	}
}

// StarredMessages lists starred messages, most recently starred first
// (model.MessageStarrer): of chatID, or of every chat when chatID is "".
// Revoked messages and stars of messages not stored are left out; at most
// store.MaxStarred. Malformed chat JIDs are model.ErrInvalid. Performs
// disk I/O; never call it on the GTK main thread.
func (b *Backend) StarredMessages(ctx context.Context, chatID string) ([]model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	id := ""
	if chatID != "" {
		chat, err := b.actionChat(chatID)
		if err != nil {
			return nil, err
		}
		id = chat.String()
	}
	msgs, err := b.st().StarredMessages(id, store.MaxStarred)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.fillSenderNames(msgs)
	return msgs, nil
}
