package backend

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestParseContactText(t *testing.T) {
	sc := func(name, phone, jid string) model.SharedContact {
		return model.SharedContact{Name: name, Phone: phone, JID: jid}
	}
	cases := []struct {
		name string
		text string
		want model.ContactCard
	}{
		{"empty", "", model.ContactCard{}},
		{"blank", " \n\n \t", model.ContactCard{}},
		{"single", "Ravi\n+919845012345", model.ContactCard{DisplayName: "Ravi",
			Contacts: []model.SharedContact{sc("Ravi", "+919845012345", "919845012345@s.whatsapp.net")}}},
		{"formatted phone", "Taxi\n+91 22 5555 0199", model.ContactCard{DisplayName: "Taxi",
			Contacts: []model.SharedContact{sc("Taxi", "+91 22 5555 0199", "912255550199@s.whatsapp.net")}}},
		{"three cards", "Dr. Meera\n+91 98201 11111\nAirport (Taxi)\n022 5555-0199\nKenji\n+81 90 1234 5678",
			model.ContactCard{DisplayName: "Dr. Meera", Contacts: []model.SharedContact{
				sc("Dr. Meera", "+91 98201 11111", "919820111111@s.whatsapp.net"),
				sc("Airport (Taxi)", "022 5555-0199", "02255550199@s.whatsapp.net"),
				sc("Kenji", "+81 90 1234 5678", "819012345678@s.whatsapp.net")}}},
		{"card without phone", "No Number\nWith\n+12345", model.ContactCard{DisplayName: "No Number",
			Contacts: []model.SharedContact{sc("No Number", "", ""), sc("With", "+12345", "12345@s.whatsapp.net")}}},
		{"phone-only line", "+44 7700 900123", model.ContactCard{DisplayName: "+44 7700 900123",
			Contacts: []model.SharedContact{sc("+44 7700 900123", "+44 7700 900123", "447700900123@s.whatsapp.net")}}},
		{"phone as name then phone", "+12345\n+12345", model.ContactCard{DisplayName: "+12345",
			Contacts: []model.SharedContact{sc("+12345", "+12345", "12345@s.whatsapp.net")}}},
		{"blank lines", "\n  Ana  \n\n +5511987654321 \n\n", model.ContactCard{DisplayName: "Ana",
			Contacts: []model.SharedContact{sc("Ana", "+5511987654321", "5511987654321@s.whatsapp.net")}}},
		{"short phone no JID", "Short\n+1234", model.ContactCard{DisplayName: "Short",
			Contacts: []model.SharedContact{sc("Short", "+1234", "")}}},
		{"long phone no JID", "Long\n+1234567890123456", model.ContactCard{DisplayName: "Long",
			Contacts: []model.SharedContact{sc("Long", "+1234567890123456", "")}}},
		{"too short to be a phone", "Name\n123", model.ContactCard{DisplayName: "Name",
			Contacts: []model.SharedContact{sc("Name", "", ""), sc("123", "", "")}}},
		{"unicode", "जय 🙂\n+91 98000 60218\nسارة", model.ContactCard{DisplayName: "जय 🙂",
			Contacts: []model.SharedContact{sc("जय 🙂", "+91 98000 60218", "919800060218@s.whatsapp.net"), sc("سارة", "", "")}}},
		{"crlf", "Ana\r\n+5511987654321\r\n", model.ContactCard{DisplayName: "Ana",
			Contacts: []model.SharedContact{sc("Ana", "+5511987654321", "5511987654321@s.whatsapp.net")}}},
	}
	for _, c := range cases {
		if got := parseContactText(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestParseContactTextHuge(t *testing.T) {
	var sb strings.Builder
	n := 0
	for sb.Len() < 64<<10 {
		fmt.Fprintf(&sb, "Contact %d\n+1 555 %07d\n", n, n)
		n++
	}
	start := time.Now()
	card := parseContactText(sb.String())
	// Capped at contactMaxCards (TestParseContactTextCap).
	if n <= contactMaxCards || len(card.Contacts) != contactMaxCards || card.DisplayName != "Contact 0" ||
		card.Contacts[contactMaxCards-1].Phone == "" {
		t.Fatalf("%d contacts of %d, want %d", len(card.Contacts), n, contactMaxCards)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("64 KiB took %v", d)
	}
	// One 64 KiB line without newlines.
	if c := parseContactText(strings.Repeat("x", 64<<10)); len(c.Contacts) != 1 || len(c.DisplayName) != 64<<10 {
		t.Fatal("long line")
	}
}

func TestParseContactTextMatchesConvert(t *testing.T) {
	// What conversion stores for a sent card parses back to the card.
	name := "Ravi; (Driver)"
	msg := &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String(name),
		Vcard: proto.String(buildVCard(name, "919845012345"))}}
	c := convert(msgEvent(group, dm, "C1", false, t0, msg).Info, msg, testCanon)
	if c.msg.Kind != model.KindContact {
		t.Fatalf("kind %v", c.msg.Kind)
	}
	card := parseContactText(c.msg.Text)
	want := model.ContactCard{DisplayName: name, Contacts: []model.SharedContact{{Name: name, Phone: "+919845012345", JID: "919845012345@s.whatsapp.net"}}}
	if !reflect.DeepEqual(card, want) {
		t.Fatalf("%q -> %+v", c.msg.Text, card)
	}
	// An array of cards.
	arr := &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{DisplayName: proto.String("2 contacts"),
		Contacts: []*waE2E.ContactMessage{
			{DisplayName: proto.String("A"), Vcard: proto.String(buildVCard("A", "11111"))},
			{DisplayName: proto.String("B"), Vcard: proto.String("BEGIN:VCARD\nFN:B\nEND:VCARD")},
		}}}
	c = convert(msgEvent(group, dm, "C2", false, t0, arr).Info, arr, testCanon)
	card = parseContactText(c.msg.Text)
	if len(card.Contacts) != 2 || card.Contacts[0].Phone != "+11111" || card.Contacts[1].Name != "B" || card.Contacts[1].Phone != "" {
		t.Fatalf("array %q -> %+v", c.msg.Text, card)
	}
}

func TestEnrichContacts(t *testing.T) {
	kept := &model.ContactCard{DisplayName: "kept"}
	msgs := []model.Message{
		{ID: "1", Kind: model.KindContact, Text: "Ravi\n+919845012345"},
		{ID: "2", Kind: model.KindText, Text: "Ravi\n+919845012345"},
		{ID: "3", Kind: model.KindContact, Text: "x", Contact: kept},
		{ID: "4", Kind: model.KindContact, Text: ""},
	}
	enrichContacts(nil, group, msgs)
	if msgs[0].Contact == nil || msgs[0].Contact.DisplayName != "Ravi" || msgs[0].Contact.Contacts[0].JID != "919845012345@s.whatsapp.net" {
		t.Fatalf("card %+v", msgs[0].Contact)
	}
	if msgs[1].Contact != nil || msgs[2].Contact != kept || msgs[3].Contact != nil {
		t.Fatalf("untouched messages changed %+v", msgs)
	}
	enrichContacts(nil, group, nil)

	// Through FetchMessages on a stored received card.
	b, _, _ := m6pTestPaired(t)
	msg := &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Neha"),
		Vcard: proto.String(buildVCard("Neha", "919800060001"))}}
	b.handleEvent(msgEvent(group, dm, "CARD1", false, t0, msg))
	page, err := b.FetchMessages(t.Context(), group, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got *model.ContactCard
	for _, m := range page {
		if m.ID == "CARD1" {
			got = m.Contact
		}
	}
	if got == nil || got.Contacts[0].Phone != "+919800060001" {
		t.Fatalf("fetched card %+v in %+v", got, page)
	}
}
