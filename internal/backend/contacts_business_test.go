package backend

import (
	"context"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestContactPushName(t *testing.T) {
	long := strings.Repeat("Shop ", 2000)
	for _, c := range []struct {
		in   types.ContactInfo
		want string
	}{
		{types.ContactInfo{PushName: "p", BusinessName: "b"}, "p"},
		{types.ContactInfo{BusinessName: "b"}, "b"},
		{types.ContactInfo{PushName: "  \t", BusinessName: "b"}, "b"}, // blank push name
		{types.ContactInfo{PushName: " ", BusinessName: " \n"}, ""},
		{types.ContactInfo{PushName: "\u2800", BusinessName: "b"}, "b"}, // blank Braille pattern
		{types.ContactInfo{}, ""},
		{types.ContactInfo{FullName: "F"}, ""}, // address book names are not push names
		{types.ContactInfo{BusinessName: "bad \xff"}, "bad �"},
		{types.ContactInfo{BusinessName: long}, long}, // kept whole; the UI ellipsizes
	} {
		if got := contactPushName(c.in); got != c.want {
			t.Errorf("contactPushName(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Blank (whitespace-only) names are skipped like empty ones.
func TestContactNameSkipsBlank(t *testing.T) {
	for _, c := range []struct {
		in   types.ContactInfo
		want string
	}{
		{types.ContactInfo{FullName: "  ", FirstName: "a"}, "a"},
		{types.ContactInfo{FullName: "\t", FirstName: " ", PushName: "p"}, "p"},
		{types.ContactInfo{PushName: " ", BusinessName: "b"}, "b"},
		{types.ContactInfo{FullName: " ", BusinessName: " "}, ""},
		{types.ContactInfo{FullName: "\u200b\u3164", PushName: "p"}, "p"}, // invisible characters
	} {
		if got := contactName(c.in); got != c.want {
			t.Errorf("contactName(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A contact known only by its business name shows that name: as push
// name in Contact and the contact list, and through ContactName (mentions,
// typing members) and DisplayName.
func TestContactForBusinessOnly(t *testing.T) {
	b, fk := newPairedFake(t)
	store := fakeContacts{
		"444@s.whatsapp.net": {BusinessName: "Acme Ltd"},
		"555@s.whatsapp.net": {PushName: "Five", BusinessName: "Five Co"},
		"666@s.whatsapp.net": {PushName: "   ", BusinessName: "Six Co"},
		"333@s.whatsapp.net": {PushName: " "},
		"777@s.whatsapp.net": {BusinessName: "Me Co"}, // ourselves
	}
	b.contacts = store
	ctx := context.Background()
	for jid, want := range map[string]string{
		"444@s.whatsapp.net": "Acme Ltd",
		"555@s.whatsapp.net": "Five",
		"666@s.whatsapp.net": "Six Co",
		"333@s.whatsapp.net": "",
	} {
		c, err := b.Contact(ctx, jid)
		if err != nil || c.PushName != want {
			t.Errorf("Contact(%s) push %q, %v; want %q", jid, c.PushName, err, want)
		}
		if want != "" && c.DisplayName() != want {
			t.Errorf("Contact(%s) display %q", jid, c.DisplayName())
		}
	}
	if c, _ := b.Contact(ctx, "444@s.whatsapp.net"); !c.IsBusiness {
		t.Error("business flag lost")
	}
	if c, _ := b.Contact(ctx, "333@s.whatsapp.net"); c.DisplayName() != c.Phone {
		t.Errorf("blank name: display %q, want the number", c.DisplayName())
	}
	// Ourselves: the stored push name, else the device's, else the business name.
	fk.dev.PushName = "Device Me"
	if c, _ := b.Contact(ctx, ""); c.PushName != "Device Me" {
		t.Errorf("self %q, want the device push name", c.PushName)
	}
	fk.dev.PushName = " "
	if c, _ := b.Contact(ctx, ""); c.PushName != "Me Co" {
		t.Errorf("self without a push name %q", c.PushName)
	}
	store["777@s.whatsapp.net"] = types.ContactInfo{PushName: "Stored Me", BusinessName: "Me Co"}
	fk.dev.PushName = "Device Me"
	if c, _ := b.Contact(ctx, ""); c.PushName != "Stored Me" {
		t.Errorf("self stored %q", c.PushName)
	}

	list, err := b.Contacts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range list {
		got[c.JID] = c.PushName
	}
	if got["444@s.whatsapp.net"] != "Acme Ltd" || got["555@s.whatsapp.net"] != "Five" || got["666@s.whatsapp.net"] != "Six Co" ||
		got["333@s.whatsapp.net"] != "" {
		t.Fatalf("contact list push names %v", got)
	}
	// Sorted by the shown name: the bare number, "Acme Ltd", "Five", "Six Co", "Stored Me".
	var order []string
	for _, c := range list {
		order = append(order, c.JID[:3])
	}
	if strings.Join(order, ",") != "333,444,555,666,777" {
		t.Fatalf("order %v", order)
	}
}

func TestContactNameBusinessOnly(t *testing.T) {
	b, _ := newTestBackend(t)
	b.contacts = fakeContacts{
		"444@s.whatsapp.net": {BusinessName: "Acme Ltd"},
		"555@s.whatsapp.net": {FullName: " ", FirstName: "Fi", BusinessName: "Five Co"},
		"666@s.whatsapp.net": {FullName: "Six", BusinessName: "Six Co"},
		"333@s.whatsapp.net": {PushName: "\t"},
		"999@s.whatsapp.net": {BusinessName: "Nine Co"}, // LID 111 maps here
	}
	ctx := context.Background()
	for jid, want := range map[string]string{
		"444@s.whatsapp.net": "Acme Ltd",
		"555@s.whatsapp.net": "Fi",
		"666@s.whatsapp.net": "Six",
		"333@s.whatsapp.net": "",
		"111@lid":            "Nine Co",
	} {
		if got, err := b.ContactName(ctx, jid); err != nil || got != want {
			t.Errorf("ContactName(%s) = %q, %v; want %q", jid, got, err, want)
		}
	}
}
