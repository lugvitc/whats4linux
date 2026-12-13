package fake

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.MessageStarrer = (*Backend)(nil)

// StarMessage stars or unstars a message (model.MessageStarrer). A change
// is published as EventMessageUpdate; starring a deleted message or a
// notice is model.ErrNotAllowed.
func (b *Backend) StarMessage(ctx context.Context, chatID, messageID string, star bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return err
	}
	m := &b.msgs[chatID][i]
	if star && (m.Deleted || m.Kind == model.KindDeleted || m.Kind == model.KindPinNotice) {
		return fmt.Errorf("fake: star %s: %w", messageID, model.ErrNotAllowed)
	}
	b.setStarLocked(chatID, m, star, b.opts.Now())
	return nil
}

// SimulateStar applies a star made on another device (an app-state star
// mutation). Unknown messages are ignored.
func (b *Backend) SimulateStar(chatID, messageID string, star bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i, err := b.msgIndexLocked(chatID, messageID); err == nil {
		b.setStarLocked(chatID, &b.msgs[chatID][i], star, b.opts.Now())
	}
}

// setStarLocked records the star of m and publishes a change. Caller
// holds b.mu.
func (b *Backend) setStarLocked(chatID string, m *model.Message, star bool, at time.Time) {
	if m.Starred == star {
		return
	}
	m.Starred = star
	if b.starredAt == nil {
		b.starredAt = map[msgKey]time.Time{}
	}
	k := msgKey{chatID, m.ID}
	if star {
		b.starredAt[k] = at
	} else {
		delete(b.starredAt, k)
	}
	b.emitUpdateLocked(chatID, *m)
}

// StarredMessages lists starred, not deleted messages, most recently
// starred first (then newest first): of chatID, or of every chat when
// chatID is "" (model.MessageStarrer).
func (b *Backend) StarredMessages(ctx context.Context, chatID string) ([]model.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if chatID != "" {
		if _, ok := b.msgs[chatID]; !ok {
			return nil, errUnknownChat(chatID)
		}
	}
	var out []model.Message
	for id, msgs := range b.msgs {
		if chatID != "" && id != chatID {
			continue
		}
		for _, m := range msgs {
			if m.Starred && !m.Deleted {
				out = append(out, m)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := b.starredAt[msgKey{out[i].ChatID, out[i].ID}], b.starredAt[msgKey{out[j].ChatID, out[j].ID}]
		if !ai.Equal(aj) {
			return ai.After(aj)
		}
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}
