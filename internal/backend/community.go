package backend

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// CommunitySummary is an entry of the communities list.
type CommunitySummary struct {
	JID  string
	Name string
	// GroupCount is the number of groups linked to the community, without
	// its announcement group (as WhatsApp counts): the last live list
	// (communityCounts, joined and joinable groups, as the home shows),
	// else the stored rows (the groups we are in; a community whose home
	// was not opened this session shows only those, a known limitation).
	GroupCount      int
	AnnouncementJID string // default subgroup, even before its first message
}

// CommunityGroup is a group linked to a community.
type CommunityGroup = model.CommunityGroup

// CommunityDetails is the community home view.
type CommunityDetails struct {
	JID          string
	Name         string
	Topic        string
	CreatedAt    time.Time
	MemberCount  int
	Announcement *CommunityGroup
	Groups       []CommunityGroup
}

const (
	defaultCommunityName    = "Community"
	announcementsGroupLabel = "Announcements"
)

// summarizeCommunities derives the communities list from stored chats;
// live maps a community to its live group count (communityCounts), which
// wins over the stored rows. Announcement groups are never counted.
func summarizeCommunities(chats []model.Chat, live map[string]int) []CommunitySummary {
	count := map[string]int{}
	announcements := map[string]string{}
	for _, c := range chats {
		if c.IsDefaultSub {
			announcements[c.ParentJID] = c.ID
		} else if c.ParentJID != "" {
			count[c.ParentJID]++
		}
	}
	for id, n := range live {
		count[id] = n
	}
	var out []CommunitySummary
	for _, c := range chats {
		if !c.IsParent {
			continue
		}
		name := c.Name
		if name == "" {
			name = defaultCommunityName
		}
		out = append(out, CommunitySummary{JID: c.ID, Name: name, GroupCount: count[c.ID], AnnouncementJID: announcements[c.ID]})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// communityGroup labels a linked group; an unnamed (or parent-named)
// announcement group is called "Announcements".
func communityGroup(jid, name, communityName string, announcement, joined bool) CommunityGroup {
	g := CommunityGroup{JID: jid, Name: name, IsAnnouncement: announcement, IsJoined: joined}
	return labelCommunityGroup(g, communityName)
}

func labelCommunityGroup(g CommunityGroup, communityName string) CommunityGroup {
	if g.IsAnnouncement && (g.Name == "" || g.Name == communityName) {
		g.Name = announcementsGroupLabel
	}
	return g
}

func (d *CommunityDetails) add(g CommunityGroup) {
	if g.IsAnnouncement {
		d.Announcement = &g
		return
	}
	d.Groups = append(d.Groups, g)
}

// Communities lists the communities the user belongs to, from the local
// store (filled by the group sync after connecting; refreshed once from
// WhatsApp when it is still empty).
// Performs disk (and possibly network) I/O; never call it on the GTK main thread.
func (b *Backend) Communities(ctx context.Context) ([]CommunitySummary, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	chats, err := b.st().Chats()
	if err != nil {
		return nil, err
	}
	s := b.cur()
	counts := communityCountsOf(s)
	if _, err := b.loggedIn(); err == nil {
		for _, id := range counts.staleIDs() { // a refresh after a link change failed: retry
			b.refreshCommunityCount(s, id)
		}
	}
	// Leaving keeps local chat history. Only an explicit membership change
	// should hide a parent, since a joined-groups response can be incomplete.
	joined := joinedOf(s)
	visible := func(list []CommunitySummary) []CommunitySummary {
		return slices.DeleteFunc(list, func(c CommunitySummary) bool {
			member, known := joined.recorded(c.JID)
			return known && !member
		})
	}
	list := summarizeCommunities(chats, counts.snapshot())
	if len(list) > 0 {
		return visible(list), nil
	}
	if _, err := b.loggedIn(); err != nil {
		return list, nil //nolint:nilerr // offline: what is stored
	}
	if err := b.syncGroups(ctx); err != nil {
		return nil, err
	}
	if chats, err = b.st().Chats(); err != nil {
		return nil, err
	}
	return visible(summarizeCommunities(chats, counts.snapshot())), nil
}

// CommunityDetails returns a community's info and linked groups, live from
// WhatsApp with the stored links as fallback. IsJoined comes from the
// joined set (group sync + join/leave events; before the first sync, a
// stored row linked to the community); stored links count as joined unless
// an event said we left.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) CommunityDetails(ctx context.Context, communityJID string) (CommunityDetails, error) {
	d, _, _, err := b.communityDetails(ctx, communityJID)
	if err != nil {
		return CommunityDetails{}, err
	}
	return d, nil
}

// communityDetails implements CommunityDetails and reports whether the
// answer came from a genuine live WhatsApp response. live is true only
// after the linked-groups query succeeded with a live context; offline,
// stored or failed-network fallbacks return live=false with cause set to
// the failure that prevented the live path. A cancelled context or a
// closed/ended session is a hard error (err != nil), never a fallback.
// Caller must not hold b.mu.
func (b *Backend) communityDetails(ctx context.Context, communityJID string) (d CommunityDetails, live bool, cause error, err error) {
	jid, err := parseGroupJID(communityJID)
	if err != nil {
		return CommunityDetails{}, false, nil, err
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return CommunityDetails{}, false, nil, opErr
	}
	defer done()
	d = CommunityDetails{JID: jid.String(), Name: defaultCommunityName}
	c, err := b.st().Chat(d.JID)
	switch {
	case err == nil:
		if c.Name != "" {
			d.Name = c.Name
		}
	case errors.Is(err, store.ErrNotFound):
	default:
		return CommunityDetails{}, false, nil, err
	}
	if err := ctx.Err(); err != nil {
		return CommunityDetails{}, false, nil, err
	}
	fallback := func(cause error) (CommunityDetails, bool, error, error) {
		if err := ctx.Err(); err != nil {
			return CommunityDetails{}, false, nil, err
		}
		if err := b.addStoredGroups(&d); err != nil {
			return CommunityDetails{}, false, nil, err
		}
		if err := ctx.Err(); err != nil {
			return CommunityDetails{}, false, nil, err
		}
		return d, false, cause, nil
	}
	client, cerr := b.loggedIn()
	if cerr != nil {
		if errors.Is(cerr, ErrClosed) || errors.Is(cerr, model.ErrClosed) ||
			errors.Is(cerr, errSessionEnded) || errors.Is(cerr, model.ErrSessionEnded) {
			return CommunityDetails{}, false, nil, cerr
		}
		return fallback(cerr)
	}
	if err := ctx.Err(); err != nil {
		return CommunityDetails{}, false, nil, err
	}
	if info, ierr := client.GetGroupInfo(ctx, jid); ierr == nil && info != nil {
		if err := ctx.Err(); err != nil {
			return CommunityDetails{}, false, nil, err
		}
		if info.Name != "" {
			d.Name = validUTF8(info.Name)
		}
		d.Topic, d.CreatedAt = validUTF8(info.Topic), info.GroupCreated
	} else if err := ctx.Err(); err != nil {
		return CommunityDetails{}, false, nil, err
	}
	counts := communityCountsOf(b.cur())
	snap := counts.begin(d.JID)
	subs, suberr := communitySubgroups(ctx, client, jid)
	if err := ctx.Err(); err != nil {
		return CommunityDetails{}, false, nil, err
	}
	if suberr != nil {
		return fallback(suberr)
	}
	joined := b.joinedLookup(d.JID)
	set := joinedOf(b.cur())
	for _, g := range subs {
		g.IsJoined = joined(g.JID, g.IsAnnouncement)
		g.Pending = g.Pending || set.pendingRequest(g.JID)
		if g.Pending {
			// A stored chat (including the announcements fallback) isn't
			// evidence of membership while approval is pending.
			g.IsJoined, _ = set.recorded(g.JID)
			g.Pending = !g.IsJoined
		}
		d.add(labelCommunityGroup(g, d.Name))
	}
	counts.setSince(d.JID, len(d.Groups), snap) // not over a count read after a link change
	d.MemberCount = b.cachedMemberCount(ctx, client, d.JID, d.Announcement)
	if err := ctx.Err(); err != nil {
		return CommunityDetails{}, false, nil, err
	}
	return d, true, nil, nil
}

// communityMemberCount is a community's member count: the size of its
// announcement group, which every member of the community is in (what
// WhatsApp shows). The parent group's own participants are only its admins
// (or just us), and the linked-groups participants query may only cover
// the groups we are in, so neither is used. 0 (unknown, not shown) without
// an announcement group, or when it hides its participants (incognito)
// and gives no size; ok is false when the request failed (no answer).
// CommunityDetails calls it through cachedMemberCount.
func communityMemberCount(ctx context.Context, client waClient, ann *CommunityGroup) (n int, ok bool) {
	if ann == nil {
		return 0, true
	}
	j, err := parseJID(ann.JID)
	if err != nil {
		return 0, true
	}
	info, err := client.GetGroupInfo(ctx, j)
	switch {
	case err != nil || info == nil:
		return 0, false
	case info.ParticipantCount > 0:
		return info.ParticipantCount, true
	case info.IsIncognito:
		return 0, true
	}
	return len(info.Participants), true
}

// addStoredGroups adds the stored groups linked to community d.JID to d.
// They count as joined (rows come from group syncs and join events) unless
// the joined set knows otherwise (joinedLookup: an announcement group is
// joined while the community's row is stored).
func (b *Backend) addStoredGroups(d *CommunityDetails) error {
	chats, err := b.st().Chats()
	if err != nil {
		return err
	}
	joined := b.joinedLookup(d.JID)
	for _, c := range chats {
		if c.ParentJID == d.JID {
			d.add(communityGroup(c.ID, c.Name, d.Name, c.IsDefaultSub, joined(c.ID, c.IsDefaultSub)))
		}
	}
	return nil
}

// cachedCommunity returns what the store knows of community jid: its
// stored name and linked groups (no topic, member count or creation date),
// without network I/O. store.ErrNotFound when the community has no stored
// row. Disk I/O; never call it on the GTK main thread.
func (b *Backend) cachedCommunity(ctx context.Context, jid types.JID) (CommunityDetails, error) {
	_, done, opErr := b.op(ctx)
	if opErr != nil {
		return CommunityDetails{}, opErr
	}
	defer done()
	d := CommunityDetails{JID: jid.String(), Name: defaultCommunityName}
	c, err := b.st().Chat(d.JID)
	if err != nil {
		return CommunityDetails{}, err
	}
	if c.Name != "" {
		d.Name = c.Name
	}
	return d, b.addStoredGroups(&d)
}
