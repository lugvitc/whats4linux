package backend

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Real account (2026-12-12): right after pairing the device store has no
// push name yet (whatsmeow learns it from the app-state setting_pushName
// sync that follows), so the sidebar header asked Self at LoggedIn, got
// an empty name and showed "?" — and nothing told it the name arrived.

// Without the device's push name, Self falls back to the own contact
// entry: its push name, then the address-book names.
func TestSelfNameFallsBackToOwnContact(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.dev.PushName = ""
	ctx := context.Background()
	cases := []struct {
		contact types.ContactInfo
		want    string
	}{
		{types.ContactInfo{PushName: "Veer", FullName: "Veer Full"}, "Veer"},
		{types.ContactInfo{FullName: "Veer Full", FirstName: "Veer F"}, "Veer Full"},
		{types.ContactInfo{FirstName: "Veer F"}, "Veer F"},
		{types.ContactInfo{BusinessName: "Veer Co"}, "Veer Co"},
		{types.ContactInfo{}, ""},
	}
	for _, c := range cases {
		b.contacts = fakeContacts{"777@s.whatsapp.net": c.contact}
		p, err := b.Self(ctx)
		if err != nil || p.JID != "777@s.whatsapp.net" || p.Name != c.want {
			t.Fatalf("contact %+v: Self %+v %v, want name %q", c.contact, p, err, c.want)
		}
	}
	// No own entry (lookup error) and no contact store at all: no name.
	b.contacts = fakeContacts{}
	if p, err := b.Self(ctx); err != nil || p.Name != "" {
		t.Fatalf("no entry: %+v %v", p, err)
	}
	b.contacts = nil // the fake device has no contact store either
	if p, err := b.Self(ctx); err != nil || p.Name != "" {
		t.Fatalf("no store: %+v %v", p, err)
	}
	if b.ownContactName(types.EmptyJID) != "" {
		t.Fatal("empty JID")
	}
	// The device's push name wins once known.
	fk.dev.PushName = "Me"
	fk.dev.LID = types.JID{User: "456", Server: types.HiddenUserServer, Device: 2}
	b.contacts = fakeContacts{"777@s.whatsapp.net": {PushName: "Old"}}
	if p, _ := b.Self(ctx); p.Name != "Me" || p.LID != "456@lid" {
		t.Fatalf("profile %+v", p)
	}
	// Invalid UTF-8 in a contact name is repaired.
	fk.dev.PushName = ""
	b.contacts = fakeContacts{"777@s.whatsapp.net": {PushName: "V\xffr"}}
	if p, _ := b.Self(ctx); p.Name != "V�r" {
		t.Fatalf("name %q", p.Name)
	}
}

// The push name setting (app-state sync after pairing, or a rename on the
// phone) announces our own profile changed: EventPictureUpdate for our JID,
// after which Self reports the new name.
func TestPushNameSettingAnnouncesSelf(t *testing.T) {
	b, fk := newPairedFake(t)
	waitTasks(b)
	drain(b)
	fk.dev.PushName = "Veer" // whatsmeow sets it before dispatching
	b.handleEvent(&events.PushNameSetting{Action: &waSyncAction.PushNameSetting{Name: proto.String("Veer")}})
	evs := ofType(drain(b), model.EventPictureUpdate)
	if len(evs) != 1 || evs[0].JID != "777@s.whatsapp.net" {
		t.Fatalf("events %+v", evs)
	}
	if p, _ := b.Self(context.Background()); p.Name != "Veer" {
		t.Fatalf("name %q", p.Name)
	}
}

// Not logged in: the setting is ignored (no JID to announce).
func TestPushNameSettingLoggedOut(t *testing.T) {
	b, _ := newTestBackend(t)
	drain(b)
	b.handleEvent(&events.PushNameSetting{Action: &waSyncAction.PushNameSetting{Name: proto.String("x")}})
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 0 {
		t.Fatalf("events %+v", evs)
	}
}
