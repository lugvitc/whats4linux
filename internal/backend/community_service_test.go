package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

func TestListCommunities(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	if list, err := b.ListCommunities(ctx); err != nil || len(list) != 0 {
		t.Fatalf("empty: %v %v", list, err)
	}
	b.storeGroup("p2@g.us", "Zeta 🌍", types.JID{}, true, false)
	b.storeGroup("p1@g.us", "alpha", types.JID{}, true, false)
	b.storeGroup("s1@g.us", "Chess", jid("p1@g.us"), false, false)
	b.storeGroup("s2@g.us", "", jid("p1@g.us"), false, true)
	list, err := b.ListCommunities(ctx)
	// The announcement group (s2) is not counted, as in WhatsApp.
	want := []model.Community{{JID: "p1@g.us", Name: "alpha", GroupCount: 1, AnnouncementJID: "s2@g.us"}, {JID: "p2@g.us", Name: "Zeta 🌍"}}
	if err != nil || len(list) != 2 || list[0] != want[0] || list[1] != want[1] {
		t.Fatalf("list %+v %v", list, err)
	}
	breakStore(t, b)
	if _, err := b.ListCommunities(ctx); err == nil {
		t.Fatal("broken store")
	}
	_ = b.Close()
	if _, err := b.ListCommunities(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestCommunityInfo(t *testing.T) {
	ctx := context.Background()
	b, fk := newPairedFake(t)
	created := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	fk.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.User == "a" { // the announcement group: every member is in it
			return &types.GroupInfo{JID: j, ParticipantCount: 42}, nil
		}
		// The parent's participants are only its admins (or just us).
		return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "Club"}, GroupTopic: types.GroupTopic{Topic: "Chess \xff"},
			GroupCreated: created, ParticipantCount: 1}, nil
	}
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{
			{JID: jid("a@g.us"), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}},
			nil,
			{JID: jid("b@g.us"), GroupName: types.GroupName{Name: "Openings"}},
		}, nil
	}
	d, err := b.CommunityInfo(ctx, "p@g.us")
	if err != nil {
		t.Fatal(err)
	}
	if d.JID != "p@g.us" || d.Name != "Club" || d.Topic != "Chess �" || !d.CreatedAt.Equal(created) || d.MemberCount != 42 {
		t.Fatalf("details %+v", d)
	}
	if d.Announcement == nil || *d.Announcement != (model.CommunityGroup{JID: "a@g.us", Name: "Announcements", IsAnnouncement: true}) {
		t.Fatalf("announcement %+v", d.Announcement)
	}
	if len(d.Groups) != 1 || d.Groups[0] != (model.CommunityGroup{JID: "b@g.us", Name: "Openings"}) {
		t.Fatalf("groups %+v", d.Groups)
	}
	// Offline: the stored links.
	b.storeGroup("p@g.us", "Stored", types.JID{}, true, false)
	b.storeGroup("c@g.us", "Linked", jid("p@g.us"), false, false)
	fk.dev.ID = nil
	d, err = b.CommunityInfo(ctx, "p@g.us")
	if err != nil || d.Name != "Stored" || d.Announcement != nil || len(d.Groups) != 1 || d.Groups[0].JID != "c@g.us" {
		t.Fatalf("offline %+v %v", d, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.CommunityInfo(cctx, "p@g.us"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	_ = b.Close()
	if _, err := b.CommunityInfo(ctx, "p@g.us"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestCommunityInfoInvalid(t *testing.T) {
	b, fk := newPairedFake(t)
	for _, s := range []string{"", "x@@", "@g.us", dm, "1@newsletter", "status@broadcast", "111@lid",
		strings.Repeat("1", 10<<10) + "@g.us"} {
		if _, err := b.CommunityInfo(context.Background(), s); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%.30q: %v", s, err)
		}
	}
	if fk.count("GetGroupInfo") != 0 {
		t.Fatal("network for invalid input")
	}
}

func TestToModelCommunityIndependent(t *testing.T) {
	in := CommunityDetails{JID: "p@g.us", Announcement: &CommunityGroup{JID: "a@g.us", Name: "A", IsAnnouncement: true},
		Groups: []CommunityGroup{{JID: "b@g.us", Name: "B"}}}
	out := toModelCommunity(in)
	in.Announcement.Name = "changed"
	in.Groups[0].Name = "changed"
	if out.Announcement.Name != "A" || out.Groups[0].Name != "B" {
		t.Fatalf("shares memory: %+v", out)
	}
	if empty := toModelCommunity(CommunityDetails{}); empty.Announcement != nil || empty.Groups != nil {
		t.Fatalf("empty %+v", empty)
	}
}
