package fake

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Mirrors of the real backend's account syncs, for UI tests: the real
// backend learns the followed channels from WhatsApp after connecting and
// imports status updates from history sync, announcing both while the UI
// already shows its tabs.

// FollowChannel adds (or replaces) a followed channel with its posts and
// emits EventChatListRefresh, as the real backend does when its background
// channel sync stores channels. The chat's Kind becomes ChatNewsletter, its
// preview the newest post; posts take the channel's ID as ChatID and
// sender.
func (b *Backend) FollowChannel(c model.Chat, posts []model.Message) error {
	if !strings.HasSuffix(c.ID, "@newsletter") || c.ID == "@newsletter" {
		return fmt.Errorf("fake: %q is not a channel JID", c.ID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	msgs := slices.Clone(posts)
	for i := range msgs {
		msgs[i].ChatID, msgs[i].SenderID, msgs[i].FromMe = c.ID, c.ID, false
	}
	slices.SortStableFunc(msgs, func(x, y model.Message) int {
		if model.CursorOf(x).Before(model.CursorOf(y)) {
			return -1
		}
		if model.CursorOf(y).Before(model.CursorOf(x)) {
			return 1
		}
		return 0
	})
	c.Kind = model.ChatNewsletter
	if len(msgs) > 0 {
		applyLast(&c, msgs[len(msgs)-1])
	}
	b.msgs[c.ID] = msgs
	i := slices.IndexFunc(b.x.channels, func(o model.Chat) bool { return o.ID == c.ID })
	if i >= 0 {
		b.x.channels[i] = c
	} else {
		b.x.channels = append(b.x.channels, c)
	}
	b.emitLocked(model.Event{Type: model.EventChatListRefresh})
	return nil
}

// errStatusMessage rejects an AddStatus argument that cannot be a status.
var errStatusMessage = errors.New("fake: a status update needs an ID and a sender")

// AddStatus stores a status update of someone else (ChatID becomes
// status@broadcast) and emits EventStatusUpdate with it, as the real
// backend does for live updates and those imported from history sync.
func (b *Backend) AddStatus(m model.Message) error {
	if m.ID == "" || m.SenderID == "" || m.FromMe {
		return errStatusMessage
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	m.ChatID = model.StatusBroadcastJID
	all := b.msgs[model.StatusBroadcastJID]
	if slices.ContainsFunc(all, func(o model.Message) bool { return o.ID == m.ID }) {
		return nil // announced once, like the backend
	}
	b.msgs[model.StatusBroadcastJID] = append(all, m)
	ev := m
	b.emitLocked(model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &ev})
	return nil
}
