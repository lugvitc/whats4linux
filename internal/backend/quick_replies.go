package backend

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var _ model.QuickReplyService = (*Backend)(nil)

type quickReplyKey struct{}

type quickReplyState struct {
	mu    sync.Mutex
	items map[string]model.QuickReply
}

func (b *Backend) quickRepliesState() *quickReplyState {
	return sessionValue(b.cur(), quickReplyKey{}, func() *quickReplyState {
		return &quickReplyState{items: map[string]model.QuickReply{}}
	})
}

// quickReplyKeyOf canonicalises a shortcut for storage: trimmed, leading
// slash removed, lower-cased. WhatsApp quick-reply lookups are
// case-insensitive, so "/Hi" and "/hi" must not become two entries.
func quickReplyKeyOf(shortcut string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(shortcut, "/")))
}

func (b *Backend) quickReplyAction(ev *events.AppState) {
	if ev == nil || ev.SyncActionValue == nil {
		return
	}
	qr := ev.GetQuickReplyAction()
	if qr == nil {
		return
	}
	sc := quickReplyKeyOf(qr.GetShortcut())
	if sc == "" {
		return
	}
	st := b.quickRepliesState()
	st.mu.Lock()
	if qr.GetDeleted() {
		delete(st.items, sc)
	} else {
		st.items[sc] = model.QuickReply{
			Shortcut: strings.TrimSpace(strings.TrimPrefix(qr.GetShortcut(), "/")),
			Message:  qr.GetMessage(),
			Keywords: slices.Clone(qr.GetKeywords()),
			Count:    qr.GetCount(),
		}
	}
	st.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
}

// QuickReplies returns a sorted snapshot of the account's synced WhatsApp
// Business quick replies.
func (b *Backend) QuickReplies() []model.QuickReply {
	st := b.quickRepliesState()
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]model.QuickReply, 0, len(st.items))
	for _, qr := range st.items {
		cp := qr
		cp.Keywords = slices.Clone(qr.Keywords)
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b model.QuickReply) int {
		return cmp.Compare(strings.ToLower(a.Shortcut), strings.ToLower(b.Shortcut))
	})
	return out
}

// SaveQuickReply creates or updates a WhatsApp Business quick reply in memory
// and syncs it over app state (WAPatchRegular).
func (b *Backend) SaveQuickReply(ctx context.Context, qr model.QuickReply) error {
	qr.Shortcut = strings.TrimSpace(strings.TrimPrefix(qr.Shortcut, "/"))
	qr.Message = strings.TrimSpace(qr.Message)
	if qr.Shortcut == "" || qr.Message == "" {
		return model.ErrInvalid
	}
	if strings.ContainsAny(qr.Shortcut, "/ \t\n\r") {
		return model.ErrInvalid // a shortcut is a single token
	}
	qr.Keywords = slices.Compact(slices.DeleteFunc(slices.Clone(qr.Keywords), func(k string) bool {
		return strings.TrimSpace(k) == ""
	}))
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}

	patch := appstate.PatchInfo{
		Type: appstate.WAPatchRegular,
		Mutations: []appstate.MutationInfo{{
			Index:   []string{"quick_reply", qr.Shortcut},
			Version: 2,
			Value: &waSyncAction.SyncActionValue{
				Timestamp: proto.Int64(time.Now().UnixMilli()),
				QuickReplyAction: &waSyncAction.QuickReplyAction{
					Shortcut: proto.String(qr.Shortcut),
					Message:  proto.String(qr.Message),
					Keywords: qr.Keywords,
					Count:    proto.Int32(qr.Count),
					Deleted:  proto.Bool(false),
				},
			},
		}},
	}
	if err := client.SendAppState(ctx, patch); err != nil {
		return markOffline(err)
	}
	st := b.quickRepliesState()
	stored := qr
	stored.Keywords = slices.Clone(qr.Keywords)
	st.mu.Lock()
	st.items[quickReplyKeyOf(qr.Shortcut)] = stored
	st.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}

// DeleteQuickReply removes a WhatsApp Business quick reply in memory and syncs
// the deletion over app state (WAPatchRegular).
func (b *Backend) DeleteQuickReply(ctx context.Context, shortcut string) error {
	sc := strings.TrimSpace(strings.TrimPrefix(shortcut, "/"))
	if sc == "" {
		return model.ErrInvalid
	}
	key := quickReplyKeyOf(sc)
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}

	patch := appstate.PatchInfo{
		Type: appstate.WAPatchRegular,
		Mutations: []appstate.MutationInfo{{
			Index:   []string{"quick_reply", sc},
			Version: 2,
			Value: &waSyncAction.SyncActionValue{
				Timestamp: proto.Int64(time.Now().UnixMilli()),
				QuickReplyAction: &waSyncAction.QuickReplyAction{
					Shortcut: proto.String(sc),
					Deleted:  proto.Bool(true),
				},
			},
		}},
	}
	if err := client.SendAppState(ctx, patch); err != nil {
		return markOffline(err)
	}
	st := b.quickRepliesState()
	st.mu.Lock()
	delete(st.items, key)
	st.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}
