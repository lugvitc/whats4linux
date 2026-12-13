package backend

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// memberByJID returns the member jid of info (fails when missing).
func memberByJID(t *testing.T, info model.GroupInfo, j string) model.Member {
	t.Helper()
	for _, m := range info.Members {
		if m.JID == j {
			return m
		}
	}
	t.Fatalf("member %s missing from %+v", j, info.Members)
	return model.Member{}
}

func lidParticipant(lid, pn, display string) types.GroupParticipant {
	p := types.GroupParticipant{JID: jid(lid), LID: jid(lid), DisplayName: display}
	if pn != "" {
		p.PhoneNumber = jid(pn)
	}
	return p
}

// A member whose name is stored only under its LID (the contact store
// keeps both forms) is named from that LID contact, even when its phone
// number is known; a LID-only member too.
func TestMemberNameFromLIDContact(t *testing.T) {
	b, _ := newTestBackend(t) // LID 111 <-> PN 999
	b.contacts = fakeContacts{
		"111@lid": {PushName: "Lid Nine"},
		"222@lid": {BusinessName: "Lid Shop"},
		"333@lid": {FullName: "Book Three"},
	}
	gi := &types.GroupInfo{JID: jid(group), Participants: []types.GroupParticipant{
		lidParticipant("111@lid", "999@s.whatsapp.net", ""),   // PN known, PN contact unknown
		{JID: jid("999@s.whatsapp.net"), LID: jid("111@lid")}, // addressed by PN, name under the LID
		lidParticipant("222@lid", "", ""),                     // LID only, business name
		{JID: jid("333@lid")},                                 // LID only, no LID field
	}}
	info := b.groupInfoFrom(gi)
	if len(info.Members) != 3 {
		t.Fatalf("members %+v", info.Members)
	}
	if m := memberByJID(t, info, "999@s.whatsapp.net"); m.Name != "Lid Nine" || m.Phone != "+999" {
		t.Fatalf("PN member named from its LID contact: %+v", m)
	}
	if m := memberByJID(t, info, "222@lid"); m.Name != "Lid Shop" || m.Phone != "" {
		t.Fatalf("LID-only member: %+v", m)
	}
	if m := memberByJID(t, info, "333@lid"); m.Name != "Book Three" {
		t.Fatalf("LID JID member: %+v", m)
	}
}

// With no contact at all, the participant's DisplayName (what WhatsApp
// shows for members in announcement groups) names it; blank display
// names do not.
func TestMemberNameDisplayNameFallback(t *testing.T) {
	b, _ := newTestBackend(t)
	b.contacts = fakeContacts{"444@lid": {PushName: "  "}, "999@s.whatsapp.net": {FullName: "Nine Nine"}}
	long := strings.Repeat("Ann ", 500)
	gi := &types.GroupInfo{JID: jid(group), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true},
		GroupAnnounce: types.GroupAnnounce{IsAnnounce: true}, Participants: []types.GroupParticipant{
			lidParticipant("222@lid", "", "+1 ••• ••• ••34"),
			lidParticipant("333@lid", "", "  ​"),
			lidParticipant("444@lid", "", "Disp \xff"), // blank LID contact name: display name
			lidParticipant("555@lid", "", long),
			lidParticipant("111@lid", "999@s.whatsapp.net", "Masked"), // PN contact wins
		}}
	info := b.groupInfoFrom(gi)
	for j, want := range map[string]string{
		"222@lid":            "+1 ••• ••• ••34",
		"333@lid":            "",
		"444@lid":            "Disp �",
		"555@lid":            long,
		"999@s.whatsapp.net": "Nine Nine",
	} {
		if m := memberByJID(t, info, j); m.Name != want {
			t.Errorf("%s: name %.40q, want %.40q", j, m.Name, want)
		}
	}
	// Unnamed members sort last.
	if last := info.Members[len(info.Members)-1]; last.JID != "333@lid" {
		t.Fatalf("order %+v", info.Members)
	}
}

// When both the phone-number contact and the LID contact have a name, the
// phone-number contact's (the address book) is shown; a merged duplicate
// keeps it, and a duplicate fills a name the first entry lacked.
func TestMemberNamePrefersPNContact(t *testing.T) {
	b, _ := newTestBackend(t) // 999 is "Nine Nine"; LID 111
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine"},
		"111@lid":            {PushName: "Lid Nine", FullName: "Lid Book"},
		"555@s.whatsapp.net": {PushName: " "},
	}
	gi := &types.GroupInfo{JID: jid(group), Participants: []types.GroupParticipant{
		lidParticipant("111@lid", "999@s.whatsapp.net", "Masked"),
		{JID: jid("999@s.whatsapp.net"), IsAdmin: true}, // the same person by PN: merged
		{JID: jid("555@s.whatsapp.net")},                // no name at all
		{JID: jid("555@s.whatsapp.net"), DisplayName: "Five Display"},
	}}
	info := b.groupInfoFrom(gi)
	if len(info.Members) != 2 {
		t.Fatalf("members %+v", info.Members)
	}
	if m := memberByJID(t, info, "999@s.whatsapp.net"); m.Name != "Nine Nine" || !m.IsAdmin {
		t.Fatalf("PN contact name: %+v", m)
	}
	if m := memberByJID(t, info, "555@s.whatsapp.net"); m.Name != "Five Display" || m.Phone != "+555" {
		t.Fatalf("duplicate fills the name: %+v", m)
	}
}

// Self in a group is detected in either form and named like any member;
// a nil namer leaves names blank.
func TestMemberNameSelfAndNoNamer(t *testing.T) {
	b, _ := newPairedFake(t) // PN 777, LID 778
	b.contacts = fakeContacts{"778@lid": {PushName: "Me Lid"}}
	gi := &types.GroupInfo{JID: jid(group), Participants: []types.GroupParticipant{
		lidParticipant("778@lid", "777@s.whatsapp.net", ""),
	}}
	info := b.groupInfoFrom(gi)
	if !info.SelfIsMember || len(info.Members) != 1 || info.Members[0].Name != "Me Lid" {
		t.Fatalf("self %+v", info)
	}
	if got := toGroupInfo(gi, testSelf, lidCanon, nil); got.Members[0].Name != "" {
		t.Fatalf("nil namer %+v", got.Members)
	}
}
