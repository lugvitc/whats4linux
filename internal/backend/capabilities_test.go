package backend

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCapabilitiesModelMembers(t *testing.T) {
	got := modelMembers([]GroupParticipant{
		{Contact: Contact{JID: "1@s.whatsapp.net", Phone: "+1", FullName: "Ann"}, IsAdmin: true},
		{Contact: Contact{JID: "2@s.whatsapp.net", Phone: "+2", PushName: "Bo"}},
		{Contact: Contact{JID: "3@s.whatsapp.net", Phone: "+3"}},
		{Contact: Contact{JID: "4@lid"}},
		{Contact: Contact{JID: "5@s.whatsapp.net", FirstName: "Cy", PushName: "cy"}},
	})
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
	if got := modelMembers(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil participants: %#v", got)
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
