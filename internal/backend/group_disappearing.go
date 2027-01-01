package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
)

var _ model.DisappearingSetter = (*Backend)(nil)

// isDirect reports whether j is a user chat (phone number or LID).
func isDirect(j types.JID) bool {
	return j.User != "" && (j.Server == types.DefaultUserServer || j.Server == types.HiddenUserServer)
}

// recordTimer stores chatID's disappearing timer (seconds) as set at since
// (Unix seconds); an older setting than the stored one is ignored. It
// reports whether the stored value changed. Local I/O.
func (b *Backend) recordTimer(chatID string, secs uint32, since int64) bool {
	st := b.st()
	if st == nil || chatID == "" {
		return false
	}
	changed, err := st.SetChatEphemeral(chatID, secs, since)
	if err != nil {
		b.log.Warnf("disappearing timer %s: %v", chatID, err)
	}
	return changed
}

// storedTimer is chatID's stored disappearing timer in seconds (0 = off
// or unknown). Local I/O.
func (b *Backend) storedTimer(chatID string) uint32 {
	st := b.st()
	if st == nil || chatID == "" {
		return 0
	}
	secs, _, err := st.ChatEphemeral(chatID)
	if err != nil {
		b.log.Debugf("disappearing timer %s: %v", chatID, err)
	}
	return secs
}

// chatExpiration is the disappearing timer (seconds; 0 = off) an outgoing
// message to chatID must carry in ContextInfo.Expiration: the stored value
// for both groups and direct chats. The store is the single source of truth
// (cacheGroup, group notifications and our own changes all write it with
// since-ordering); cached group details can be older than a later
// notification, so they are never consulted here. Local only (no network); safe on any goroutine
// but the GTK main thread (disk I/O).
func (b *Backend) chatExpiration(chatID string) uint32 {
	j, err := types.ParseJID(chatID)
	if err != nil || j.User == "" {
		return 0
	}
	j = j.ToNonAD()
	switch {
	case j.Server == types.GroupServer:
	case isDirect(j):
		j = b.canon(j)
	default:
		return 0
	}
	return b.storedTimer(j.String())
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
	b.recordTimer(id, uint32(d/time.Second), b.serverNow().Unix()) // ordered against server stamps
	if isDirect(j) {
		text := "You set disappearing messages to " + disappearingLabel(uint32(d/time.Second))
		if d == 0 {
			text = "You turned off disappearing messages"
		}
		b.groupNotice(id, "timer", b.ownJID(), b.serverNow(), text)
	}
	if j.Server != types.GroupServer {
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

// trackDisappearing records the timer of a direct chat from one live
// message sent at at: an ephemeral-setting protocol message sets it (0 =
// off) as of its EphemeralSettingTimestamp (else the message time); a
// content message's ContextInfo carries the timer in force as of its
// EphemeralSettingTimestamp (an expiration without one only fills in a
// chat with no known setting time). It reports whether the stored timer
// changed.
func (b *Backend) trackDisappearing(chat types.JID, msg *waE2E.Message, at time.Time) bool {
	if !isDirect(chat) || msg == nil {
		return false
	}
	msg = unwrapMessage(msg)
	if msg == nil {
		return false
	}
	id := chat.String()
	if p := msg.GetProtocolMessage(); p != nil {
		if p.GetType() != waE2E.ProtocolMessage_EPHEMERAL_SETTING {
			return false
		}
		since := p.GetEphemeralSettingTimestamp()
		if since <= 0 {
			since = at.Unix()
		}
		return b.recordTimer(id, p.GetEphemeralExpiration(), since)
	}
	ci := anyContextInfo(msg)
	if ci.GetEphemeralSettingTimestamp() <= 0 && ci.GetExpiration() == 0 {
		return false
	}
	return b.recordTimer(id, ci.GetExpiration(), ci.GetEphemeralSettingTimestamp())
}

// disappearingFromHistory records a chat's timer from a history sync
// conversation that carries one. A conversation without a setting time is
// an older snapshot than anything seen live, so its value only fills a
// chat with no known setting (fillTimer): with since 0 on both sides an
// untimed live value would otherwise lose the tie to it.
func (b *Backend) disappearingFromHistory(conv *waHistorySync.Conversation) {
	if conv == nil || conv.EphemeralExpiration == nil {
		return
	}
	j, err := types.ParseJID(conv.GetID())
	if err != nil || j.User == "" {
		return
	}
	if j = b.canon(j); isDirect(j) || j.Server == types.GroupServer {
		if since := conv.GetEphemeralSettingTimestamp(); since > 0 {
			b.recordTimer(j.String(), conv.GetEphemeralExpiration(), since)
			return
		}
		b.fillTimer(j.String(), conv.GetEphemeralExpiration())
	}
}

// fillTimer stores chatID's timer only when no setting is known yet (see
// store.FillChatEphemeral). Local I/O.
func (b *Backend) fillTimer(chatID string, secs uint32) {
	st := b.st()
	if st == nil || chatID == "" {
		return
	}
	if _, err := st.FillChatEphemeral(chatID, secs); err != nil {
		b.log.Warnf("disappearing timer %s: %v", chatID, err)
	}
}
