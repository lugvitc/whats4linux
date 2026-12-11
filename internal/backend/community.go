package backend

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// CommunitySummary is an entry of the communities list.
type CommunitySummary struct {
	JID        string
	Name       string
	GroupCount int // linked groups known locally
}

// CommunityGroup is a group linked to a community.
type CommunityGroup struct {
	JID            string
	Name           string
	IsAnnouncement bool // the community's default (announcement) sub-group
}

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

// summarizeCommunities derives the communities list from stored chats.
func summarizeCommunities(chats []model.Chat) []CommunitySummary {
	count := map[string]int{}
	for _, c := range chats {
		if c.ParentJID != "" {
			count[c.ParentJID]++
		}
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
		out = append(out, CommunitySummary{JID: c.ID, Name: name, GroupCount: count[c.ID]})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// communityGroup labels a linked group; an unnamed (or parent-named)
// announcement group is called "Announcements".
func communityGroup(jid, name, communityName string, announcement bool) CommunityGroup {
	if announcement && (name == "" || name == communityName) {
		name = announcementsGroupLabel
	}
	return CommunityGroup{JID: jid, Name: name, IsAnnouncement: announcement}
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
	list := summarizeCommunities(chats)
	if len(list) > 0 {
		return list, nil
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
	return summarizeCommunities(chats), nil
}

// CommunityDetails returns a community's info and linked groups, live from
// WhatsApp with the stored links as fallback.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) CommunityDetails(ctx context.Context, communityJID string) (CommunityDetails, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return CommunityDetails{}, opErr
	}
	defer done()
	jid, err := parseJID(communityJID)
	if err != nil || jid.Server != types.GroupServer {
		return CommunityDetails{}, fmt.Errorf("backend: %q is not a community JID", communityJID)
	}
	d := CommunityDetails{JID: jid.String(), Name: defaultCommunityName}
	if c, err := b.st().Chat(d.JID); err == nil && c.Name != "" {
		d.Name = c.Name
	}
	client, cerr := b.loggedIn()
	if cerr == nil {
		if info, err := client.GetGroupInfo(ctx, jid); err == nil && info != nil {
			if info.Name != "" {
				d.Name = validUTF8(info.Name)
			}
			d.Topic, d.MemberCount, d.CreatedAt = validUTF8(info.Topic), info.ParticipantCount, info.GroupCreated
		}
		if subs, err := client.GetSubGroups(ctx, jid); err == nil {
			for _, sg := range subs {
				if sg != nil {
					d.add(communityGroup(sg.JID.String(), validUTF8(sg.Name), d.Name, sg.IsDefaultSubGroup))
				}
			}
			if d.MemberCount == 0 {
				if members, err := client.GetLinkedGroupsParticipants(ctx, jid); err == nil {
					d.MemberCount = len(members)
				}
			}
			return d, nil
		}
	}
	chats, err := b.st().Chats()
	if err != nil {
		return d, err
	}
	for _, c := range chats {
		if c.ParentJID == d.JID {
			d.add(communityGroup(c.ID, c.Name, d.Name, c.IsDefaultSub))
		}
	}
	return d, nil
}
