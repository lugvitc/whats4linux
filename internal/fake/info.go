package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

var (
	_ model.GroupService           = (*Backend)(nil)
	_ model.ContactInfoService     = (*Backend)(nil)
	_ model.BusinessProfileService = (*Backend)(nil)
	_ model.Blocker                = (*Backend)(nil)
	_ model.MediaGallery           = (*Backend)(nil)
)

// GroupDetails returns a group's (or community parent's) metadata and
// members, admins first then by name (unnamed members last, by phone).
func (b *Backend) GroupDetails(ctx context.Context, chatID string) (model.GroupInfo, error) {
	if err := ctx.Err(); err != nil {
		return model.GroupInfo{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.groupInfoLocked(chatID)
}

// groupInfoLocked assembles GroupInfo from the metadata and members.
// Caller holds b.mu.
func (b *Backend) groupInfoLocked(chatID string) (model.GroupInfo, error) {
	if b.closed {
		return model.GroupInfo{}, ErrClosed
	}
	g, ok := b.x.groups[chatID]
	if !ok {
		return model.GroupInfo{}, fmt.Errorf("fake: unknown group %q: %w", chatID, model.ErrNotFound)
	}
	if c, ok := b.chats[chatID]; ok {
		g.Name = c.Name
	}
	g.DisappearingTimer = b.disappearingTimer(chatID)
	g.Members = sortMembers(slices.Clone(b.members[chatID]))
	g.ParticipantCount = len(g.Members)
	for _, mb := range g.Members {
		if mb.JID == selfJID {
			g.SelfIsMember, g.SelfIsAdmin = true, mb.IsAdmin
		}
	}
	return g, nil
}

// sortMembers orders the owner, then admins, then everyone else; by name
// within each, unnamed members last (by phone).
func sortMembers(ms []model.Member) []model.Member {
	rank := func(m model.Member) int {
		switch {
		case m.IsSuperAdmin:
			return 0
		case m.IsAdmin:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(ms, func(a, c model.Member) int {
		if r := cmp.Compare(rank(a), rank(c)); r != 0 {
			return r
		}
		if (a.Name == "") != (c.Name == "") {
			if a.Name == "" {
				return 1
			}
			return -1
		}
		if r := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(c.Name)); r != 0 {
			return r
		}
		return cmp.Compare(a.Phone+a.JID, c.Phone+c.JID)
	})
	return ms
}

// LeaveGroup removes us from a group (ErrNotAllowed when not a member).
// EventGroupUpdate and, for a listed chat, EventChatUpdate follow.
func (b *Backend) LeaveGroup(ctx context.Context, chatID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	g, err := b.groupInfoLocked(chatID)
	if err != nil {
		return err
	}
	if !g.SelfIsMember {
		return fmt.Errorf("fake: not a member of %q: %w", chatID, model.ErrNotAllowed)
	}
	b.members[chatID] = slices.DeleteFunc(slices.Clone(b.members[chatID]), func(m model.Member) bool { return m.JID == selfJID })
	g, _ = b.groupInfoLocked(chatID)
	b.emitLocked(model.Event{Type: model.EventGroupUpdate, ChatID: chatID, Group: &g})
	if c, ok := b.chats[chatID]; ok {
		cp := *c
		b.emitLocked(model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &cp})
	}
	return nil
}

// userJID reports whether jid is a user JID (phone number or LID).
func userJID(jid string) bool {
	user, server, ok := strings.Cut(jid, "@")
	return ok && user != "" && !strings.ContainsAny(user, "@ \t\n") && (server == "s.whatsapp.net" || server == "lid")
}

// ContactDetails returns a contact's profile: a fixture profile, or one
// derived from a direct chat, group membership or the address book.
func (b *Backend) ContactDetails(ctx context.Context, jid string) (model.ContactInfo, error) {
	if err := ctx.Err(); err != nil {
		return model.ContactInfo{}, err
	}
	if !userJID(jid) {
		return model.ContactInfo{}, fmt.Errorf("fake: %q is not a user JID: %w", jid, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.ContactInfo{}, ErrClosed
	}
	if jid == selfJID {
		b.expireAboutLocked()
	}
	ci, ok := b.x.contacts[jid]
	if !ok {
		name := b.contactNameLocked(jid)
		if name == "" && !b.isMemberLocked(jid) {
			return model.ContactInfo{}, fmt.Errorf("fake: unknown contact %q: %w", jid, model.ErrNotFound)
		}
		ci = model.ContactInfo{JID: jid, Name: name}
		if strings.HasSuffix(jid, "@s.whatsapp.net") {
			ci.Phone = phoneOf(jid)
		}
	}
	ci.Blocked = b.x.blocked[jid]
	ci.DisappearingTimer = b.disappearingTimer(jid)
	return ci, nil
}

// isMemberLocked reports whether jid is in any fixture group.
func (b *Backend) isMemberLocked(jid string) bool {
	for _, ms := range b.members {
		if slices.ContainsFunc(ms, func(m model.Member) bool { return m.JID == jid }) {
			return true
		}
	}
	return false
}

// SetBlocked blocks or unblocks a user. EventBlockChanged follows.
func (b *Backend) SetBlocked(ctx context.Context, jid string, blocked bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !userJID(jid) || jid == selfJID {
		return fmt.Errorf("fake: cannot block %q: %w", jid, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if blocked {
		b.x.blocked[jid] = true
	} else {
		delete(b.x.blocked, jid)
	}
	b.emitLocked(model.Event{Type: model.EventBlockChanged, JID: jid, Enabled: blocked})
	return nil
}

// IsBlocked reports whether a user is blocked.
func (b *Backend) IsBlocked(ctx context.Context, jid string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !userJID(jid) {
		return false, fmt.Errorf("fake: %q is not a user JID: %w", jid, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false, ErrClosed
	}
	return b.x.blocked[jid], nil
}

// ReportChat is not supported (user decision): known chats return
// model.ErrUnsupported, unknown ones ErrNotFound.
func (b *Backend) ReportChat(ctx context.Context, chatID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if _, ok := b.msgs[chatID]; !ok {
		return errUnknownChat(chatID)
	}
	return fmt.Errorf("fake: reporting chats: %w", model.ErrUnsupported)
}

// ChatGallery pages a chat's media (images, videos, GIFs), links (URL
// entities or a preview) or documents newest→oldest, strictly before
// `before` (nil = newest); limit is clamped to 1..200. Deleted messages
// are skipped.
func (b *Backend) ChatGallery(ctx context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind < model.GalleryMedia || kind > model.GalleryDocs {
		return nil, fmt.Errorf("fake: gallery kind %d: %w", kind, model.ErrInvalid)
	}
	limit = min(max(limit, 1), maxFetchLimit)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	msgs, ok := b.msgs[chatID]
	if !ok {
		return nil, errUnknownChat(chatID)
	}
	out := []model.Message{}
	for i := len(msgs) - 1; i >= 0 && len(out) < limit; i-- {
		m := msgs[i]
		if before != nil && !model.CursorOf(m).Before(*before) {
			continue
		}
		if inGallery(m, kind) {
			out = append(out, m)
		}
	}
	return out, nil
}

func inGallery(m model.Message, kind model.GalleryKind) bool {
	if m.Deleted {
		return false
	}
	switch kind {
	case model.GalleryMedia:
		return m.Kind == model.KindImage || m.Kind == model.KindVideo
	case model.GalleryLinks:
		return m.LinkPreview != nil || slices.ContainsFunc(m.Entities, func(e model.Entity) bool { return e.Type == textfmt.URL })
	}
	return m.Kind == model.KindDocument
}
