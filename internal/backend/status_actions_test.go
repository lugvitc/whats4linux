package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	wasocket "go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types"
)

func TestStatusResponsesArePrivate(t *testing.T) {
	b, f := newStatusViewedBackend(t)
	var sent []*waE2E.Message
	f.send = func(_ context.Context, to types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if to.String() != "555@s.whatsapp.net" {
			t.Errorf("sent to %s", to)
		}
		sent = append(sent, m)
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: t0}, nil
	}
	ctx := context.Background()
	if err := b.ReplyStatus(ctx, "s1", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := b.LikeStatus(ctx, "s2", true); err != nil {
		t.Fatal(err)
	}
	if err := b.LikeStatus(ctx, "s2", false); err != nil {
		t.Fatal(err)
	}
	if err := b.ReplyStatus(ctx, "mine", "bad"); err == nil {
		t.Fatal("replied to own story")
	}
	if len(sent) != 3 {
		t.Fatalf("sends %d", len(sent))
	}
	ci := sent[0].GetExtendedTextMessage().GetContextInfo()
	if ci.GetRemoteJID() != statusChatJID || ci.GetStanzaID() != "s1" || ci.GetParticipant() == "" || ci.GetQuotedMessage() == nil {
		t.Fatalf("reply context %v", ci)
	}
	for i, emoji := range []string{"❤️", ""} {
		r := sent[i+1].GetReactionMessage()
		if r.GetKey().GetRemoteJID() != statusChatJID || r.GetKey().GetID() != "s2" || r.GetText() != emoji {
			t.Fatalf("like %v", r)
		}
	}
}

func TestStatusResponsesReportUnconfirmedDelivery(t *testing.T) {
	b, f := newStatusViewedBackend(t)
	f.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, wasocket.ErrSocketClosed
	}
	if err := b.ReplyStatus(context.Background(), "s1", "hello"); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("status reply: %v", err)
	}
	if err := b.LikeStatus(context.Background(), "s2", true); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("status like: %v", err)
	}
}

// This test client exposes a fixed selected-contact list like the phone.
func (f *fakeWA) GetStatusPrivacy(context.Context) ([]types.StatusPrivacy, error) {
	return []types.StatusPrivacy{{Type: types.StatusPrivacyTypeWhitelist, List: []types.JID{types.NewJID("555", types.DefaultUserServer)}}}, nil
}

func TestStatusPostRequiresCurrentAudience(t *testing.T) {
	b, f := newStatusViewedBackend(t)
	ctx := context.Background()
	calls := 0
	f.send = func(_ context.Context, to types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if to != types.StatusBroadcastJID || m.GetExtendedTextMessage().GetText() != "hello" || m.GetExtendedTextMessage().GetBackgroundArgb() != 0xff005566 {
			t.Errorf("bad status to %v: %v", to, m)
		}
		calls++
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: t0}, nil
	}
	a, err := b.StatusPrivacy(ctx)
	if err != nil || a.Mode != "whitelist" || len(a.List) != 1 {
		t.Fatalf("audience %v, %v", a, err)
	}
	p := model.StatusPost{Text: "hello", Background: 0x005566}
	if err := b.PostStatus(ctx, p); err == nil {
		t.Fatal("sent without an audience")
	}
	p.Audience = model.StatusAudience{Mode: "whitelist", List: []string{"111@s.whatsapp.net"}}
	if err := b.PostStatus(ctx, p); err == nil {
		t.Fatal("sent after selection changed")
	}
	p.Audience = a
	if err := b.PostStatus(ctx, p); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("sent %d times", calls)
	}
	g, err := b.OwnStatus(ctx)
	if err != nil || len(g.Updates) != 2 {
		t.Fatalf("own statuses %v err %v", g, err)
	}
}
