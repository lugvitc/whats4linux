package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeStar(t *testing.T) {
	now := fixedNow
	b := newTB(t, Options{Scenario: "m3", Seed: 1, MediaDir: t.TempDir(), StatusStep: time.Hour, Now: func() time.Time { return now }})
	drain(b)
	if err := b.StarMessage(bg, M3DirectID, M3MsgQuoteTarget, true); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventMessageUpdate))
	if ev.Message == nil || !ev.Message.Starred || ev.Message.ID != M3MsgQuoteTarget {
		t.Fatalf("update %+v", ev)
	}
	// Twice: no event.
	if err := b.StarMessage(bg, M3DirectID, M3MsgQuoteTarget, true); err != nil {
		t.Fatal(err)
	}
	noEvent(t, b)
	now = now.Add(time.Minute)
	if err := b.StarMessage(bg, M3GroupID, M3MsgPinnedB, true); err != nil {
		t.Fatal(err)
	}
	drain(b)
	all, err := b.StarredMessages(bg, "")
	if err != nil || len(all) != 2 || all[0].ID != M3MsgPinnedB || all[1].ID != M3MsgQuoteTarget {
		t.Fatalf("all %+v %v", all, err)
	}
	one, err := b.StarredMessages(bg, M3DirectID)
	if err != nil || len(one) != 1 || one[0].ID != M3MsgQuoteTarget {
		t.Fatalf("one %+v %v", one, err)
	}
	if err := b.StarMessage(bg, M3DirectID, M3MsgQuoteTarget, false); err != nil {
		t.Fatal(err)
	}
	if m := msgOf(t, b, M3DirectID, M3MsgQuoteTarget); m.Starred {
		t.Fatal("still starred")
	}
	if one, _ := b.StarredMessages(bg, M3DirectID); len(one) != 0 {
		t.Fatalf("after unstar %+v", one)
	}
	// From another device.
	b.SimulateStar(M3DirectID, M3MsgOwnRecent, true)
	b.SimulateStar(M3DirectID, "missing", true)
	if m := msgOf(t, b, M3DirectID, M3MsgOwnRecent); !m.Starred {
		t.Fatal("simulated star")
	}
}

func TestFakeStarRejects(t *testing.T) {
	b := newMB(t, "m3")
	if err := b.StarMessage(bg, M3GroupID, M3MsgPinNotice, true); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("notice: %v", err)
	}
	if err := b.StarMessage(bg, M3DirectID, "missing", true); err == nil {
		t.Fatal("missing starred")
	}
	if _, err := b.StarredMessages(bg, "nobody@s.whatsapp.net"); err == nil {
		t.Fatal("unknown chat listed")
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if err := b.StarMessage(ctx, M3DirectID, M3MsgOwnRecent, true); err == nil {
		t.Fatal("cancelled star")
	}
	if _, err := b.StarredMessages(ctx, ""); err == nil {
		t.Fatal("cancelled list")
	}
	b.Close()
	if _, err := b.StarredMessages(bg, ""); err == nil {
		t.Fatal("closed list")
	}
}
