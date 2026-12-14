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

// With no contact at all, the participant's DisplayName (an obfuscated
// phone number WhatsApp lists for anonymous members of announcement
// groups) is the member's number, never its name: it shows, sorts and
// matches as a number. Blank, over-long and already-known numbers are not
// replaced.
func TestMemberDisplayNameIsNumber(t *testing.T) {
	b, _ := newTestBackend(t)
	b.contacts = fakeContacts{"444@lid": {PushName: "  "}, "999@s.whatsapp.net": {FullName: "Nine Nine"},
		"777@lid": {PushName: "Seven"}}
	long := strings.Repeat("+1 ••• ", 20)
	gi := &types.GroupInfo{JID: jid(group), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true},
		GroupAnnounce: types.GroupAnnounce{IsAnnounce: true}, Participants: []types.GroupParticipant{
			lidParticipant("222@lid", "", " +1 ••• ••• ••34 "),
			lidParticipant("333@lid", "", "  \u200b"),
			lidParticipant("444@lid", "", "+9 \xff"), // blank LID contact name: the display number
			lidParticipant("555@lid", "", long),
			lidParticipant("111@lid", "999@s.whatsapp.net", "+9 ••• 99"), // PN contact: name and real number
			lidParticipant("777@lid", "", "+7 ••• 77"),                   // LID contact name, display number
			lidParticipant("666@lid", "", ""),
			lidParticipant("666@lid", "", "+6 ••• 66"), // a duplicate fills the number
		}}
	info := b.groupInfoFrom(gi)
	for j, want := range map[string][2]string{ // name, phone
		"222@lid":            {"", "+1 ••• ••• ••34"},
		"333@lid":            {"", ""},
		"444@lid":            {"", "+9 \ufffd"},
		"555@lid":            {"", ""},
		"999@s.whatsapp.net": {"Nine Nine", "+999"},
		"777@lid":            {"Seven", "+7 ••• 77"},
		"666@lid":            {"", "+6 ••• 66"},
	} {
		if m := memberByJID(t, info, j); m.Name != want[0] || m.Phone != want[1] {
			t.Errorf("%s: %.40q %.40q, want %q %q", j, m.Name, m.Phone, want[0], want[1])
		}
	}
	// Named members first; the display numbers never sort as names.
	if first := info.Members[0]; first.Name == "" {
		t.Fatalf("order %+v", info.Members)
	}
	for _, m := range info.Members[2:] {
		if m.Name != "" {
			t.Fatalf("an unnamed member sorted before a named one: %+v", info.Members)
		}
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
		"556@lid":            {PushName: "Five Lid"},
	}
	gi := &types.GroupInfo{JID: jid(group), Participants: []types.GroupParticipant{
		lidParticipant("111@lid", "999@s.whatsapp.net", "Masked"),
		{JID: jid("999@s.whatsapp.net"), IsAdmin: true},                                // the same person by PN: merged
		{JID: jid("555@s.whatsapp.net")},                                               // no name at all
		{JID: jid("555@s.whatsapp.net"), LID: jid("556@lid"), DisplayName: "+5 •• 55"}, // name under its LID
	}}
	info := b.groupInfoFrom(gi)
	if len(info.Members) != 2 {
		t.Fatalf("members %+v", info.Members)
	}
	if m := memberByJID(t, info, "999@s.whatsapp.net"); m.Name != "Nine Nine" || !m.IsAdmin {
		t.Fatalf("PN contact name: %+v", m)
	}
	if m := memberByJID(t, info, "555@s.whatsapp.net"); m.Name != "Five Lid" || m.Phone != "+555" {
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
