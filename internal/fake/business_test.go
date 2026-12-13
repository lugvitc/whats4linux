package fake

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeCardFixtures(t *testing.T) {
	b := newMB(t, "business")
	page, err := b.FetchMessages(bg, BusinessChatID, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.Message{}
	for _, m := range page {
		byID[m.ID] = m
	}
	for _, id := range []string{BizMsgButtons, BizMsgTemplate, BizMsgList, BizMsgNative, BizMsgNoBody, BizMsgOwn} {
		m, ok := byID[id]
		if !ok || m.Card == nil {
			t.Fatalf("%s: no card (%+v)", id, m)
		}
		// Fixture cards are already what the backend stores: sanitizing
		// changes nothing.
		if got := model.SanitizeCard(*m.Card); !reflect.DeepEqual(got, *m.Card) {
			t.Errorf("%s: fixture card not sanitized:\n %+v\n %+v", id, got, *m.Card)
		}
		if m.Card.Title != "" && (len(m.Entities) == 0 || m.Entities[0].Offset != 0 || m.Text[:m.Entities[0].Length] != m.Card.Title) {
			t.Errorf("%s: title is not the bold first line: %q %+v", id, m.Text, m.Entities)
		}
	}
	for _, id := range []string{BizMsgPlain, BizMsgRevoked, BizMsgEdited} {
		if m := byID[id]; m.Card != nil {
			t.Errorf("%s has a card", id)
		}
	}
	if m := byID[BizMsgRevoked]; !m.Deleted || m.Kind != model.KindDeleted {
		t.Fatalf("revoked %+v", m)
	}
	if m := byID[BizMsgEdited]; !m.Edited || m.Text != "Thanks for your feedback!" {
		t.Fatalf("edited %+v", m)
	}
	native := byID[BizMsgNative]
	if native.Kind != model.KindImage || native.Media == nil || native.Media.Width != 640 || native.Media.State != model.MediaRemote {
		t.Fatalf("native header %+v %+v", native, native.Media)
	}
	if !byID[BizMsgOwn].FromMe {
		t.Fatal("own card not ours")
	}
	kinds := map[model.CardActionKind]bool{}
	for _, a := range native.Card.Actions {
		kinds[a.Kind] = true
	}
	if len(kinds) != 5 {
		t.Fatalf("native card lacks some action kinds: %v", kinds)
	}
	other, err := b.FetchMessages(bg, BusinessOtherChatID, 50, nil)
	if err != nil || len(other) != 1 || other[0].ID != BizMsgOtherChat {
		t.Fatalf("other chat %+v %v", other, err)
	}
	// Exported fixtures are oldest first, per chat, and stable.
	fx := BusinessFixtures(time.Unix(1_800_000_000, 0))
	for i := 1; i < len(fx); i++ {
		if fx[i].Msg.ChatID == fx[i-1].Msg.ChatID && fx[i].Msg.At.Before(fx[i-1].Msg.At) {
			t.Fatalf("fixtures out of order at %d", i)
		}
	}
	if !reflect.DeepEqual(fx, BusinessFixtures(time.Unix(1_800_000_000, 0))) {
		t.Fatal("fixtures not deterministic")
	}
}

// Like the store, an edit or a revoke drops a card.
func TestFakeEditRevokeDropCard(t *testing.T) {
	b := newMB(t, "business")
	edited, err := b.EditMessage(bg, BusinessChatID, BizMsgOwn, "Newsletter is *weekly*")
	if err != nil || edited.Card != nil || msgOf(t, b, BusinessChatID, BizMsgOwn).Card != nil {
		t.Fatalf("edit kept the card: %+v %v", edited, err)
	}
	b2 := newMB(t, "business")
	if err := b2.Revoke(bg, BusinessChatID, BizMsgOwn); err != nil {
		t.Fatal(err)
	}
	if m := msgOf(t, b2, BusinessChatID, BizMsgOwn); m.Card != nil || !m.Deleted {
		t.Fatalf("revoke kept the card: %+v", m)
	}
	// A failed edit restores the card.
	b3 := newMB(t, "business")
	b3.FailEdits(model.ErrNotAllowed)
	if _, err := b3.EditMessage(bg, BusinessChatID, BizMsgOwn, "x"); err == nil {
		t.Fatal("edit did not fail")
	}
	if m := msgOf(t, b3, BusinessChatID, BizMsgOwn); m.Card == nil || m.Edited {
		t.Fatalf("failed edit lost the card: %+v", m)
	}
}
