package fake

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestFakeServerNow(t *testing.T) {
	b := newMB(t, "m3")
	if !b.ServerNow().Equal(fixedNow) {
		t.Fatalf("ServerNow %v", b.ServerNow())
	}
}

func TestFakeEditMessage(t *testing.T) {
	b := newMB(t, "m3")
	drain(b)
	got, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "_fixed_ typo")
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "fixed typo" || !got.Edited || len(got.Entities) != 1 || got.Entities[0].Type != textfmt.Italic {
		t.Fatalf("edited %+v", got)
	}
	ev := waitFor(t, b, isType(model.EventMessageUpdate))
	if ev.Message == nil || ev.Message.Text != "fixed typo" || ev.ChatID != M3DirectID {
		t.Fatalf("update %+v", ev)
	}
	if m := msgOf(t, b, M3DirectID, M3MsgOwnRecent); m.Text != "fixed typo" || !m.Edited {
		t.Fatalf("stored %+v", m)
	}
	// Edited twice: the newest text wins.
	if got, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "again"); err != nil || got.Text != "again" {
		t.Fatalf("second edit %+v %v", got, err)
	}
}

func TestFakeEditMessageFailureRestores(t *testing.T) {
	b := newMB(t, "m3")
	before := msgOf(t, b, M3DirectID, M3MsgOwnRecent)
	drain(b)
	b.FailEdits(errors.New("offline"))
	if _, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "nope"); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("err %v", err)
	}
	first := waitFor(t, b, isType(model.EventMessageUpdate))
	second := waitFor(t, b, isType(model.EventMessageUpdate))
	if first.Message.Text != "nope" || second.Message.Text != before.Text || second.Message.Edited {
		t.Fatalf("updates %+v / %+v", first.Message, second.Message)
	}
	if m := msgOf(t, b, M3DirectID, M3MsgOwnRecent); m.Text != before.Text || m.Edited {
		t.Fatalf("not restored %+v", m)
	}
	// An unknown outcome keeps the new text (no second update).
	b.FailEdits(fmt.Errorf("timed out: %w", model.ErrUnconfirmed))
	got, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "maybe")
	if !errors.Is(err, model.ErrUnconfirmed) || got.Text != "maybe" || !got.Edited {
		t.Fatalf("unconfirmed: %+v %v", got, err)
	}
	if up := waitFor(t, b, isType(model.EventMessageUpdate)); up.Message.Text != "maybe" {
		t.Fatalf("update %+v", up.Message)
	}
	if m := msgOf(t, b, M3DirectID, M3MsgOwnRecent); m.Text != "maybe" || !m.Edited {
		t.Fatalf("unconfirmed edit not kept %+v", m)
	}
	b.FailEdits(nil)
	if _, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "ok now"); err != nil {
		t.Fatal(err)
	}
}

func TestFakeEditMessageRejects(t *testing.T) {
	b := newMB(t, "m3")
	cases := []struct {
		name, chat, id, markup string
		want                   error
	}{
		{"old", M3DirectID, M3MsgOwnOld, "x", model.ErrExpired},
		{"theirs", M3DirectID, M3MsgQuoteTarget, "x", model.ErrNotAllowed},
		{"blank", M3DirectID, M3MsgOwnRecent, "  ", model.ErrInvalid},
		{"invalid", M3DirectID, M3MsgOwnRecent, "\xff", model.ErrInvalid},
		{"long", M3DirectID, M3MsgOwnRecent, strings.Repeat("a", maxTextBytes+1), model.ErrInvalid},
	}
	for _, c := range cases {
		if _, err := b.EditMessage(bg, c.chat, c.id, c.markup); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := b.EditMessage(bg, M3DirectID, "missing", "x"); err == nil {
		t.Error("missing message edited")
	}
	if _, err := b.EditMessage(bg, "nobody@s.whatsapp.net", "x", "x"); err == nil {
		t.Error("unknown chat edited")
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := b.EditMessage(ctx, M3DirectID, M3MsgOwnRecent, "x"); err == nil {
		t.Error("cancelled context")
	}
}

func TestFakeEditMessageServerWindow(t *testing.T) {
	now := fixedNow
	b := newTB(t, Options{Scenario: "m3", Seed: 1, MediaDir: t.TempDir(), StatusStep: time.Hour, Now: func() time.Time { return now }})
	m := msgOf(t, b, M3DirectID, M3MsgOwnRecent)
	now = m.At.Add(editServerWindow - time.Second)
	if _, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "in"); err != nil {
		t.Fatalf("19:59: %v", err)
	}
	now = m.At.Add(editServerWindow)
	if _, err := b.EditMessage(bg, M3DirectID, M3MsgOwnRecent, "out"); !errors.Is(err, model.ErrExpired) {
		t.Fatalf("20:00: %v", err)
	}
}
