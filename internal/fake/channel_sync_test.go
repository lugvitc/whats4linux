package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFollowChannel(t *testing.T) {
	b := newTB(t, Options{Scenario: "empty"})
	ctx := context.Background()
	if cs, err := b.ListChannels(ctx); err != nil || len(cs) != 0 {
		t.Fatalf("before: %v %v", cs, err)
	}
	id := "120363000000000009@newsletter"
	posts := []model.Message{
		{ID: "p2", At: fixedNow.Add(-time.Minute), Kind: model.KindText, Text: "newest"},
		{ID: "p1", At: fixedNow.Add(-time.Hour), Kind: model.KindText, Text: "older", SenderID: "x", FromMe: true},
	}
	if err := b.FollowChannel(model.Chat{ID: id, Name: "Synced"}, posts); err != nil {
		t.Fatal(err)
	}
	waitEventOf(t, b, model.EventChatListRefresh)
	cs, err := b.ListChannels(ctx)
	if err != nil || len(cs) != 1 || cs[0].Kind != model.ChatNewsletter || cs[0].LastMessage != "newest" {
		t.Fatalf("channels %+v %v", cs, err)
	}
	msgs, err := b.FetchMessages(ctx, id, 50, nil)
	if err != nil || len(msgs) != 2 || msgs[0].ID != "p1" || msgs[0].SenderID != id || msgs[0].FromMe || msgs[1].ChatID != id {
		t.Fatalf("posts %+v %v", msgs, err)
	}
	// Replacing keeps one row; a channel without posts has no preview.
	if err := b.FollowChannel(model.Chat{ID: id, Name: "Renamed"}, nil); err != nil {
		t.Fatal(err)
	}
	if cs, _ := b.ListChannels(ctx); len(cs) != 1 || cs[0].Name != "Renamed" {
		t.Fatalf("replaced %+v", cs)
	}
	// Same time: ordered by ID.
	if err := b.FollowChannel(model.Chat{ID: id}, []model.Message{{ID: "b", At: fixedNow}, {ID: "a", At: fixedNow}, {ID: "c", At: fixedNow}}); err != nil {
		t.Fatal(err)
	}
	if msgs, _ := b.FetchMessages(ctx, id, 50, nil); len(msgs) != 3 || msgs[0].ID != "a" || msgs[2].ID != "c" {
		t.Fatalf("order %+v", msgs)
	}
	for _, bad := range []string{"", "@newsletter", "1@g.us"} {
		if err := b.FollowChannel(model.Chat{ID: bad}, nil); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	_ = b.Close()
	if err := b.FollowChannel(model.Chat{ID: id}, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestAddStatus(t *testing.T) {
	b := newTB(t, Options{Scenario: "empty"})
	ctx := context.Background()
	m := model.Message{ID: "s1", SenderID: "555@s.whatsapp.net", SenderName: "Five", At: fixedNow.Add(-time.Hour), Kind: model.KindText, Text: "hi"}
	if err := b.AddStatus(m); err != nil {
		t.Fatal(err)
	}
	ev := waitEventOf(t, b, model.EventStatusUpdate)
	if ev.Type != model.EventStatusUpdate || ev.ChatID != model.StatusBroadcastJID || ev.Message == nil ||
		ev.Message.ID != "s1" || ev.Message.ChatID != model.StatusBroadcastJID {
		t.Fatalf("event %+v", ev)
	}
	if err := b.AddStatus(m); err != nil { // again: no second event
		t.Fatal(err)
	}
	deadline := time.After(20 * time.Millisecond)
	for done := false; !done; {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventStatusUpdate {
				t.Fatalf("second event %+v", ev)
			}
		case <-deadline:
			done = true
		}
	}
	gs, err := b.StatusUpdates(ctx)
	if err != nil || len(gs) != 1 || gs[0].SenderID != m.SenderID || len(gs[0].Updates) != 1 {
		t.Fatalf("groups %+v %v", gs, err)
	}
	for _, bad := range []model.Message{{SenderID: "x"}, {ID: "x"}, {ID: "x", SenderID: "y", FromMe: true}} {
		if err := b.AddStatus(bad); !errors.Is(err, errStatusMessage) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	_ = b.Close()
	if err := b.AddStatus(m); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

// waitEventOf returns the next event of type typ (others are skipped).
func waitEventOf(t *testing.T, b *Backend, typ model.EventType) model.Event {
	t.Helper()
	for {
		if ev := waitEvent(t, b, time.Second); ev.Type == typ {
			return ev
		}
	}
}
