package view

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

const testSelf = "919876543210@s.whatsapp.net"

func memberJIDs(ms []model.Member) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.JID
	}
	return out
}

func TestSortMembers(t *testing.T) {
	in := []model.Member{
		{JID: "4@s.whatsapp.net", Name: "zoe"},
		{JID: "lid9@lid"},
		{JID: "3@s.whatsapp.net", Phone: "+3"},
		{JID: "2@s.whatsapp.net", Name: "Bob", IsAdmin: true},
		{JID: testSelf, Name: "Me", IsAdmin: true},
		{JID: "1@s.whatsapp.net", Name: "Owner", IsAdmin: true, IsSuperAdmin: true},
		{JID: "5@s.whatsapp.net", Name: "Ádám"},
		{JID: "6@s.whatsapp.net", Name: "alice"},
		{JID: "7@s.whatsapp.net", Name: "Alice"},
		{JID: "8@s.whatsapp.net", Name: "  "},
		{JID: "0@s.whatsapp.net", Phone: "+3"},
	}
	orig := slices.Clone(in)
	got := memberJIDs(SortMembers(in, testSelf))
	want := []string{testSelf, "1@s.whatsapp.net", "2@s.whatsapp.net",
		"6@s.whatsapp.net", "7@s.whatsapp.net", "4@s.whatsapp.net", "5@s.whatsapp.net",
		"8@s.whatsapp.net", "lid9@lid", "0@s.whatsapp.net", "3@s.whatsapp.net"}
	if !slices.Equal(got, want) {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}
	if !slices.Equal(in, orig) {
		t.Fatal("input mutated")
	}
	// No self JID: self ranks as the admin it is.
	got = memberJIDs(SortMembers(in, ""))
	if got[0] != "1@s.whatsapp.net" || got[1] != "2@s.whatsapp.net" || got[2] != testSelf {
		t.Fatalf("without self: %v", got)
	}
	if out := SortMembers(nil, testSelf); len(out) != 0 {
		t.Fatalf("nil: %v", out)
	}
	// 1024 members: stable, self first.
	big := make([]model.Member, 1024)
	for i := range big {
		big[i] = model.Member{JID: fmt.Sprintf("%d@s.whatsapp.net", 1000+i), Name: fmt.Sprintf("M%04d", 1023-i)}
	}
	big[700].JID = testSelf
	sorted := SortMembers(big, testSelf)
	if sorted[0].JID != testSelf || sorted[1].Name != "M0000" || sorted[1023].Name != "M1023" {
		t.Fatalf("big: %v %v %v", sorted[0], sorted[1], sorted[1023])
	}
}

func TestFilterMembers(t *testing.T) {
	ms := []model.Member{
		{JID: "905551234567@s.whatsapp.net", Name: "İlker Yılmaz", Phone: "+90 555 123 45 67"},
		{JID: "911@s.whatsapp.net", Name: "Rahul राहुल शर्मा"},
		{JID: "912@s.whatsapp.net", Name: "سارة أحمد"},
		{JID: "913@s.whatsapp.net", Name: "Party 🎉 Planner"},
		{JID: "914@s.whatsapp.net", Name: "Bill Ilk"},
		{JID: "915@s.whatsapp.net", Name: "Silke"},
		{JID: "4455@lid"},
		{JID: "916@s.whatsapp.net", Name: "Dana", Phone: "+1 (202) 555-0100"},
	}
	cases := []struct {
		q    string
		want []string
	}{
		{"", memberJIDs(ms)},
		{"   ", memberJIDs(ms)},
		{"ilk", []string{"905551234567@s.whatsapp.net", "914@s.whatsapp.net", "915@s.whatsapp.net"}},
		{"İLK", []string{"905551234567@s.whatsapp.net", "914@s.whatsapp.net", "915@s.whatsapp.net"}},
		{"yıl", []string{"905551234567@s.whatsapp.net"}},
		{"yil", []string{"905551234567@s.whatsapp.net"}},
		{"राहुल", []string{"911@s.whatsapp.net"}},
		{"शर्", []string{"911@s.whatsapp.net"}},
		{"أحمد", []string{"912@s.whatsapp.net"}},
		{"🎉", []string{"913@s.whatsapp.net"}},
		{"+90 555", []string{"905551234567@s.whatsapp.net"}},
		{"90555", []string{"905551234567@s.whatsapp.net"}},
		{"202-555", []string{"916@s.whatsapp.net"}},
		{"(202) 555", []string{"916@s.whatsapp.net"}},
		{"4455", []string{"4455@lid"}},
		{"+", nil},
		{"zzz", nil},
		{strings.Repeat("a", 10<<10), nil},
		{strings.Repeat("9", 10<<10), nil},
	}
	for _, c := range cases {
		got := memberJIDs(FilterMembers(ms, c.q))
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("FilterMembers(%.20q) = %v, want %v", c.q, got, c.want)
		}
	}
	// Copy, not the input.
	all := FilterMembers(ms, "")
	all[0].Name = "changed"
	if ms[0].Name == "changed" {
		t.Fatal("empty query returned the input slice")
	}
	if got := FilterMembers(nil, "a"); len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
	// Invalid UTF-8 never panics.
	_ = FilterMembers([]model.Member{{JID: "x@s.whatsapp.net", Name: "a\xffb"}}, "\xff")
}

func TestQueryDigits(t *testing.T) {
	for in, want := range map[string]string{"+90 555": "90555", "abc": "", "": "", "1a": "", "(1).2-3": "123", "+": ""} {
		if got := queryDigits(in); got != want {
			t.Errorf("queryDigits(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMemberLabels(t *testing.T) {
	cases := []struct {
		m                 model.Member
		title, sub, badge string
	}{
		{model.Member{JID: testSelf, Name: "Me", Phone: "+91 98765", IsAdmin: true}, "You", "", "Group admin"},
		{model.Member{JID: "1@s.whatsapp.net", Name: " Alice ", Phone: "+1 555"}, "Alice", "+1 555", ""},
		{model.Member{JID: "15551234@s.whatsapp.net", Name: "Bob"}, "Bob", "+15551234", ""},
		{model.Member{JID: "15551234@s.whatsapp.net", Phone: "+1 555 1234", IsSuperAdmin: true}, "+1 555 1234", "", "Group admin"},
		{model.Member{JID: "15551234@s.whatsapp.net"}, "+15551234", "", ""},
		{model.Member{JID: "777@lid"}, "Unknown", "", ""},
		{model.Member{JID: "777:3@lid"}, "Unknown", "", ""},
		{model.Member{JID: "777@lid", Name: "Lid Person"}, "Lid Person", "", ""},
		{model.Member{JID: "garbage"}, "garbage", "", ""},
		{model.Member{}, "", "", ""},
	}
	for _, c := range cases {
		if got := MemberTitle(c.m, testSelf); got != c.title {
			t.Errorf("MemberTitle(%+v) = %q, want %q", c.m, got, c.title)
		}
		if got := MemberSubtitle(c.m, testSelf); got != c.sub {
			t.Errorf("MemberSubtitle(%+v) = %q, want %q", c.m, got, c.sub)
		}
		if got := MemberBadge(c.m); got != c.badge {
			t.Errorf("MemberBadge(%+v) = %q, want %q", c.m, got, c.badge)
		}
	}
	// Without a known self JID self is an ordinary member.
	if got := MemberTitle(model.Member{JID: testSelf, Name: "Me"}, ""); got != "Me" {
		t.Errorf("no self: %q", got)
	}
	if got := MemberSubtitle(model.Member{JID: testSelf, Name: "Me"}, ""); got != "+919876543210" {
		t.Errorf("no self subtitle: %q", got)
	}
	long := strings.Repeat("Ω", 10<<10)
	if got := MemberTitle(model.Member{JID: "1@s.whatsapp.net", Name: long}, testSelf); got != long {
		t.Error("long name changed")
	}
}

func TestPreviewMembers(t *testing.T) {
	mk := func(n int) []model.Member {
		out := make([]model.Member, n)
		for i := range out {
			out[i].JID = fmt.Sprint(i)
		}
		return out
	}
	for _, c := range []struct{ n, shown, more int }{{0, 0, 0}, {1, 1, 0}, {6, 6, 0}, {7, 6, 1}, {10, 6, 4}, {14, 6, 8}, {1024, 6, 1018}} {
		shown, more := PreviewMembers(mk(c.n), false)
		if len(shown) != c.shown || more != c.more {
			t.Errorf("n=%d: %d shown, %d more; want %d, %d", c.n, len(shown), more, c.shown, c.more)
		}
		all, more := PreviewMembers(mk(c.n), true)
		if len(all) != c.n || more != 0 {
			t.Errorf("n=%d showAll: %d, %d", c.n, len(all), more)
		}
	}
	if shown, more := PreviewMembers(nil, false); shown != nil || more != 0 {
		t.Errorf("nil: %v %d", shown, more)
	}
}

func TestGroupLabels(t *testing.T) {
	for n, want := range map[int]string{0: "Group · 0 participants", 1: "Group · 1 participant", 14: "Group · 14 participants", -3: "Group · 0 participants"} {
		if got := ParticipantsLabel(n); got != want {
			t.Errorf("ParticipantsLabel(%d) = %q", n, got)
		}
	}
	for n, want := range map[int]string{0: "0 members", 1: "1 member", 1024: "1024 members", -1: "0 members"} {
		if got := MembersCountLabel(n); got != want {
			t.Errorf("MembersCountLabel(%d) = %q", n, got)
		}
	}
	at := time.Date(2026, 1, 2, 10, 4, 0, 0, time.UTC)
	cases := []struct {
		owner string
		at    time.Time
		want  string
	}{
		{"Alice", at, "Group created by Alice, on 2/1/2026 at " + hm(10, 4)},
		{"  ", at, "Group created on 2/1/2026 at " + hm(10, 4)},
		{"", at, "Group created on 2/1/2026 at " + hm(10, 4)},
		{"Alice", time.Time{}, ""},
		{"", time.Time{}, ""},
		{"Ayşe 🌸", time.Date(2025, 12, 31, 23, 59, 0, 0, time.UTC), "Group created by Ayşe 🌸, on 31/12/2025 at " + hm(23, 59)},
	}
	for _, c := range cases {
		if got := GroupCreatedLabel(c.owner, c.at); got != c.want {
			t.Errorf("GroupCreatedLabel(%q, %v) = %q, want %q", c.owner, c.at, got, c.want)
		}
	}
}

func TestCompareNames(t *testing.T) {
	names := []string{"dave", "Bob", "", "alice", "Çem", "Carol", "BOB2"}
	slices.SortFunc(names, CompareNames)
	if want := []string{"", "alice", "Bob", "BOB2", "Carol", "dave", "Çem"}; !slices.Equal(names, want) {
		t.Errorf("order %q, want %q", names, want)
	}
	if CompareNames("ANA", "ana") != 0 {
		t.Error("case makes a difference")
	}
}
