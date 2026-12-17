package gtkui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func communityNames(cs []model.Community) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

func TestFilterCommunities(t *testing.T) {
	cs := []model.Community{
		{JID: "1@g.us", Name: "Green Valley Residents", GroupCount: 4},
		{JID: "2@g.us", Name: "İstanbul Gophers"},
		{JID: "3@g.us", Name: "Straße Club"},
		{JID: "4@g.us", Name: "हिन्दी समुदाय"},
		{JID: "5@g.us", Name: "Emoji 🌱 Garden"},
		{JID: "6@g.us", Name: ""},
	}
	orig := slices.Clone(cs)
	cases := []struct {
		q    string
		want []string
	}{
		{"", communityNames(cs)},
		{"   ", communityNames(cs)},
		{"green", []string{"Green Valley Residents"}},
		{"  VALLEY ", []string{"Green Valley Residents"}},
		{"istanbul", []string{"İstanbul Gophers"}},
		{"ıstanbul", []string{"İstanbul Gophers"}},
		{"strasse", []string{"Straße Club"}},
		{"समुदाय", []string{"हिन्दी समुदाय"}},
		{"🌱", []string{"Emoji 🌱 Garden"}},
		{"e", []string{"Green Valley Residents", "İstanbul Gophers", "Straße Club", "Emoji 🌱 Garden"}},
		{"zzz", []string{}},
		{strings.Repeat("x", 10<<10), []string{}},
		{"\xff\xfe", []string{}},
	}
	for _, tc := range cases {
		got := filterCommunities(cs, tc.q)
		if got == nil {
			t.Fatalf("%q: nil result", tc.q)
		}
		if !slices.Equal(communityNames(got), tc.want) {
			t.Errorf("filter %q = %q, want %q", tc.q, communityNames(got), tc.want)
		}
	}
	if !slices.Equal(cs, orig) {
		t.Fatal("input mutated")
	}
	if got := filterCommunities(nil, "x"); got == nil || len(got) != 0 {
		t.Fatalf("nil input: %v", got)
	}
	if got := filterCommunities(nil, ""); got == nil || len(got) != 0 {
		t.Fatalf("nil input, empty query: %v", got)
	}
	// The result does not alias the input.
	got := filterCommunities(cs, "")
	got[0].Name = "changed"
	if cs[0].Name != "Green Valley Residents" {
		t.Fatal("result aliases the input")
	}
}

func TestCommunityLabels(t *testing.T) {
	sub := []struct {
		n    int
		want string
	}{{0, "Community"}, {-3, "Community"}, {1, "1 group"}, {3, "3 groups"}, {1200, "1200 groups"}}
	for _, tc := range sub {
		if got := communitySubtitle(model.Community{GroupCount: tc.n}); got != tc.want {
			t.Errorf("communitySubtitle(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
	members := []struct {
		n    int
		want string
	}{
		{-1, ""}, {0, ""}, {1, "1 member"}, {2, "2 members"}, {999, "999 members"},
		{1000, "1,000 members"}, {1234, "1,234 members"}, {123456, "123,456 members"},
		{1234567, "1,234,567 members"},
	}
	for _, tc := range members {
		if got := communityMembersLabel(tc.n); got != tc.want {
			t.Errorf("communityMembersLabel(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
	hero := []struct {
		d    model.CommunityDetails
		want string
	}{
		{model.CommunityDetails{Topic: "Official community", MemberCount: 5}, "Official community"},
		{model.CommunityDetails{Topic: "  line one\nline two  "}, "line one\nline two"},
		{model.CommunityDetails{Topic: "   ", MemberCount: 1234}, "Community · 1,234 members"},
		{model.CommunityDetails{MemberCount: 1}, "Community · 1 member"},
		{model.CommunityDetails{}, "Community · Groups"},
		{model.CommunityDetails{MemberCount: -5}, "Community · Groups"},
	}
	for _, tc := range hero {
		if got := communityHeroSubtitle(tc.d); got != tc.want {
			t.Errorf("communityHeroSubtitle(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
	headers := []struct {
		n    int
		want string
	}{{-1, "Groups"}, {0, "Groups"}, {1, "Groups · 1"}, {3, "Groups · 3"}}
	for _, tc := range headers {
		if got := communityGroupsHeader(tc.n); got != tc.want {
			t.Errorf("communityGroupsHeader(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestCommunityEmptyText(t *testing.T) {
	ann := &model.CommunityGroup{JID: "a@g.us", IsAnnouncement: true}
	g := []model.CommunityGroup{{JID: "g@g.us", Name: "G"}}
	cases := []struct {
		d    model.CommunityDetails
		want string
	}{
		{model.CommunityDetails{}, "No groups in this community yet."},
		{model.CommunityDetails{Groups: []model.CommunityGroup{}}, "No groups in this community yet."},
		{model.CommunityDetails{Announcement: ann}, "No other groups linked."},
		{model.CommunityDetails{Groups: g}, ""},
		{model.CommunityDetails{Announcement: ann, Groups: g}, ""},
	}
	for _, tc := range cases {
		if got := communityEmptyText(tc.d); got != tc.want {
			t.Errorf("communityEmptyText(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestCommunityGroupTitleAndChat(t *testing.T) {
	cases := []struct {
		g    model.CommunityGroup
		want string
	}{
		{model.CommunityGroup{Name: "Parents"}, "Parents"},
		{model.CommunityGroup{Name: "  Parents  "}, "Parents"},
		{model.CommunityGroup{Name: "  "}, "Group"},
		{model.CommunityGroup{}, "Group"},
		{model.CommunityGroup{IsAnnouncement: true}, "Announcements"},
		{model.CommunityGroup{Name: "News", IsAnnouncement: true}, "News"},
	}
	for _, tc := range cases {
		if got := communityGroupTitle(tc.g); got != tc.want {
			t.Errorf("communityGroupTitle(%+v) = %q, want %q", tc.g, got, tc.want)
		}
	}
	c := communityGroupChat("p@g.us", model.CommunityGroup{JID: "a@g.us", Name: " Ann ", IsAnnouncement: true})
	want := model.Chat{ID: "a@g.us", Name: "Ann", Kind: model.ChatGroup, ParentJID: "p@g.us", IsDefaultSub: true}
	if c.ID != want.ID || c.Name != want.Name || c.Kind != want.Kind || c.ParentJID != want.ParentJID || c.IsDefaultSub != want.IsDefaultSub {
		t.Fatalf("communityGroupChat = %+v", c)
	}
	if c := communityGroupChat("p@g.us", model.CommunityGroup{JID: "g@g.us"}); c.Name != "" || c.IsDefaultSub {
		t.Fatalf("unnamed group chat = %+v", c)
	}
}

func TestGroupThousands(t *testing.T) {
	cases := map[int]string{
		0: "0", 7: "7", 12: "12", 999: "999", 1000: "1,000", 12345: "12,345", 123456: "123,456",
		1234567: "1,234,567", -1: "-1", -999: "-999", -1000: "-1,000", -1234567: "-1,234,567",
		9223372036854775807:  "9,223,372,036,854,775,807",
		-9223372036854775808: "-9,223,372,036,854,775,808",
	}
	for n, want := range cases {
		if got := groupThousands(n); got != want {
			t.Errorf("groupThousands(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestCommunityJoinedSplitAndLabels(t *testing.T) {
	gs := []model.CommunityGroup{{JID: "a", IsJoined: true}, {JID: "b"}, {JID: "c", IsJoined: true}, {JID: "d"}}
	joined, open := splitCommunityGroups(gs)
	if len(joined) != 2 || joined[0].JID != "a" || joined[1].JID != "c" || len(open) != 2 || open[0].JID != "b" || open[1].JID != "d" {
		t.Fatalf("split %+v / %+v", joined, open)
	}
	if j, o := splitCommunityGroups(nil); j != nil || o != nil {
		t.Fatalf("nil split %v %v", j, o)
	}
	if got := communityJoinedHeader(3); got != "Groups you're in · 3" {
		t.Errorf("joined header %q", got)
	}
	if got := communityJoinableHeader(1); got != "Groups you can join · 1" {
		t.Errorf("joinable header %q", got)
	}
	subs := []struct {
		g    model.CommunityGroup
		ann  bool
		want string
	}{
		{model.CommunityGroup{IsJoined: true}, false, "Joined group"},
		{model.CommunityGroup{IsJoined: true}, true, "Only admins can send messages"},
		{model.CommunityGroup{}, false, "Not joined"},
		{model.CommunityGroup{IsAnnouncement: true}, true, "Not joined"},
	}
	for _, tc := range subs {
		if got := communityGroupSubtitle(tc.g, tc.ann); got != tc.want {
			t.Errorf("communityGroupSubtitle(%+v, %v) = %q, want %q", tc.g, tc.ann, got, tc.want)
		}
	}
}

func TestCommunityRowA11yDescription(t *testing.T) {
	cases := []struct {
		g          model.CommunityGroup
		ann        bool
		name, desc string
	}{
		{model.CommunityGroup{Name: "Parents", IsJoined: true}, false, "Parents", "Joined group. Opens the chat."},
		{model.CommunityGroup{IsJoined: true, IsAnnouncement: true}, true, "Announcements", "Announcement group. Only admins can send messages."},
		{model.CommunityGroup{Name: "Fitness"}, false, "Fitness", "Not joined. Join this group in WhatsApp on your phone to open it here."},
		{model.CommunityGroup{}, true, "Group", "Not joined. Join this group in WhatsApp on your phone to open it here."},
	}
	for _, tc := range cases {
		name, desc := communityGroupA11y(tc.g, tc.ann)
		if name != tc.name || desc != tc.desc {
			t.Errorf("communityGroupA11y(%+v, %v) = %q, %q", tc.g, tc.ann, name, desc)
		}
	}
}

func TestRecentCommunities(t *testing.T) {
	chats := []model.Chat{
		{Kind: model.ChatGroup, ID: "old", ParentJID: "p", LastAt: time.Unix(1, 0), Pinned: true},
		{Kind: model.ChatGroup, ID: "ann", ParentJID: "p", IsDefaultSub: true, LastAt: time.Unix(4, 0)},
		{Kind: model.ChatGroup, ID: "other", ParentJID: "q", LastAt: time.Unix(6, 0)},
		{Kind: model.ChatGroup, ID: "regular", ParentJID: "p", LastAt: time.Unix(2, 0)},
		{Kind: model.ChatGroup, ID: "archived", ParentJID: "p", Archived: true, LastAt: time.Unix(3, 0)},
	}
	got := recentCommunities(chats)["p"]
	if got.announcement != "ann" || len(got.groups) != 2 || got.groups[0].ID != "archived" || got.groups[1].ID != "regular" || got.latest.Unix() != 4 {
		t.Fatalf("incorrect previews %+v", got)
	}
}
