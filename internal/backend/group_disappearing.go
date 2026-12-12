package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
)

var _ model.DisappearingSetter = (*Backend)(nil)

// dmTimerKey keys the per-session dmTimerMap (sessionValue).
type dmTimerKey struct{}

// dmTimerMap is the disappearing timer of direct chats as last seen this
// session (the schema has no column for it): from history sync, the
// peers' and our other devices' ephemeral-setting messages, the expiration
// carried by incoming messages, and SetDisappearingTimer. Unknown = 0.
type dmTimerMap struct {
	mu sync.Mutex
	m  map[string]time.Duration
}

func (t *dmTimerMap) get(chatID string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.m[chatID]
}

// set stores d for chatID and reports whether it changed.
func (t *dmTimerMap) set(chatID string, d time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	old, ok := t.m[chatID]
	t.m[chatID] = d
	return !ok || old != d
}

func dmTimersOf(s *session) *dmTimerMap {
	fresh := func() *dmTimerMap { return &dmTimerMap{m: map[string]time.Duration{}} }
	if s == nil || s == noSession {
		return fresh()
	}
	return sessionValue(s, dmTimerKey{}, fresh)
}

func (b *Backend) dmTimers() *dmTimerMap { return dmTimersOf(b.cur()) }

// isDirect reports whether j is a user chat (phone number or LID).
func isDirect(j types.JID) bool {
	return j.User != "" && (j.Server == types.DefaultUserServer || j.Server == types.HiddenUserServer)
}

// SetDisappearingTimer sets the disappearing-messages timer of a direct
// chat or group (model.DisappearingSetter). d must be one of
// model.DisappearingTimers (0 = off). Errors wrap model.ErrInvalid (bad d
// or JID), model.ErrUnsupported (channels, broadcast lists, status, a
// client that cannot do it), model.ErrNotFound (no such chat stored, or
// the group is gone) and model.ErrNotAllowed (we are not a member, or only
// admins may change the group's settings and we are not one). On success
// EventGroupUpdate follows for groups (Group set when details are cached),
// EventChatUpdate for direct chats. Performs network I/O; never call it on
// the GTK main thread.
func (b *Backend) SetDisappearingTimer(ctx context.Context, chatID string, d time.Duration) error {
	if err := model.CheckDisappearingTimer(d); err != nil {
		return err
	}
	j, err := parseChatJID(chatID)
	if err != nil {
		return err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	if j.Server != types.GroupServer {
		j = b.canon(j)
	}
	id := j.String()
	if _, err := b.st().Chat(id); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: chat %s", model.ErrNotFound, id)
	} else if err != nil {
		return err
	}
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	gc, err := groupClient(client)
	if err != nil {
		return err
	}
	cache := b.admins()
	if j.Server == types.GroupServer {
		if err := mayChangeGroup(cache, id, b.clock()); err != nil {
			return err
		}
	}
	if err := gc.SetDisappearingTimer(ctx, j, d, b.clock()); err != nil {
		return disappearingError(id, err)
	}
	if j.Server != types.GroupServer {
		b.dmTimers().set(id, d)
		b.publishChatUpdate(id)
		return nil
	}
	ev := model.Event{Type: model.EventGroupUpdate, ChatID: id}
	if _, ok := cache.stale(id); ok {
		info := cache.update(id, model.GroupInfo{}, b.clock(), func(g *model.GroupInfo) { g.DisappearingTimer = d })
		ev.Group = &info
	}
	b.publish(ev)
	return nil
}

// parseChatJID validates the JID of a chat whose timer is set: direct
// chats and groups; channels and broadcast lists are ErrUnsupported.
func parseChatJID(chatID string) (types.JID, error) {
	if chatID == "" || len(chatID) > maxJIDLen {
		return types.JID{}, fmt.Errorf("%w: chat JID of %d bytes", model.ErrInvalid, len(chatID))
	}
	j, err := parseJID(chatID)
	if err != nil || j.User == "" {
		return types.JID{}, fmt.Errorf("%w: %q is not a chat JID", model.ErrInvalid, chatID)
	}
	j = j.ToNonAD()
	if j.Server == types.GroupServer || isDirect(j) {
		return j, nil
	}
	return types.JID{}, fmt.Errorf("%w: disappearing messages in %s chats", model.ErrUnsupported, j.Server)
}

// mayChangeGroup refuses a settings change the cached details already
// rule out: not a member, or locked to admins and we are not one.
func mayChangeGroup(cache *adminCache, id string, now time.Time) error {
	info, ok := cache.details(id, now)
	switch {
	case !ok:
		return nil
	case !info.SelfIsMember:
		return fmt.Errorf("%w: not a member of %s", model.ErrNotAllowed, id)
	case info.Locked && !info.SelfIsAdmin:
		return fmt.Errorf("%w: only admins may change %s", model.ErrNotAllowed, id)
	}
	return nil
}

// disappearingError maps whatsmeow's errors to the model sentinels.
func disappearingError(id string, err error) error {
	switch {
	case errors.Is(err, whatsmeow.ErrIQForbidden), errors.Is(err, whatsmeow.ErrIQNotAuthorized), errors.Is(err, whatsmeow.ErrNotInGroup):
		return fmt.Errorf("%w: %s: %w", model.ErrNotAllowed, id, err)
	case errors.Is(err, whatsmeow.ErrIQNotFound), errors.Is(err, whatsmeow.ErrGroupNotFound):
		return fmt.Errorf("%w: %s: %w", model.ErrNotFound, id, err)
	case errors.Is(err, whatsmeow.ErrInvalidDisappearingTimer), errors.Is(err, whatsmeow.ErrIQBadRequest):
		return fmt.Errorf("%w: %s: %w", model.ErrInvalid, id, err)
	}
	return err
}

// contextInfoOf is the ContextInfo of a content message (nil for others).
func contextInfoOf(m *waE2E.Message) *waE2E.ContextInfo {
	switch {
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetContextInfo()
	case m.GetImageMessage() != nil:
		return m.GetImageMessage().GetContextInfo()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage().GetContextInfo()
	case m.GetAudioMessage() != nil:
		return m.GetAudioMessage().GetContextInfo()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage().GetContextInfo()
	case m.GetStickerMessage() != nil:
		return m.GetStickerMessage().GetContextInfo()
	}
	return nil
}

// trackDisappearing updates the direct chat timer of chat from one live
// message: an ephemeral-setting protocol message sets it (0 = off); a
// content message carrying an expiration turns it on. It reports whether
// the timer changed.
func trackDisappearing(t *dmTimerMap, chat types.JID, msg *waE2E.Message) bool {
	if !isDirect(chat) || msg == nil {
		return false
	}
	id := chat.String()
	if p := msg.GetProtocolMessage(); p != nil {
		if p.GetType() != waE2E.ProtocolMessage_EPHEMERAL_SETTING {
			return false
		}
		return t.set(id, disappearingOf(true, p.GetEphemeralExpiration()))
	}
	if exp := contextInfoOf(msg).GetExpiration(); exp > 0 {
		return t.set(id, disappearingOf(true, exp))
	}
	return false
}

// disappearingFromHistory records the timer of a direct chat from a
// history sync conversation that carries one.
func (b *Backend) disappearingFromHistory(s *session, conv *waHistorySync.Conversation) {
	if conv == nil || conv.EphemeralExpiration == nil {
		return
	}
	j, err := types.ParseJID(conv.GetID())
	if err != nil {
		return
	}
	if j = b.canon(j); isDirect(j) {
		dmTimersOf(s).set(j.String(), disappearingOf(true, conv.GetEphemeralExpiration()))
	}
}
