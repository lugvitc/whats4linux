package backend

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestCapabilitiesSatisfied documents the optional model capabilities
// *Backend implements today (compile-time). Milestones add their own
// assertions next to their implementations.
func TestCapabilitiesSatisfied(t *testing.T) {
	var b any = (*Backend)(nil)
	checks := map[string]bool{}
	_, checks["LinkPreviewer"] = b.(model.LinkPreviewer)
	_, checks["ChannelLister"] = b.(model.ChannelLister)
	_, checks["GroupMembers"] = b.(model.GroupMembers)
	_, checks["CachedGroupMembers"] = b.(model.CachedGroupMembers)
	_, checks["TypingSender"] = b.(model.TypingSender)
	_, checks["ContactNamer"] = b.(model.ContactNamer)
	_, checks["TimedMuter"] = b.(model.TimedMuter)
	_, checks["Backend"] = b.(model.Backend)
	for name, ok := range checks {
		if !ok {
			t.Errorf("*Backend does not implement model.%s", name)
		}
	}
}

func TestCapabilitiesModelMembers(t *testing.T) {
	participants := []GroupParticipant{
		{Contact: Contact{JID: "1@s.whatsapp.net", Phone: "+1", FullName: "Ann"}, IsAdmin: true},
		{Contact: Contact{JID: "2@s.whatsapp.net", Phone: "+2", PushName: "Bo"}},
		{Contact: Contact{JID: "3@s.whatsapp.net", Phone: "+3"}},
		{Contact: Contact{JID: "4@lid"}},
		{Contact: Contact{JID: "5@s.whatsapp.net", FirstName: "Cy", PushName: "cy"}},
	}
	var got []model.Member
	for _, p := range participants {
		m := contactMember(p.Contact)
		m.IsAdmin = p.IsAdmin
		got = append(got, m)
	}
	want := []model.Member{
		{JID: "1@s.whatsapp.net", Name: "Ann", Phone: "+1", IsAdmin: true},
		{JID: "2@s.whatsapp.net", Name: "Bo", Phone: "+2"},
		{JID: "3@s.whatsapp.net", Phone: "+3"},
		{JID: "4@lid"},
		{JID: "5@s.whatsapp.net", Name: "Cy"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestCapabilitiesOffline(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	if m, err := b.GroupMembers(ctx, "120363@g.us"); !errors.Is(err, ErrNotReady) || m != nil {
		t.Fatalf("GroupMembers offline: %v %v", m, err)
	}
	for _, typing := range []bool{true, false} {
		if err := b.SetTyping(ctx, "1@s.whatsapp.net", typing); !errors.Is(err, ErrNotReady) {
			t.Fatalf("SetTyping(%v) offline: %v", typing, err)
		}
	}
}
