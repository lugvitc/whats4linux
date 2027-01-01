package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestContactIdentity(t *testing.T) {
	b := newMB(t, "m5")
	check := func(jid string, want model.ContactIdentity) {
		t.Helper()
		got, err := b.ContactIdentity(bg, jid)
		if err != nil {
			t.Fatalf("ContactIdentity(%q): %v", jid, err)
		}
		if got != want {
			t.Fatalf("ContactIdentity(%q) = %+v, want %+v", jid, got, want)
		}
	}
	// Explicit fixture profile: name, push name and phone.
	check(M5ContactID, model.ContactIdentity{Name: "Dr. Ananya Rao", PushName: "Ananya", Phone: phoneOf(M5ContactID)})
	// Explicit profile with an empty name preserves it (no fallback to the
	// direct chat's or message senders' name).
	check(M5BlockedID, model.ContactIdentity{Name: "", PushName: "Best Deals 4U", Phone: phoneOf(M5BlockedID)})
	// Derived from a direct chat, with a phone-number JID.
	check(AliceChatID, model.ContactIdentity{Name: "Alice Johnson", Phone: phoneOf(AliceChatID)})
	// Group member with a name derived from the address book / messages.
	memberID := "919800050001@s.whatsapp.net"
	check(memberID, model.ContactIdentity{Name: "Rajesh Kumar", Phone: phoneOf(memberID)})
	// Unnamed member: no names, phone only.
	check(M5UnnamedMemberJID, model.ContactIdentity{Phone: phoneOf(M5UnnamedMemberJID)})
	// Unknown valid PN and LID: no error, phone only for PN.
	unknown := "919999999999@s.whatsapp.net"
	check(unknown, model.ContactIdentity{Phone: phoneOf(unknown)})
	check("123456@lid", model.ContactIdentity{})
	// Explicit LID contact: explicit phone wins; empty phone stays empty.
	b.mu.Lock()
	b.x.contacts["111@lid"] = model.ContactInfo{JID: "111@lid", Name: "Lid Named", PushName: "Lid Push", Phone: "+1 555 0100"}
	b.x.contacts["112@lid"] = model.ContactInfo{JID: "112@lid", Name: "Lid No Phone", PushName: "LP"}
	b.x.contacts["113@s.whatsapp.net"] = model.ContactInfo{JID: "113@s.whatsapp.net", Name: "", PushName: "Explicit PN", Phone: "+44 20 7946 0100"}
	b.mu.Unlock()
	check("111@lid", model.ContactIdentity{Name: "Lid Named", PushName: "Lid Push", Phone: "+1 555 0100"})
	check("112@lid", model.ContactIdentity{Name: "Lid No Phone", PushName: "LP"})
	check("113@s.whatsapp.net", model.ContactIdentity{Name: "", PushName: "Explicit PN", Phone: "+44 20 7946 0100"})
}

func TestContactIdentityMemberFallback(t *testing.T) {
	b := newMB(t, "default")
	only := "919811112222@s.whatsapp.net"
	b.mu.Lock()
	b.members[GroupChatID] = append(b.members[GroupChatID], model.Member{JID: only, Name: "Only In Members", Phone: phoneOf(only)})
	b.mu.Unlock()
	got, err := b.ContactIdentity(bg, only)
	if err != nil {
		t.Fatal(err)
	}
	want := model.ContactIdentity{Name: "Only In Members", Phone: phoneOf(only)}
	if got != want {
		t.Fatalf("member fallback = %+v, want %+v", got, want)
	}
	// Deterministic across repeated lookups.
	for range 3 {
		if again, err := b.ContactIdentity(bg, only); err != nil || again != want {
			t.Fatalf("repeated fallback = %+v, %v", again, err)
		}
	}
}

func TestContactIdentityInvalid(t *testing.T) {
	b := newMB(t, "m5")
	if _, err := b.ContactIdentity(cancelled(), M5ContactID); err == nil {
		t.Fatal("cancelled context accepted")
	}
	for _, bad := range []string{"", "x", "@s.whatsapp.net", "a b@s.whatsapp.net", GroupChatID, "1@newsletter", "status@broadcast"} {
		if _, err := b.ContactIdentity(bg, bad); err == nil {
			t.Fatalf("invalid JID %q accepted", bad)
		} else {
			wantErr(t, err, model.ErrInvalid)
		}
	}
	b.Close()
	if _, err := b.ContactIdentity(bg, M5ContactID); err != ErrClosed {
		t.Fatalf("closed: %v", err)
	}
}
