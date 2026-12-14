package backend

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

func TestShareableContacts(t *testing.T) {
	b, _, _ := m6pTestPaired(t)
	b.contacts = fakeContacts{
		"12025550101@s.whatsapp.net":   {FullName: "bob"},
		"12025550102@s.whatsapp.net":   {FullName: "Alice"},
		"12025550103@s.whatsapp.net":   {FullName: "ALICE"},
		"12025550104@s.whatsapp.net":   {FullName: "जय"},       // Devanagari
		"12025550105@s.whatsapp.net":   {FullName: "سارة"},     // Arabic
		"12025550106@s.whatsapp.net":   {FullName: "🙂 Smiley"}, // emoji
		"12025550107@s.whatsapp.net":   {},                     // no name: shown by phone
		"12025550108@s.whatsapp.net":   {FirstName: "Firsty"},
		"12025550109@s.whatsapp.net":   {PushName: "Pushy", BusinessName: "Shop"},
		"12025550109:4@s.whatsapp.net": {FullName: "Device Copy"}, // same user, another device key
		"111@lid":                      {FullName: "Lid Person"},
		"123-456@g.us":                 {FullName: "A Group"},
		"@s.whatsapp.net":              {FullName: "No User"},
	}
	cs, err := b.ShareableContacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range cs {
		names = append(names, c.DisplayName())
		if !strings.HasSuffix(c.JID, "@s.whatsapp.net") || c.Phone == "" {
			t.Errorf("non-PN contact %+v", c)
		}
	}
	want := []string{"+1 202-555-0107", "Alice", "ALICE", "bob", "Device Copy", "Firsty", "سارة", "जय", "🙂 Smiley"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("order\n got %q\nwant %q", names, want)
	}
	for _, c := range cs {
		if c.JID == "12025550109@s.whatsapp.net" && (c.PushName != "Pushy" || !c.IsBusiness || c.FullName != "Device Copy") {
			t.Fatalf("merged duplicate %+v", c)
		}
	}
	if cs[1].JID != "12025550102@s.whatsapp.net" || cs[2].JID != "12025550103@s.whatsapp.net" {
		t.Fatalf("case-equal names not ordered by JID: %+v", cs[1:3])
	}

	empty, err := func() ([]model.Contact, error) {
		b.contacts = fakeContacts{}
		return b.ShareableContacts(context.Background())
	}()
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty book %+v %v", empty, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.ShareableContacts(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	nb, _ := newFakeBackend(t, newFakeWA())
	if _, err := nb.ShareableContacts(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("not logged in: %v", err)
	}
}

func TestContactMerged(t *testing.T) {
	a := model.Contact{JID: "1@s.whatsapp.net", PushName: "P"}
	c := model.Contact{JID: "1@s.whatsapp.net", FullName: "F", PushName: "Q", IsBusiness: true}
	if got := contactMerged(a, c); got.FullName != "F" || got.PushName != "P" || !got.IsBusiness {
		t.Fatalf("merged %+v", got)
	}
	if got := contactMerged(c, a); got.FullName != "F" || got.PushName != "Q" || !got.IsBusiness {
		t.Fatalf("merged reverse %+v", got)
	}
}

func TestSortShareContacts(t *testing.T) {
	cs := []model.Contact{
		{JID: "3@s.whatsapp.net", FullName: "émile"},
		{JID: "2@s.whatsapp.net", FullName: "ÉMILE"},
		{JID: "1@s.whatsapp.net", FullName: "Zed"},
		{JID: "4@s.whatsapp.net", Phone: "+44 1"},
	}
	sortShareContacts(cs)
	got := []string{cs[0].JID, cs[1].JID, cs[2].JID, cs[3].JID}
	if strings.Join(got, ",") != "4@s.whatsapp.net,1@s.whatsapp.net,2@s.whatsapp.net,3@s.whatsapp.net" {
		t.Fatalf("order %v", got)
	}
	sortShareContacts(nil)
	if contactFold("ÀbC ß ς") != contactFold("àBc ß σ") {
		t.Fatal("fold is not case-insensitive")
	}
	if contactFold("Kelvin K") != contactFold("kelvin k") { // U+212A KELVIN SIGN folds with k
		t.Fatal("kelvin sign")
	}
}

func TestContactDigits(t *testing.T) {
	ok := map[string]model.Contact{
		"919800060218":    {JID: "919800060218@s.whatsapp.net", Phone: "+1 999"},
		"12345":           {JID: "12345:3@s.whatsapp.net"},
		"447700900123":    {JID: "111@lid", Phone: "+44 (7700) 900-123"},
		"123456789012345": {Phone: "123456789012345"},
	}
	for want, c := range ok {
		if got, err := contactDigits(c); err != nil || got != want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
	bad := []model.Contact{
		{JID: "111@lid"},
		{},
		{Phone: "1234"},
		{Phone: "1234567890123456"},
		{JID: "1234@s.whatsapp.net", Phone: "+44 7700 900123"},
		{JID: "abcde@s.whatsapp.net"},
		{Phone: "١٢٣٤٥٦"}, // Arabic-Indic digits are not ASCII digits
		{JID: "123-456@g.us"},
	}
	for _, c := range bad {
		if _, err := contactDigits(c); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestVCardEscape(t *testing.T) {
	cases := map[string]string{
		`a\b,c;d`:          `a\\b\,c\;d`,
		"x\r\ny\rz\nw":     `x\ny\nz\nw`,
		"Zoë 🙂 जय":         "Zoë 🙂 जय",
		"":                 "",
		"\r":               `\n`,
		"end\\":            `end\\`,
		"\n\n":             `\n\n`,
		"TEL:+1\nTEL:+666": `TEL:+1\nTEL:+666`,
	}
	for in, want := range cases {
		if got := vcardEscape(in); got != want {
			t.Errorf("vcardEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildVCard(t *testing.T) {
	got := buildVCard("Ravi; Driver", "919845012345")
	want := "BEGIN:VCARD\nVERSION:3.0\nN:;Ravi\\; Driver;;;\nFN:Ravi\\; Driver\nTEL;type=CELL;type=VOICE;waid=919845012345:+919845012345\nEND:VCARD"
	if got != want {
		t.Fatalf("vcard\n%q\n%q", got, want)
	}
	if strings.Contains(got, "\r") {
		t.Fatal("CR in vcard")
	}
}

func TestSendContactCard(t *testing.T) {
	b, fk, sent := m6pTestPaired(t)
	m, err := b.SendContactCard(context.Background(), group, model.Contact{JID: "919845012345@s.whatsapp.net", FullName: "Ravi (Driver)"})
	if err != nil {
		t.Fatal(err)
	}
	cm := sent.last(t).GetContactMessage()
	wantV := "BEGIN:VCARD\nVERSION:3.0\nN:;Ravi (Driver);;;\nFN:Ravi (Driver)\nTEL;type=CELL;type=VOICE;waid=919845012345:+919845012345\nEND:VCARD"
	if cm.GetVcard() != wantV || cm.GetDisplayName() != "Ravi (Driver)" {
		t.Fatalf("sent %q %q", cm.GetDisplayName(), cm.GetVcard())
	}
	if m.Kind != model.KindContact || m.Text != "Ravi (Driver)\n+919845012345" || m.Status != model.StatusSent {
		t.Fatalf("result %+v", m)
	}
	if m.Contact == nil || m.Contact.DisplayName != "Ravi (Driver)" || len(m.Contact.Contacts) != 1 ||
		m.Contact.Contacts[0] != (model.SharedContact{Name: "Ravi (Driver)", Phone: "+919845012345", JID: "919845012345@s.whatsapp.net"}) {
		t.Fatalf("card %+v", m.Contact)
	}
	news := ofType(drain(b), model.EventNewMessage)
	if len(news) != 1 || news[0].Message.Status != model.StatusPending || news[0].Message.Contact != m.Contact {
		t.Fatalf("pending echo %+v", news)
	}
	stored, err := b.st().Message(group, m.ID)
	if err != nil || stored.Text != m.Text || stored.Kind != model.KindContact {
		t.Fatalf("stored %+v %v", stored, err)
	}

	// Newlines and semicolons in the name; phone from a LID contact.
	m, err = b.SendContactCard(context.Background(), group, model.Contact{JID: "111@lid", Phone: "+44 7700 900123", FullName: " A;B\r\nC\\D, E  F "})
	if err != nil {
		t.Fatal(err)
	}
	cm = sent.last(t).GetContactMessage()
	if cm.GetDisplayName() != "A;B  C\\D, E  F" || !strings.Contains(cm.GetVcard(), "\nFN:A\\;B  C\\\\D\\, E  F\n") {
		t.Fatalf("escaped %q %q", cm.GetDisplayName(), cm.GetVcard())
	}
	if m.Text != "A;B  C\\D, E  F\n+447700900123" || m.Contact.Contacts[0].Name != "A;B  C\\D, E  F" ||
		m.Contact.Contacts[0].JID != "447700900123@s.whatsapp.net" {
		t.Fatalf("result %+v %+v", m, m.Contact)
	}

	// No name: sent under the number.
	m, err = b.SendContactCard(context.Background(), group, model.Contact{JID: "12345@s.whatsapp.net"})
	if err != nil || m.Text != "+12345\n+12345" || len(m.Contact.Contacts) != 1 || m.Contact.Contacts[0].Phone != "+12345" {
		t.Fatalf("nameless %+v %v", m, err)
	}
	if got := sent.last(t).GetContactMessage().GetDisplayName(); got != "+12345" {
		t.Fatalf("nameless display %q", got)
	}

	before := fk.count("SendMessage")
	for _, c := range []model.Contact{{}, {JID: "111@lid"}, {Phone: "12"}, {Phone: "12345", FullName: strings.Repeat("n", contactMaxName+1)}} {
		if _, err := b.SendContactCard(context.Background(), group, c); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.SendContactCard(ctx, group, model.Contact{Phone: "12345"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := b.SendContactCard(context.Background(), "bad@@jid", model.Contact{Phone: "12345"}); err == nil {
		t.Fatal("bad chat accepted")
	}
	if fk.count("SendMessage") != before {
		t.Fatal("invalid cards were sent")
	}

	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("offline")
	}
	m, err = b.SendContactCard(context.Background(), group, model.Contact{Phone: "12345", FullName: "X"})
	if err == nil || m.Status != model.StatusFailed || m.Contact == nil {
		t.Fatalf("send failure %+v %v", m, err)
	}
	nb, _ := newFakeBackend(t, newFakeWA())
	if _, err := nb.SendContactCard(context.Background(), group, model.Contact{Phone: "12345"}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("not logged in: %v", err)
	}
	_ = b.Close()
	if _, err := b.SendContactCard(context.Background(), group, model.Contact{Phone: "12345"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestSendContactCardUnenrichedResult(t *testing.T) {
	// Without the contact enricher the result still carries the card.
	enrichMu.Lock()
	saved := enrichers["contact"]
	delete(enrichers, "contact")
	enrichMu.Unlock()
	t.Cleanup(func() {
		enrichMu.Lock()
		enrichers["contact"] = saved
		enrichMu.Unlock()
	})
	var calls atomic.Int32
	registerEnricher("contact", func(b *Backend, chatID string, msgs []model.Message) {
		if calls.Add(1) > 1 {
			enrichContacts(b, chatID, msgs)
		}
	})
	b, _, _ := m6pTestPaired(t)
	m, err := b.SendContactCard(context.Background(), group, model.Contact{Phone: "12345", FullName: "Late"})
	if err != nil || m.Contact == nil || m.Contact.DisplayName != "Late" || calls.Load() != 2 {
		t.Fatalf("%+v %v calls=%d", m.Contact, err, calls.Load())
	}
}

func TestContactShareAssertion(t *testing.T) {
	var b any = &Backend{}
	if _, ok := b.(model.ContactShare); !ok {
		t.Fatal("not a ContactShare")
	}
}
