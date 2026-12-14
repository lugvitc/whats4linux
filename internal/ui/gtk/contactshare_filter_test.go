package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func csTestNames(cs []model.Contact) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.DisplayName()
	}
	return out
}

func TestFilterShareContacts(t *testing.T) {
	cs := []model.Contact{
		{JID: "905551112233@s.whatsapp.net", Phone: "+90 555 111 22 33", FullName: "İsmail Yıldız"},
		{JID: "4915112345678@s.whatsapp.net", Phone: "+49 151 12345678", FullName: "Straße Müller"},
		{JID: "919800060201@s.whatsapp.net", Phone: "+91 98000 60201", FullName: "फ़ातिमा शेख़"},
		{JID: "971500000001@s.whatsapp.net", Phone: "+971 50 000 0001", FullName: "جمال الدين"},
		{JID: "919800060202@s.whatsapp.net", Phone: "+91 98000 60202", FullName: "Dad \U0001F468"},
		{JID: "919800060203@s.whatsapp.net", Phone: "", PushName: "Lina"},
		{JID: "12345@s.whatsapp.net"}, // no name: shown by its JID user
		{JID: "kelvin@s.whatsapp.net", FullName: "KELVIN"},
	}
	orig := slices.Clone(cs)
	cases := []struct {
		query string
		want  []string
	}{
		{"", csTestNames(cs)},
		{"   ", csTestNames(cs)},
		{"ismail", []string{"İsmail Yıldız"}},
		{"İSMAİL", []string{"İsmail Yıldız"}},
		{"yildiz", []string{"İsmail Yıldız"}},
		{"YILDIZ", []string{"İsmail Yıldız"}},
		{"strasse", []string{"Straße Müller"}},
		{"STRAẞE", []string{"Straße Müller"}},
		{"müller", []string{"Straße Müller"}},
		{"MÜLLER", []string{"Straße Müller"}},
		{"फ़ातिमा", []string{"फ़ातिमा शेख़"}},
		{"الدين", []string{"جمال الدين"}},
		{"\U0001F468", []string{"Dad \U0001F468"}},
		{"lina", []string{"Lina"}},
		{"kelvin", []string{"KELVIN"}},
		{"Kelvin", []string{"KELVIN"}}, // Kelvin sign folds to k
		{"zzz", []string{}},
		// Digit queries match numbers with formatting ignored.
		{"+91 98000-602", []string{"फ़ातिमा शेख़", "Dad \U0001F468", "Lina"}},
		{"(49) 151", []string{"Straße Müller"}},
		{"12345", []string{"Straße Müller", "12345"}},
		{"555 111", []string{"İsmail Yıldız"}},
		{"+", csTestNames(nil)},
		{"9a", []string{}},
	}
	for _, c := range cases {
		got := csTestNames(filterShareContacts(cs, c.query))
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.query, got, c.want)
		}
	}
	if !slices.Equal(cs, orig) {
		t.Fatal("input mutated")
	}
	all := filterShareContacts(cs, "")
	all[0].FullName = "changed"
	if cs[0].FullName == "changed" {
		t.Fatal("blank query returned the input slice")
	}
	if got := filterShareContacts(nil, "a"); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestFilterShareContactsLarge(t *testing.T) {
	cs := make([]model.Contact, 10000)
	for i := range cs {
		cs[i] = model.Contact{JID: fmt.Sprintf("9198%08d@s.whatsapp.net", i), Phone: fmt.Sprintf("+91 98%08d", i),
			FullName: fmt.Sprintf("Contact Ñame %d विवेक", i)}
	}
	start := time.Now()
	got := filterShareContacts(cs, "ñAME 99")
	if d := time.Since(start); d > csTestSlowdown*200*time.Millisecond { // generous for machine load; still catches a quadratic filter
		t.Fatalf("filter took %v", d)
	}
	if len(got) != 111 { // 99, 990..999, 9900..9999
		t.Fatalf("%d matches", len(got))
	}
	start = time.Now()
	filterShareContacts(cs, "98 0000 12")
	if d := time.Since(start); d > csTestSlowdown*200*time.Millisecond { // generous for machine load; still catches a quadratic filter
		t.Fatalf("digit filter took %v", d)
	}
}

func TestContactCardTitle(t *testing.T) {
	sc := func(name, phone string) model.SharedContact { return model.SharedContact{Name: name, Phone: phone} }
	cases := []struct {
		card model.ContactCard
		want string
	}{
		{model.ContactCard{}, "Contact"},
		{model.ContactCard{DisplayName: "Ravi", Contacts: []model.SharedContact{sc("Ravi (Driver)", "+91")}}, "Ravi (Driver)"},
		{model.ContactCard{DisplayName: "Ravi", Contacts: []model.SharedContact{sc(" ", "+91")}}, "Ravi"},
		{model.ContactCard{Contacts: []model.SharedContact{sc("", "+91 1")}}, "+91 1"},
		{model.ContactCard{Contacts: []model.SharedContact{sc("", "")}}, "Contact"},
		{model.ContactCard{DisplayName: "2 contacts", Contacts: []model.SharedContact{sc("Meera", ""), sc("Taxi", "")}}, "Meera and 1 other contact"},
		{model.ContactCard{DisplayName: "3 contacts", Contacts: []model.SharedContact{sc("", "+1"), sc("b", ""), sc("c", "")}}, "+1 and 2 other contacts"},
	}
	for _, c := range cases {
		if got := contactCardTitle(c.card); got != c.want {
			t.Errorf("%+v: %q, want %q", c.card, got, c.want)
		}
	}
}

func TestContactCardNumber(t *testing.T) {
	cases := []struct {
		sc   model.SharedContact
		want string
	}{
		{model.SharedContact{Phone: "+91 98450 12345"}, "+919845012345"},
		{model.SharedContact{JID: "819012345678@s.whatsapp.net"}, "+819012345678"},
		{model.SharedContact{Phone: "n/a", JID: "1@lid"}, ""},
		{model.SharedContact{}, ""},
		{model.SharedContact{Phone: "٠١٢"}, ""},                                  // non-ASCII digits are not a number
		{model.SharedContact{Phone: "+123 456 789 012 345"}, "+123456789012345"}, // 15 digits
		{model.SharedContact{Phone: "+123 456 789 012 3456"}, ""},                // 16: not a phone number
		{model.SharedContact{JID: "1234567890123456@s.whatsapp.net"}, ""},        // 16 from the JID
	}
	for _, c := range cases {
		if got := contactCardNumber(c.sc); got != c.want {
			t.Errorf("%+v: %q", c.sc, got)
		}
	}
}

func TestContactShareError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", model.ErrInvalid), "This contact has no phone number"},
		{fmt.Errorf("backend: not ready: %w", model.ErrOffline), "You're offline"},
		{fmt.Errorf("x: %w", context.DeadlineExceeded), "You're offline"},
		{errors.New("websocket not connected"), "Couldn't share the contact"},
		{fake.ErrClosed, "Couldn't share the contact"},
		{errors.New("boom"), "Couldn't share the contact"},
	}
	for _, c := range cases {
		if got := contactShareError(c.err); got != c.want {
			t.Errorf("%v: %q", c.err, got)
		}
	}
	if isOffline(nil) {
		t.Fatal("nil offline")
	}
}

func TestContactShareRegistrations(t *testing.T) {
	isolateExtensions(t)
	registerContactShareExtensions()
	r := extensions
	if len(r.bubbleParts) != 1 || r.bubbleParts[0].ID != "contact-card" || r.bubbleParts[0].Caption != CaptionHidden ||
		!slices.Equal(r.bubbleParts[0].Kinds, []model.MessageKind{model.KindContact}) {
		t.Fatalf("bubble part %+v", r.bubbleParts)
	}
	if len(r.attachItems) != 1 || r.attachItems[0].ID != "contact" || r.attachItems[0].Order != 40 {
		t.Fatalf("attach %+v", r.attachItems)
	}
	if r.shots["contact-share"] == nil {
		t.Fatal("screenshot action missing")
	}
	h := (&Context{Backend: &stubBackend{}}).Host()
	if contactShareAttachVisible(h, "x@g.us") {
		t.Fatal("visible without ContactShare")
	}
	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	fh := (&Context{Backend: fb}).Host()
	if !contactShareAttachVisible(fh, "x@g.us") || !contactShareAttachVisible(fh, "1@s.whatsapp.net") {
		t.Fatal("hidden with ContactShare")
	}
	if contactShareAttachVisible(fh, "1@newsletter") || contactShareAttachVisible(fh, "status@broadcast") {
		t.Fatal("shown for a channel or broadcast list")
	}
	for _, d := range []string{iconContactAttach, iconContactCopy.d} {
		if _, err := parseSVGPath(d); err != nil {
			t.Fatal(err)
		}
	}
	if contactShareShotGroupID != fake.M6GroupID {
		t.Fatal("screenshot fixture ID out of date")
	}
	contactShareReset(h, model.Event{Type: model.EventLoggedOut}) // no dialog: no-op
}
