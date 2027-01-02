package backend

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/appstate"
)

// A favourite override is local. Sending a replacement FavoritesAction
// from a partial linked-device snapshot could remove other favourites.
func (b *Backend) chatOptionKey(option string) string {
	own := b.ownJID()
	if own == "" {
		return ""
	}
	return fmt.Sprintf("chat.%x.%s", sha256.Sum256([]byte(own)), option)
}

func (b *Backend) chatOptions(option string) map[string]any {
	key := b.chatOptionKey(option)
	if key == "" {
		return nil
	}
	opts, _ := settings.Snapshot()[key].(map[string]any)
	return opts
}

func (b *Backend) ChatTheme(id string) string {
	name, _ := b.chatOptions("theme")[id].(string)
	return name
}

func (b *Backend) setChatOption(ctx context.Context, id, option string, value any) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	j, err := b.actionChat(id)
	if err != nil {
		return err
	}
	id = j.String()
	key := b.chatOptionKey(option)
	if key == "" {
		return model.ErrOffline
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return settings.Update(func(m map[string]any) {
		prev, _ := m[key].(map[string]any)
		out := maps.Clone(prev)
		if out == nil {
			out = map[string]any{}
		}
		if value == "" {
			delete(out, id)
		} else {
			out[id] = value
		}
		m[key] = out
	})
}

// forgetAccountChatOptions removes per-account chat.<hash>.theme and
// chat.<hash>.favourite entries from app_settings.json on logout so contact
// and group JIDs do not survive account wipe on disk.
func (b *Backend) forgetAccountChatOptions(own string) {
	if own == "" {
		return
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(own)))
	themeKey := "chat." + sum + ".theme"
	favKey := "chat." + sum + ".favourite"
	snap := settings.Snapshot()
	_, hasTheme := snap[themeKey]
	_, hasFav := snap[favKey]
	if !hasTheme && !hasFav {
		return
	}
	if err := settings.Update(func(m map[string]any) {
		delete(m, themeKey)
		delete(m, favKey)
	}); err != nil {
		b.log.Warnf("settings: forget chat options: %v", err)
	}
}

func (b *Backend) SetChatTheme(ctx context.Context, id, theme string) error {
	switch theme {
	case "", "blue", "rose", "purple", "teal":
		return b.setChatOption(ctx, id, "theme", theme)
	default:
		return model.ErrInvalid
	}
}

func (b *Backend) SetChatFavorite(ctx context.Context, id string, on bool) error {
	if err := b.setChatOption(ctx, id, "favourite", on); err != nil {
		return err
	}
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}

func (b *Backend) SetChatList(ctx context.Context, id, listID string, on bool) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	j, err := b.actionChat(id)
	if err != nil {
		return err
	}
	id = j.String()
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(b.ChatFolders().Custom, func(l model.ChatFolder) bool { return l.ID == listID }) {
		return model.ErrNotFound
	}
	if err := c.SendAppState(ctx, appstate.BuildLabelChat(j, listID, on)); err != nil {
		return err
	}
	s := b.folders()
	s.mu.Lock()
	if l := s.labels[listID]; l != nil {
		if on {
			if l.chats == nil {
				l.chats = map[string]bool{}
			}
			l.chats[id] = true
		} else {
			delete(l.chats, id)
		}
	}
	s.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}

func (b *Backend) WalkLocalChat(ctx context.Context, id string, visit func(model.Message) error) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	return b.st().WalkChat(ctx, id, visit)
}

// Clear only the local snapshot. A concurrent arrival with a new ID survives.
// Use the same tombstones, pin cleanup and shared-media accounting as Delete for me.
func (b *Backend) ClearLocalChat(ctx context.Context, id string, keepStars bool) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	j, err := b.actionChat(id)
	if err != nil {
		return err
	}
	id = j.String()
	var ids []string
	err = b.st().WalkChat(ctx, id, func(m model.Message) error {
		if (!keepStars || !m.Starred) && (!m.FromMe || m.Status != model.StatusPending) {
			ids = append(ids, m.ID)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(ids) > 0 {
		removed := b.deleteLocal(id, ids)
		if len(removed) == 0 {
			return model.ErrNotFound
		}
		for _, mid := range removed {
			b.cancelEditResend(id, mid)
		}
	}
	return nil
}
