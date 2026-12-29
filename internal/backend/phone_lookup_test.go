package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

type phoneFake struct {
	*fakeWA
	query      string
	registered bool
}

func (f *phoneFake) IsOnWhatsApp(_ context.Context, n []string) ([]types.IsOnWhatsAppResponse, error) {
	f.query = n[0]
	return []types.IsOnWhatsAppResponse{{JID: jid("456@lid"), PhoneNumber: jid("14155550123@s.whatsapp.net"), IsIn: f.registered}}, nil
}
func TestLookupPhone(t *testing.T) {
	b, f := newPairedFake(t)
	c := &phoneFake{fakeWA: f}
	setClient(b, c)
	ctx := context.Background()
	for _, bad := range []string{"123", "123+4567", "abc1234567890", "++14155550123", "123@g.us"} {
		if _, err := b.LookupPhone(ctx, bad); !errors.Is(err, model.ErrInvalid) || c.query != "" {
			t.Fatalf("bad number %q: %v", bad, err)
		}
	}
	if _, err := b.LookupPhone(ctx, "+1 (415) 555-0123"); !errors.Is(err, model.ErrNotFound) || c.query != "+14155550123" {
		t.Fatalf("unregistered: %s %v", c.query, err)
	}
	c.registered = true
	got, err := b.LookupPhone(ctx, "0014155550123")
	if err != nil || got.JID != "14155550123@s.whatsapp.net" || got.Phone == "" {
		t.Fatalf("%+v %v", got, err)
	}
	if n := internationalPhone("415-555-0123", "14155550122"); n != "+14155550123" {
		t.Errorf("local number %q", n)
	}
}
