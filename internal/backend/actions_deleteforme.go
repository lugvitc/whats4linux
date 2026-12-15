package backend

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Delete for me (M3): local deletion of messages, synced to our other
// devices with a deleteMessageForMe app-state patch, and the same patch
// from our other devices (events.DeleteForMe) applied here.

// maxDeleteForMe bounds one DeleteForMe call (the UI selects at most this
// many messages).
const maxDeleteForMe = 100

// deleteForMeVersion is the app-state version of deleteMessageForMe
// mutations.
const deleteForMeVersion = 3

func init() {
	registerEventHook(func(b *Backend, _ *session, evt any) {
		if v, ok := evt.(*events.DeleteForMe); ok && v != nil {
			b.onDeleteForMe(v)
		}
	})
}

// DeleteForMe removes messages of a chat locally and tells our other
// devices (model.MessageActions). messageIDs must hold 1..100 unique,
// non-empty IDs (model.ErrInvalid); unknown IDs are ignored, and when none
// is stored the result is model.ErrNotFound. The rows and their aux data
// are deleted; EventMessageRemoved{ChatID, MessageIDs: the removed IDs},
// EventChatUpdate (the preview may fall back to an older message) and,
// when a removed message was pinned, EventPinsChanged follow. Then, when
// connected, one deleteMessageForMe app-state patch (a mutation per
// message) is sent in the background; offline or failed sends stay queued
// until the next connection. Cached media of the
// deleted messages is removed and the unread count drops by the unread
// ones deleted.
// Performs disk I/O (and background network I/O); never call it on the
// GTK main thread.
func (b *Backend) DeleteForMe(ctx context.Context, chatID string, messageIDs []string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	if err := checkDeleteIDs(messageIDs); err != nil {
		return err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return err
	}
	id := chat.String()
	known := make([]model.Message, 0, len(messageIDs))
	for _, mid := range messageIDs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m, err := b.st().Message(id, mid); err == nil {
			known = append(known, m)
		}
	}
	if len(known) == 0 {
		return fmt.Errorf("%w: messages of %s", model.ErrNotFound, id)
	}
	_, paired := b.loggedIn()
	removed := b.deleteLocalWithSync(id, idsOf(known), paired == nil)
	if len(removed) == 0 {
		return fmt.Errorf("%w: messages of %s", model.ErrNotFound, id)
	}
	gone := make(map[string]bool, len(removed))
	for _, r := range removed {
		gone[r] = true
		b.cancelEditResend(id, r)
	}
	var synced []model.Message
	for _, m := range known {
		if gone[m.ID] {
			synced = append(synced, m)
		}
	}
	b.syncDeleteForMe(chat, synced)
	return nil
}

// checkDeleteIDs validates DeleteForMe's ID list.
func checkDeleteIDs(ids []string) error {
	if len(ids) == 0 || len(ids) > maxDeleteForMe {
		return fmt.Errorf("%w: %d message IDs (1..%d)", model.ErrInvalid, len(ids), maxDeleteForMe)
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if err := validMessageID(id); err != nil {
			return err
		}
		if seen[id] {
			return fmt.Errorf("%w: duplicate message ID %q", model.ErrInvalid, id)
		}
		seen[id] = true
	}
	return nil
}

func idsOf(msgs []model.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.ID
	}
	return out
}

// deleteLocal deletes ids of chat from the store (see
// store.DeleteMessagesFull: aux rows, unread count, preview, cached
// images), removes the cached downloads and thumbnails of the deleted
// messages, and publishes EventMessageRemoved, EventChatUpdate and (when a
// pin went with them) EventPinsChanged. It returns the IDs actually
// removed. Local I/O.
func (b *Backend) deleteLocal(chat string, ids []string) []string {
	return b.deleteLocalWithSync(chat, ids, false)
}

func (b *Backend) deleteLocalWithSync(chat string, ids []string, sync bool) []string {
	pinned := false
	if pins, err := b.st().PinnedMessages(chat); err == nil {
		want := make(map[string]bool, len(ids))
		for _, id := range ids {
			want[id] = true
		}
		for _, p := range pins {
			pinned = pinned || want[p.MessageID]
		}
	}
	var res store.DeleteResult
	var err error
	if sync {
		res, err = b.st().DeleteMessagesForMe(chat, ids)
	} else {
		res, err = b.st().DeleteMessagesFull(chat, ids)
	}
	if err != nil {
		b.log.Warnf("delete for me %s: %v", chat, err)
		return nil
	}
	if len(res.Removed) == 0 {
		return nil
	}
	b.removeCachedMedia(chat, res)
	b.publish(model.Event{Type: model.EventMessageRemoved, ChatID: chat, MessageIDs: res.Removed})
	b.publishChatUpdate(chat)
	if pinned {
		b.publish(model.Event{Type: model.EventPinsChanged, ChatID: chat})
	}
	return res.Removed
}

// removeCachedMedia deletes the cached files of messages deleted for me:
// each one's thumbnail and message-keyed download, and the
// content-addressed download unless another stored message shares it
// (a forwarded copy). Missing files are fine; other failures are logged.
func (b *Backend) removeCachedMedia(chat string, res store.DeleteResult) {
	var paths []string
	if b.paths.thumbs != "" {
		for _, id := range res.Removed {
			paths = append(paths, b.thumbCachePath(chat, id))
		}
	}
	if b.paths.media != "" {
		for _, d := range res.Media {
			paths = append(paths, b.mediaKeyedPath(chat, d.MessageID, d.Mimetype, d.FileName))
			if p, ok := b.mediaCachePath(d.FileSHA256, d.Mimetype, d.FileName); ok && !d.Shared {
				paths = append(paths, p)
			}
		}
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			b.log.Warnf("delete for me: remove cached %s: %v", p, err)
		}
	}
}

// deleteForMePatch is the app-state patch deleting msgs of chat for us
// on our other devices. Someone else's group message is named in the
// group's addressing (targetParticipant: may fetch the roster, so call it
// off the main thread and the event goroutine).
func (b *Backend) deleteForMePatch(ctx context.Context, chat types.JID, msgs []model.Message) appstate.PatchInfo {
	id := chat.String()
	muts := make([]appstate.MutationInfo, 0, len(msgs))
	for _, m := range msgs {
		fromMe, participant := "0", "0"
		if m.FromMe {
			fromMe = "1"
		} else if chat.Server == types.GroupServer && m.SenderID != "" {
			participant = b.targetParticipant(ctx, chat, m.SenderID)
		}
		muts = append(muts, appstate.MutationInfo{
			Index:   []string{appstate.IndexDeleteMessageForMe, id, m.ID, fromMe, participant},
			Version: deleteForMeVersion,
			Value: &waSyncAction.SyncActionValue{DeleteMessageForMeAction: &waSyncAction.DeleteMessageForMeAction{
				DeleteMedia: proto.Bool(true), MessageTimestamp: proto.Int64(m.At.Unix()),
			}},
		})
	}
	return appstate.PatchInfo{Type: appstate.WAPatchRegularHigh, Mutations: muts}
}

// syncDeleteForMe queues the deleteMessageForMe patch of msgs and flushes
// it when connected, sharing the app-state queue with other chat changes.
func (b *Backend) syncDeleteForMe(chat types.JID, msgs []model.Message) {
	if len(msgs) == 0 {
		return
	}
	if _, err := b.loggedIn(); err != nil {
		return
	}
	b.startBackground(func() {
		b.queuePendingDeletes()
		if client, err := b.loggedIn(); err == nil && client.IsConnected() && !b.flushAppState(b.ctx) {
			b.resyncAppState()
			b.flushAppState(b.ctx)
		}
	})
}

func (b *Backend) queuePendingDeletes() {
	msgs, err := b.st().PendingDeletes()
	if err != nil {
		b.log.Warnf("delete for me: load pending: %v", err)
		return
	}
	byChat := map[string][]model.Message{}
	for _, m := range msgs {
		byChat[m.ChatID] = append(byChat[m.ChatID], m)
	}
	for chatID, batch := range byChat {
		chat, err := types.ParseJID(chatID)
		if err != nil {
			b.log.Warnf("delete for me: invalid pending chat %s: %v", chatID, err)
			continue
		}
		b.appQ.put(queuedPatch{key: "delete for me|" + chatID,
			what: "delete for me", patch: b.deleteForMePatch(b.ctx, chat, batch),
			reapply: func() error { return nil },
			onSent: func() error {
				for _, m := range batch {
					if err := b.st().ClearPendingDelete(m.ChatID, m.ID); err != nil {
						return err
					}
				}
				return nil
			}})
	}
}

// onDeleteForMe applies a delete-for-me made on another of our devices
// (events.DeleteForMe, also replayed by app-state full syncs): the message
// is deleted locally with the same events as DeleteForMe; unknown
// messages are ignored and nothing is sent. Runs on whatsmeow's event
// goroutine (local I/O only).
func (b *Backend) onDeleteForMe(v *events.DeleteForMe) {
	if v.ChatJID.User == "" || validMessageID(v.MessageID) != nil {
		return
	}
	chat := b.canon(v.ChatJID.ToNonAD()).String()
	b.deleteLocal(chat, []string{v.MessageID})
}
