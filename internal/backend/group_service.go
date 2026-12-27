package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

var _ model.GroupService = (*Backend)(nil)

// groupDetailsTTL is how long a GroupDetails result is served from the
// cache without a network round trip.
const groupDetailsTTL = 60 * time.Second

// maxJIDLen bounds JIDs accepted from the UI; real ones are far shorter.
const maxJIDLen = 1024

// selfIDs are our own JIDs (without device): phone number and LID.
type selfIDs struct{ PN, LID types.JID }

// has reports whether j (any device) is one of our own JIDs.
func (s selfIDs) has(j types.JID) bool {
	if j.IsEmpty() {
		return false
	}
	j = j.ToNonAD()
	return (!s.PN.IsEmpty() && j == s.PN) || (!s.LID.IsEmpty() && j == s.LID)
}

// strings returns our own JIDs as strings (canonical forms first).
func (s selfIDs) strings() []string {
	var out []string
	for _, j := range []types.JID{s.PN, s.LID} {
		if !j.IsEmpty() {
			out = append(out, j.String())
		}
	}
	return out
}

// self returns our own JIDs (empty when not logged in).
func (b *Backend) self() selfIDs {
	c := b.client()
	if c == nil || c.DeviceStore() == nil || c.DeviceStore().ID == nil {
		return selfIDs{}
	}
	d := c.DeviceStore()
	s := selfIDs{PN: d.ID.ToNonAD()}
	if !d.LID.IsEmpty() {
		s.LID = d.LID.ToNonAD()
	}
	return s
}

// parseGroupJID validates a group chat JID from the UI; errors wrap
// model.ErrInvalid.
func parseGroupJID(chatID string) (types.JID, error) {
	if chatID == "" || len(chatID) > maxJIDLen {
		return types.JID{}, fmt.Errorf("%w: group JID of %d bytes", model.ErrInvalid, len(chatID))
	}
	j, err := parseJID(chatID)
	if err != nil || j.Server != types.GroupServer || j.User == "" {
		return types.JID{}, fmt.Errorf("%w: %q is not a group JID", model.ErrInvalid, chatID)
	}
	return j.ToNonAD(), nil
}

// memberJID is the canonical JID of a participant: its phone number when
// the participant is addressed by LID and the number is known, else canon.
func memberJID(p types.GroupParticipant, canon func(types.JID) types.JID) types.JID {
	if isLID(p.JID) && !p.PhoneNumber.IsEmpty() {
		return p.PhoneNumber.ToNonAD()
	}
	return canon(p.JID)
}

// disappearingOf maps WhatsApp's ephemeral setting to one of
// model.DisappearingTimers: off -> 0; a non-standard duration snaps to the
// nearest offered non-zero timer, so "on" never reads as "off".
func disappearingOf(on bool, secs uint32) time.Duration {
	if !on || secs == 0 {
		return 0
	}
	d := time.Duration(secs) * time.Second
	best := model.DisappearingTimers[1]
	for _, t := range model.DisappearingTimers[1:] {
		if absDur(t-d) < absDur(best-d) {
			best = t
		}
	}
	return best
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// memberNamer returns the Name and Phone of participant p, whose
// canonical JID is j.
type memberNamer func(j types.JID, p types.GroupParticipant) model.Member

// toGroupInfo converts whatsmeow's group metadata. canon maps JIDs to
// their stored form; name names a member (nil: no names). Pure: no I/O
// beyond what canon and name do.
func toGroupInfo(gi *types.GroupInfo, self selfIDs, canon func(types.JID) types.JID, name memberNamer) model.GroupInfo {
	if gi == nil {
		return model.GroupInfo{}
	}
	info := model.GroupInfo{
		JID: gi.JID.ToNonAD().String(), Name: validUTF8(gi.Name), CreatedAt: gi.GroupCreated,
		Locked: gi.IsLocked, Announce: gi.IsAnnounce, IsParent: gi.IsParent, IsDefaultSub: gi.IsDefaultSubGroup,
		AdminAddOnly: gi.MemberAddMode == types.GroupMemberAddModeAdmin, ApproveNewMembers: gi.IsJoinApprovalRequired,
		ParticipantCount: gi.ParticipantCount, DisappearingTimer: disappearingOf(gi.IsEphemeral, gi.DisappearingTimer),
	}
	if !gi.TopicDeleted {
		info.Topic = validUTF8(gi.Topic)
	}
	switch {
	case !gi.OwnerPN.IsEmpty():
		info.OwnerJID = gi.OwnerPN.ToNonAD().String()
	case !gi.OwnerJID.IsEmpty():
		info.OwnerJID = canon(gi.OwnerJID).String()
	}
	if !gi.LinkedParentJID.IsEmpty() {
		info.ParentJID = gi.LinkedParentJID.ToNonAD().String()
	}
	seen := make(map[string]int, len(gi.Participants))
	members := make([]model.Member, 0, len(gi.Participants))
	for _, p := range gi.Participants {
		if p.JID.IsEmpty() {
			continue
		}
		j := memberJID(p, canon)
		mine := self.has(p.JID) || self.has(p.PhoneNumber) || self.has(p.LID) || self.has(j)
		if mine {
			info.SelfIsMember = true
			info.SelfIsAdmin = info.SelfIsAdmin || p.IsAdmin || p.IsSuperAdmin
		}
		if i, dup := seen[j.String()]; dup { // the same person listed twice (LID and PN)
			members[i].IsAdmin = members[i].IsAdmin || p.IsAdmin || p.IsSuperAdmin
			members[i].IsSuperAdmin = members[i].IsSuperAdmin || p.IsSuperAdmin
			if name != nil && (members[i].Name == "" || members[i].Phone == "") { // the other entry may carry them
				n := name(j, p)
				if members[i].Name == "" {
					members[i].Name = validUTF8(n.Name)
				}
				if members[i].Phone == "" {
					members[i].Phone = n.Phone
				}
			}
			continue
		}
		m := model.Member{JID: j.String()}
		if name != nil {
			n := name(j, p)
			m.Name, m.Phone = validUTF8(n.Name), n.Phone
		}
		m.IsAdmin, m.IsSuperAdmin = p.IsAdmin || p.IsSuperAdmin, p.IsSuperAdmin
		seen[m.JID] = len(members)
		members = append(members, m)
	}
	info.Members = sortGroupMembers(members)
	if info.ParticipantCount <= 0 {
		info.ParticipantCount = len(info.Members)
	}
	return info
}

// memberRank orders super admins, then admins, then everyone else.
func memberRank(m model.Member) int {
	switch {
	case m.IsSuperAdmin:
		return 0
	case m.IsAdmin:
		return 1
	}
	return 2
}

// foldName is the case-insensitive sort key of a member name.
func foldName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// sortGroupMembers returns a sorted copy of ms: super admins, admins, then
// the rest; within each, named members by folded name before unnamed ones
// (by phone, then JID). The sort is stable.
func sortGroupMembers(ms []model.Member) []model.Member {
	out := slices.Clone(ms)
	slices.SortStableFunc(out, func(a, b model.Member) int {
		if r := memberRank(a) - memberRank(b); r != 0 {
			return r
		}
		an, bn := foldName(a.Name), foldName(b.Name)
		switch {
		case an == "" && bn != "":
			return 1
		case an != "" && bn == "":
			return -1
		}
		return cmpChain(strings.Compare(an, bn), strings.Compare(a.Phone, b.Phone), strings.Compare(a.JID, b.JID))
	})
	return out
}

// cmpChain returns the first non-zero comparison.
func cmpChain(cs ...int) int {
	for _, c := range cs {
		if c != 0 {
			return c
		}
	}
	return 0
}

// memberName returns the Name (blank when only a number or JID is known)
// and Phone of a member's canonical JID from the local contact store.
func (b *Backend) memberName(j types.JID) model.Member {
	return contactMember(b.contactFor(j))
}

func contactMember(c Contact) model.Member {
	n := c.DisplayName()
	if n == c.Phone || n == c.JID {
		n = ""
	}
	return model.Member{JID: c.JID, Name: n, Phone: c.Phone}
}

// maxMaskedPhone bounds a participant's DisplayName used as its number
// (bytes): an obfuscated phone number is far shorter; a longer one is
// not a number and is dropped.
const maxMaskedPhone = 64

// participantName names participant p (canonical JID j): the contact
// under j (the phone number when known: the address book), else the
// contact stored under the participant's LID (whatsmeow keeps names
// received from LID-addressed messages there). Blank names are skipped.
// The DisplayName the group lists is no name: whatsmeow documents it as
// the obfuscated phone number of an anonymous member of an announcement
// group, so it only fills an unknown Phone (shown, sorted and matched as
// a number, like any other).
func (b *Backend) participantName(j types.JID, p types.GroupParticipant) model.Member {
	m := b.memberName(j)
	if m.Phone == "" {
		m.Phone = maskedPhone(p.DisplayName)
	}
	if m.Name != "" {
		return m
	}
	if lid := participantLID(p); !lid.IsEmpty() && lid != j {
		if cs := b.contactStore(); cs != nil {
			if info, err := cs.GetContact(b.ctx, lid); err == nil {
				m.Name = contactName(info)
			}
		}
	}
	return m
}

// maskedPhone is a participant's DisplayName as a number: trimmed, valid
// UTF-8; "" when blank or longer than maxMaskedPhone.
func maskedPhone(display string) string {
	d := strings.TrimSpace(validUTF8(display))
	if blankName(d) || len(d) > maxMaskedPhone {
		return ""
	}
	return d
}

// participantLID is p's LID (without device): its LID field, else its JID
// when that is a LID; empty when unknown.
func participantLID(p types.GroupParticipant) types.JID {
	switch {
	case !p.LID.IsEmpty():
		return p.LID.ToNonAD()
	case isLID(p.JID):
		return p.JID.ToNonAD()
	}
	return types.EmptyJID
}

// groupInfoFrom converts gi with the current session's names and JIDs.
func (b *Backend) groupInfoFrom(gi *types.GroupInfo) model.GroupInfo {
	return toGroupInfo(gi, b.self(), b.canon, b.participantName)
}

// A successful details fetch can omit our participant (or its phone/LID
// mapping). Keep confirmed membership in that case, without inferring admin
// rights. Explicit not-in-group errors are handled separately.
func (j *joinedGroups) reconcileMembership(id string, info *model.GroupInfo, snap uint64) {
	if info.SelfIsMember && j.setSince(id, true, snap) {
		return
	}
	if member, known := j.recorded(id); known {
		info.SelfIsMember = member
		if !member {
			info.SelfIsAdmin = false
		}
	}
}

// storedName is the stored chat name of jid ("" when unknown).
func (b *Backend) storedName(jid string) string {
	if st := b.st(); st != nil {
		if c, err := st.Chat(jid); err == nil {
			return c.Name
		}
	}
	return ""
}

// clock is the backend's time source.
func (b *Backend) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// GroupDetails returns a group's metadata and members, admins first. A
// result fetched less than 60 s ago (and not invalidated by a group
// notification since) is returned without network I/O; otherwise it is
// fetched from WhatsApp. Errors: model.ErrInvalid (not a group JID),
// model.ErrNotFound (the group does not exist); when we are no longer a
// participant it returns just the JID and stored name (SelfIsMember false,
// no members) and a nil error. Concurrent fetches of one group share one
// round trip. Offline, the last cached value is returned (nil error) if there
// is one. Performs network and disk I/O; never call it on the GTK main
// thread. No events follow (a changed name is stored and EventChatUpdate
// published). The answer is recorded in the session the call started on;
// after a logout during the fetch nothing is stored or cached.
func (b *Backend) GroupDetails(ctx context.Context, chatID string) (model.GroupInfo, error) {
	j, err := parseGroupJID(chatID)
	if err != nil {
		return model.GroupInfo{}, err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.GroupInfo{}, err
	}
	defer done()
	id := j.String()
	s := b.cur() // the answer goes into this session only
	cache := adminsOf(s)
	if info, ok := cache.details(id, b.clock()); ok {
		return info, nil
	}
	joined := joinedOf(s)
	// The snapshot is the shared fetch's, taken as it starts: a join/leave
	// event during the fetch wins for every caller sharing its answer.
	gi, snap, err := cache.fetchOnce(ctx, id, func(ctx context.Context) (*types.GroupInfo, uint64, error) {
		snap := joined.snapshot()
		gi, err := b.fetchGroupInfo(ctx, j)
		return gi, snap, err
	})
	switch {
	case err == nil:
		info := b.groupInfoFrom(gi)
		info.JID = id
		if b.cur() != s {
			return info, nil // logged out during the fetch: store and cache nothing
		}
		joined.reconcileMembership(id, &info, snap)
		b.storeGroupMeta(id, gi, true)
		b.cacheGroup(cache, id, gi, info)
		b.warmRoster(id, gi, info) // M3's roster shares the fetch
		return info, nil
	case errors.Is(err, whatsmeow.ErrNotInGroup):
		return b.markGroupLeftSince(s, id, snap), nil
	case errors.Is(err, whatsmeow.ErrGroupNotFound):
		joined.setSince(id, false, snap) // gone for us: the UI counts it as left
		return model.GroupInfo{}, fmt.Errorf("%w: group %s", model.ErrNotFound, id)
	case ctx.Err() != nil:
		return model.GroupInfo{}, ctx.Err()
	case b.offline(err):
		if info, ok := cache.stale(id); ok {
			return info, nil
		}
	}
	return model.GroupInfo{}, err
}

// fetchGroupInfo asks WhatsApp for j's metadata; a nil result counts as
// whatsmeow.ErrGroupNotFound.
func (b *Backend) fetchGroupInfo(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
	client, err := b.loggedIn()
	if err != nil {
		return nil, err
	}
	gi, err := client.GetGroupInfo(ctx, j)
	if err == nil && gi == nil {
		err = whatsmeow.ErrGroupNotFound
	}
	return gi, err
}

// storeGroupMeta stores gi's name (unless withName is false) and community
// links (parent, parent flag, announcement flag) when they add to the
// stored chat row, then
// publishes EventChatUpdate. Rows from history sync lack the links,
// which the send guard needs for announcement groups
// (storedAnnouncement). Links the fetch does not carry keep the stored
// ones (a group sync stores the complete links), and an empty name keeps
// the stored name. A group without a stored row is stored only with a
// name.
func (b *Backend) storeGroupMeta(id string, gi *types.GroupInfo, withName bool) {
	name := ""
	if withName {
		name = validUTF8(gi.Name)
	}
	c, err := b.st().Chat(id)
	if err != nil {
		if name != "" && errors.Is(err, store.ErrNotFound) {
			b.storeGroup(id, name, gi.LinkedParentJID, gi.IsParent, gi.IsDefaultSubGroup)
			b.publishChatUpdate(id)
		}
		return
	}
	parent := gi.LinkedParentJID
	if parent.IsEmpty() && c.ParentJID != "" {
		if p, perr := types.ParseJID(c.ParentJID); perr == nil {
			parent = p
		}
	}
	isParent, isDefaultSub := c.IsParent || gi.IsParent, c.IsDefaultSub || gi.IsDefaultSubGroup
	parentStr := ""
	if !parent.IsEmpty() {
		parentStr = parent.String()
	}
	if (name == "" || name == c.Name) && parentStr == c.ParentJID && isParent == c.IsParent && isDefaultSub == c.IsDefaultSub {
		return
	}
	b.storeGroup(id, name, parent, isParent, isDefaultSub)
	b.publishChatUpdate(id)
}

// LeaveGroup leaves a group (or community parent). On success the cached
// details say SelfIsMember=false and EventGroupUpdate (Group set) then
// EventChatUpdate follow; on error nothing is published and the error is
// returned as is (model.ErrInvalid for a non-group JID, model.ErrUnsupported
// when the client cannot leave groups, ErrNotReady offline). Performs
// network I/O; never call it on the GTK main thread.
func (b *Backend) LeaveGroup(ctx context.Context, chatID string) error {
	j, err := parseGroupJID(chatID)
	if err != nil {
		return err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	gc, err := groupClient(client)
	if err != nil {
		return err
	}
	s := b.cur()
	if err := gc.LeaveGroup(ctx, j); err != nil {
		return err
	}
	id := j.String()
	info := b.markGroupLeft(s, id)
	b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id, Group: &info})
	b.publishChatUpdate(id)
	return nil
}

// storeGroupName stores a new name for group id, keeping its stored
// community links (a notification carries only the name).
func (b *Backend) storeGroupName(id, name string) {
	parent, isParent, isDefaultSub := types.EmptyJID, false, false
	if c, err := b.st().Chat(id); err == nil {
		if p, perr := types.ParseJID(c.ParentJID); perr == nil && c.ParentJID != "" {
			parent = p
		}
		isParent, isDefaultSub = c.IsParent, c.IsDefaultSub
	} else if !errors.Is(err, store.ErrNotFound) {
		b.log.Warnf("group %s: %v", id, err)
	}
	b.storeGroup(id, name, parent, isParent, isDefaultSub)
}

// groupTimer is gi's disappearing timer in seconds (0 = off).
func groupTimer(gi *types.GroupInfo) uint32 {
	if !gi.IsEphemeral {
		return 0
	}
	return gi.DisappearingTimer
}

// cacheGroup records group metadata fetched from WhatsApp now: the details
// and admins in cache, and the disappearing timer in the store as set at
// the estimated server time (serverNow: it is ordered against
// notifications' server stamps).
func (b *Backend) cacheGroup(cache *adminCache, id string, gi *types.GroupInfo, info model.GroupInfo) {
	now := b.clock()
	cache.setFromInfo(id, info, now)
	cache.addKeys(id, participantKeys(gi))
	b.recordTimer(id, groupTimer(gi), b.serverNow().Unix())
}

// participantKeys maps every raw form of gi's participants (JID, phone
// number, LID; without device) to their admin flag.
func participantKeys(gi *types.GroupInfo) map[string]bool {
	keys := make(map[string]bool, 2*len(gi.Participants))
	for _, p := range gi.Participants {
		admin := p.IsAdmin || p.IsSuperAdmin
		for _, j := range []types.JID{p.JID, p.PhoneNumber, p.LID} {
			if !j.IsEmpty() {
				keys[j.ToNonAD().String()] = keys[j.ToNonAD().String()] || admin
			}
		}
	}
	return keys
}
