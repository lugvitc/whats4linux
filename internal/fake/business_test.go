package fake

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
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

// TestFakeBusinessReplyParity runs the shared reply table (the real
// backend's tests run the same BusinessReplyCases against a store seeded
// with BusinessFixtures).
func TestFakeBusinessReplyParity(t *testing.T) {
	cases := BusinessReplyCases()
	if len(cases) < 15 {
		t.Fatalf("only %d cases", len(cases))
	}
	senders := map[string]string{}
	for _, f := range BusinessFixtures(time.Now()) {
		senders[f.Msg.ID] = f.Msg.SenderID
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			b := newMB(t, "business")
			drain(b)
			got, err := b.SendBusinessReply(bg, c.ChatID, c.MessageID, c.Action, c.ActionID)
			if c.Err != nil {
				if !errors.Is(err, c.Err) {
					t.Fatalf("err = %v, want %v", err, c.Err)
				}
				noEvent(t, b)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !got.FromMe || got.Kind != model.KindText || got.ChatID != c.ChatID || got.ReplyToID != c.MessageID ||
				got.ReplyToSender != senders[c.MessageID] || got.Card != nil {
				t.Fatalf("reply %+v", got)
			}
			if text, _ := textfmt.Parse(c.Text, nil); got.Text != text {
				t.Fatalf("text %q, want %q", got.Text, text)
			}
			if got.Quote == nil || got.Quote.MessageID != c.MessageID {
				t.Fatalf("quote %+v", got.Quote)
			}
			ev := waitFor(t, b, isType(model.EventNewMessage))
			if ev.Message == nil || ev.Message.ID != got.ID {
				t.Fatalf("echo %+v", ev)
			}
			if m := msgOf(t, b, c.ChatID, got.ID); m.Text != got.Text || m.ReplyToID != c.MessageID {
				t.Fatalf("stored %+v", m)
			}
		})
	}
}

func TestFakeBusinessReplyGuards(t *testing.T) {
	b := newMB(t, "business")
	if _, err := b.SendBusinessReply(cancelled(), BusinessChatID, BizMsgButtons, 0, "yes"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	off := newMB(t, "offline")
	if _, err := off.SendBusinessReply(bg, BusinessChatID, BizMsgButtons, 0, "yes"); !errors.Is(err, model.ErrOffline) {
		t.Fatalf("offline: %v", err)
	}
	// A community's parent group takes no replies (M2).
	const parent = "120363000000000777@g.us"
	b.mu.Lock()
	b.chats[parent] = &model.Chat{ID: parent, Kind: model.ChatCommunity, IsParent: true}
	b.mu.Unlock()
	if _, err := b.SendBusinessReply(bg, parent, BizMsgButtons, 0, "yes"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("community parent: %v", err)
	}
	_ = b.Close()
	if _, err := b.SendBusinessReply(bg, BusinessChatID, BizMsgButtons, 0, "yes"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
	// Every case names fixtures that exist (or deliberately do not).
	ids := map[string]bool{}
	for _, f := range BusinessFixtures(time.Now()) {
		ids[f.Msg.ChatID+"/"+f.Msg.ID] = true
	}
	for _, c := range BusinessReplyCases() {
		if c.Err == nil && !ids[c.ChatID+"/"+c.MessageID] {
			t.Errorf("%s: success case on a missing fixture", c.Name)
		}
		if (c.Err == nil) == (c.Text == "") {
			t.Errorf("%s: Text must be set exactly for successes", c.Name)
		}
	}
}

func TestFakeApplyLastVideoNote(t *testing.T) {
	var c model.Chat
	applyLast(&c, model.Message{Kind: model.KindVideo, Media: &model.Media{VideoNote: true}})
	if !c.LastVideoNote {
		t.Fatal("note not previewed")
	}
	applyLast(&c, model.Message{Kind: model.KindVideo})
	if c.LastVideoNote {
		t.Fatal("stale flag")
	}
}
