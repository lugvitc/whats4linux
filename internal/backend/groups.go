package backend

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// GroupSummary is a joined group as listed by Groups.
type GroupSummary struct {
	JID              string
	Name             string
	Topic            string
	OwnerJID         string
	ParticipantCount int
	ParentJID        string // community parent; "" when not in a community
	IsParent         bool   // community parent group
	IsDefaultSub     bool   // community announcement group
}

// Group is the detail view of one group.
type Group struct {
	JID              string
	Name             string
	Topic            string
	Locked           bool // only admins edit group info
	Announce         bool // only admins send messages
	Owner            Contact
	CreatedAt        time.Time
	ParticipantCount int
	Participants     []GroupParticipant
}

// GroupParticipant is a member of a group.
type GroupParticipant struct {
	Contact Contact
	IsAdmin bool
}

// onConnected runs the post-connect work in the background: group
// metadata, app-state recovery, presence, own avatar, the LID→PN pass and
// the re-send of edits whose outcome was unknown.
func (b *Backend) onConnected() {
	b.startBackground(func() {
		if err := b.syncGroups(b.ctx); err != nil {
			b.log.Warnf("group sync: %v", err)
		}
		b.repairGroupNames()
	})
	b.startBackground(func() {
		b.queuePendingDeletes()
		b.recoverAppState()
		b.loadChatFolders()
	})
	b.startBackground(func() {
		if client, err := b.loggedIn(); err == nil {
			if err := client.SendPresence(b.ctx, types.PresenceAvailable); err != nil {
				b.log.Warnf("send presence: %v", err)
			}
			b.subscribeActivePresence()
			b.refreshAvatar(b.ownJID(), false)
		}
	})
	b.requeueAvatars()
	b.startBackground(b.runLIDPass)
	b.startBackground(b.resendEdits) // edits whose outcome was unknown
	// The server's privacy switches (read receipts above all) into
	// app_settings.json: receipts fail closed until the value is known.
	b.startPrivacySync()
}

// syncGroups stores every joined group's metadata (name, community links)
// in the chats table. Parent communities that only appear as a linked
// parent are looked up once.
func (b *Backend) syncGroups(ctx context.Context) error {
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	s := b.cur()
	joined := joinedOf(s)
	snap := joined.snapshot()
	groups, err := client.GetJoinedGroups(ctx)
	if err != nil {
		return fmt.Errorf("joined groups: %w", err)
	}
	joined.replace(groups, snap)
	cache := adminsOf(s)
	seen := map[string]bool{}
	for _, g := range groups {
		if g == nil {
			continue
		}
		seen[g.JID.String()] = true
		b.storeGroup(g.JID.String(), g.Name, g.LinkedParentJID, g.IsParent, g.IsDefaultSubGroup)
		id := g.JID.ToNonAD().String()
		if member, _ := joined.recorded(id); !member {
			continue // a newer leave won over this list
		}
		info := b.groupInfoFrom(g)
		wasMember, _, known := cache.selfState(id)
		if !info.SelfIsMember {
			// GetJoinedGroups confirms membership even with a partial list.
			// Preserve more complete details, or fetch roles when opened.
			if !known || !wasMember {
				info.SelfIsMember = true
				b.cacheGroup(cache, id, g, info)
				cache.invalidate(id)
			}
		} else {
			b.cacheGroup(cache, id, g, info)
		}
		if known && !wasMember {
			// Recheck an already open chat that was locked before sync.
			b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id})
		}
	}
	for _, g := range groups {
		if g == nil {
			continue
		}
		parent := g.LinkedParentJID
		if parent.IsEmpty() || seen[parent.String()] {
			continue
		}
		seen[parent.String()] = true
		name := ""
		if info, err := client.GetGroupInfo(ctx, parent); err == nil && info != nil {
			name = info.Name
		}
		b.storeGroup(parent.String(), name, types.EmptyJID, true, false)
	}
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return nil
}

// storeGroup upserts group metadata into its chat row. An empty name keeps
// the stored one.
func (b *Backend) storeGroup(jid, name string, parent types.JID, isParent, isDefaultSub bool) {
	kind := model.ChatGroup
	if isParent {
		kind = model.ChatCommunity
	}
	parentJID := ""
	if !parent.IsEmpty() {
		parentJID = parent.String()
	}
	p := store.ChatPatch{JID: jid, Kind: &kind, ParentJID: &parentJID, IsParent: &isParent, IsDefaultSub: &isDefaultSub}
	if name = validUTF8(name); name != "" {
		p.Name = &name
	}
	if err := b.st().UpsertChat(p); err != nil {
		b.log.Warnf("store group %s: %v", jid, err)
		return
	}
	b.chatMu.Lock()
	b.kindKnown[jid] = true
	if isParent {
		b.parents[jid] = true
	} else {
		delete(b.parents, jid)
	}
	b.chatMu.Unlock()
}

// repairGroupNames fetches names for group chats stored without one
// (groups first seen in early history sync).
func (b *Backend) repairGroupNames() {
	if !b.groupRepairing.CompareAndSwap(false, true) {
		return
	}
	defer b.groupRepairing.Store(false)
	client, err := b.loggedIn()
	if err != nil {
		return
	}
	chats, err := b.st().Chats()
	if err != nil {
		return
	}
	repaired := 0
	for _, c := range chats {
		if c.Name != "" || (c.Kind != model.ChatGroup && c.Kind != model.ChatCommunity) {
			continue
		}
		j, err := types.ParseJID(c.ID)
		if err != nil || j.Server != types.GroupServer {
			continue
		}
		gi, err := client.GetGroupInfo(b.ctx, j)
		if err != nil || gi == nil || gi.Name == "" {
			continue
		}
		b.storeGroup(c.ID, gi.Name, gi.LinkedParentJID, gi.IsParent, gi.IsDefaultSubGroup)
		repaired++
	}
	if repaired > 0 {
		b.log.Infof("repaired %d group name(s)", repaired)
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}

// RefreshGroups re-syncs group metadata from WhatsApp.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) RefreshGroups(ctx context.Context) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	return b.syncGroups(ctx)
}

// Groups lists the joined groups live from WhatsApp (network) and refreshes
// the stored metadata.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) Groups(ctx context.Context) ([]GroupSummary, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return nil, err
	}
	joined := joinedOf(b.cur())
	snap := joined.snapshot()
	groups, err := client.GetJoinedGroups(ctx)
	if err != nil {
		return nil, err
	}
	joined.replace(groups, snap)
	out := make([]GroupSummary, 0, len(groups))
	for _, g := range groups {
		b.storeGroup(g.JID.String(), g.Name, g.LinkedParentJID, g.IsParent, g.IsDefaultSubGroup)
		s := GroupSummary{JID: g.JID.String(), Name: validUTF8(g.Name), Topic: validUTF8(g.Topic), OwnerJID: b.canon(g.OwnerJID).String(),
			ParticipantCount: len(g.Participants), IsParent: g.IsParent, IsDefaultSub: g.IsDefaultSubGroup}
		if !g.LinkedParentJID.IsEmpty() {
			s.ParentJID = g.LinkedParentJID.String()
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// GroupInfo returns a group's details and members.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) GroupInfo(ctx context.Context, groupJID string) (Group, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return Group{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return Group{}, err
	}
	jid, err := parseJID(groupJID)
	if err != nil || jid.Server != types.GroupServer {
		return Group{}, fmt.Errorf("backend: %q is not a group JID", groupJID)
	}
	gi, err := client.GetGroupInfo(ctx, jid)
	if err != nil {
		return Group{}, err
	}
	if gi != nil {
		// The @ popup asks here first: warm M3's roster with the same fetch
		// so the first mention of a session already resolves @lid JIDs.
		info := b.groupInfoFrom(gi)
		info.JID = jid.String()
		b.warmRoster(jid.String(), gi, info)
	}
	g := Group{
		JID: jid.String(), Name: validUTF8(gi.Name), Topic: validUTF8(gi.Topic), Locked: gi.IsLocked, Announce: gi.IsAnnounce,
		Owner: b.contactFor(gi.OwnerJID), CreatedAt: gi.GroupCreated, ParticipantCount: gi.ParticipantCount,
	}
	for _, p := range gi.Participants {
		g.Participants = append(g.Participants, GroupParticipant{Contact: b.contactFor(p.JID), IsAdmin: p.IsAdmin})
	}
	if g.ParticipantCount == 0 {
		g.ParticipantCount = len(g.Participants)
	}
	return g, nil
}
