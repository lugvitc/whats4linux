package backend

import (
	"context"
	"testing"
)

func TestContactName(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	for jid, want := range map[string]string{
		"999@s.whatsapp.net": "Nine Nine", // address book
		"111@lid":            "Nine Nine", // LID resolved to its phone number
		"555@s.whatsapp.net": "Five",      // push name only
		"777@s.whatsapp.net": "",          // unknown
		"":                   "",          // never ourselves
	} {
		if got, err := b.ContactName(ctx, jid); err != nil || got != want {
			t.Errorf("ContactName(%q) = %q, %v; want %q", jid, got, err, want)
		}
	}
	b.contacts = fakeContacts{"444@s.whatsapp.net": {FirstName: "Four"}}
	if got, _ := b.ContactName(ctx, "444@s.whatsapp.net"); got != "Four" {
		t.Errorf("first name %q", got)
	}
	if _, err := b.ContactName(ctx, "x@@"); err == nil {
		t.Error("invalid JID accepted")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ContactName(cctx, "999@s.whatsapp.net"); err == nil {
		t.Error("cancelled context accepted")
	}
}
