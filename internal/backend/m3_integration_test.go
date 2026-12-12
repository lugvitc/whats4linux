package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// M3 integration (T12): fixes found while integrating the message features.

// A reply's ContextInfo names the quoted sender in the form the group
// addresses members by: the LID in LID-addressed groups, like the keys of
// reactions, pins and revokes.
func TestQuotedContextLIDParticipant(t *testing.T) {
	ctx := context.Background()
	b, g, _, sends := newActionFake(t)
	seed(t, b, actGroup, actPeer, "g1", time.Now(), "theirs")
	seed(t, b, actGroup, actOwn, "g2", time.Now(), "mine")
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }

	if _, err := b.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "g1"}); err != nil {
		t.Fatal(err)
	}
	ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetParticipant() != "111@lid" || ci.GetStanzaID() != "g1" {
		t.Fatalf("reply to theirs: %v", ci)
	}
	// Our own message is named by our LID in the same group.
	if _, err := b.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "g2"}); err != nil {
		t.Fatal(err)
	}
	if ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetParticipant() != "778@lid" {
		t.Fatalf("reply to own: %v", ci)
	}
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("roster fetched %d times, want once (cached)", n)
	}

	// A PN-addressed group keeps the phone number.
	b2, g2, _, sends2 := newActionFake(t)
	seed(t, b2, actGroup, actPeer, "g1", time.Now(), "theirs")
	g2.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	if _, err := b2.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "g1"}); err != nil {
		t.Fatal(err)
	}
	if ci := sends2.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetParticipant() != actPeer {
		t.Fatalf("PN group reply: %v", ci)
	}
}
