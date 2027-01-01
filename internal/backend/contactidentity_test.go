package backend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// cancellingContacts cancels the caller's context when the local contact
// store is read, to test cancellation during the local lookup.
type cancellingContacts struct {
	cancel context.CancelFunc
	info   types.ContactInfo
}

func (c cancellingContacts) GetContact(context.Context, types.JID) (types.ContactInfo, error) {
	c.cancel()
	return c.info, nil
}

func (c cancellingContacts) GetAllContacts(context.Context) (map[types.JID]types.ContactInfo, error) {
	return nil, nil
}

func TestContactIdentity(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine", FirstName: "Fi", PushName: "nn"},
		"555@s.whatsapp.net": {FirstName: "Fi", PushName: "Five"},
		"444@s.whatsapp.net": {PushName: "Shop", BusinessName: "Shop Ltd"},
		"446@s.whatsapp.net": {BusinessName: "Biz Only"},
		"447@s.whatsapp.net": {FullName: " \u200b", FirstName: "\xffFirst", PushName: " \t"},
		"448@s.whatsapp.net": {FullName: "\xffFull", PushName: "Push\xfe"},
	}
	ctx := context.Background()
	check := func(jid string, want model.ContactIdentity) {
		t.Helper()
		got, err := b.ContactIdentity(ctx, jid)
		if err != nil {
			t.Fatalf("ContactIdentity(%q): %v", jid, err)
		}
		if got != want {
			t.Fatalf("ContactIdentity(%q) = %+v, want %+v", jid, got, want)
		}
	}
	// Mapped LID 111 -> 999: saved full name, push name and phone.
	check("111:2@lid", model.ContactIdentity{Name: "Nine Nine", PushName: "nn", Phone: "+999"})
	// No full name: first name.
	check("555@s.whatsapp.net", model.ContactIdentity{Name: "Fi", PushName: "Five", Phone: "+555"})
	// Push name wins over the business name.
	check("444@s.whatsapp.net", model.ContactIdentity{Name: "", PushName: "Shop", Phone: "+444"})
	// Business-only: business name as push name.
	check("446@s.whatsapp.net", model.ContactIdentity{Name: "", PushName: "Biz Only", Phone: "+446"})
	// Blank full name falls back to first name; invalid UTF-8 is replaced;
	// blank push name becomes empty.
	check("447@s.whatsapp.net", model.ContactIdentity{Name: "\uFFFD" + "First", PushName: "", Phone: "+447"})
	check("448@s.whatsapp.net", model.ContactIdentity{Name: "\uFFFD" + "Full", PushName: "Push\uFFFD", Phone: "+448"})
	// Unknown valid phone-number JID: no names, formatted phone, no error.
	unknown := "919800050401@s.whatsapp.net"
	wantPhone := formatPhone(jid(unknown))
	if wantPhone == "" || wantPhone == "+"+strings.TrimSuffix(unknown, "@s.whatsapp.net") {
		t.Fatalf("unexpected formatPhone(%q) = %q", unknown, wantPhone)
	}
	check(unknown, model.ContactIdentity{Phone: wantPhone})
	// Unknown valid LID: nothing known, no error.
	check("222@lid", model.ContactIdentity{})
	// The lookup is local: no network.
	if n := g.count("GetUserInfo"); n != 0 {
		t.Fatalf("network used: GetUserInfo %d", n)
	}
}

func TestContactIdentityUnpaired(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	got, err := b.ContactIdentity(ctx, "555@s.whatsapp.net")
	if err != nil || got.Name != "" || got.PushName != "Five" || got.Phone != "+555" {
		t.Fatalf("unpaired contact %+v %v", got, err)
	}
	got, err = b.ContactIdentity(ctx, "999@s.whatsapp.net")
	if err != nil || got.Name != "Nine Nine" || got.PushName != "" || got.Phone != "+999" {
		t.Fatalf("unpaired contact %+v %v", got, err)
	}
	// Without a contact store, valid user JIDs still resolve the phone only.
	unpaired, _ := newTestBackend(t)
	unpaired.contacts = nil
	got, err = unpaired.ContactIdentity(ctx, "919800050401@s.whatsapp.net")
	if err != nil || got.Name != "" || got.PushName != "" || got.Phone == "" {
		t.Fatalf("no store %+v %v", got, err)
	}
}

func TestContactIdentityInvalid(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	for _, bad := range []string{"", "garbage", "x@@", group, "1@newsletter", "status@broadcast", "@s.whatsapp.net",
		strings.Repeat("1", 10*1024) + "@s.whatsapp.net", "1@bot"} {
		if _, err := b.ContactIdentity(ctx, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("ContactIdentity(%.30q) = %v", bad, err)
		}
	}
	if n := g.count("GetUserInfo"); n != 0 {
		t.Fatalf("network used: GetUserInfo %d", n)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ContactIdentity(cancelled, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// Cancelled while the local contact store is read: the result reports
	// the context error even though the local read finished.
	mid, stop := context.WithCancel(ctx)
	b.contacts = cancellingContacts{cancel: stop, info: types.ContactInfo{FullName: "Late"}}
	if _, err := b.ContactIdentity(mid, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled during local read: %v", err)
	}
	_ = b.Close()
	if _, err := b.ContactIdentity(ctx, dm); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
