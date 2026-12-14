package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestDefaultFixtureArchived(t *testing.T) {
	b := newTB(t, Options{})
	chats, err := b.ListChats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var archived []string
	for _, c := range chats {
		if c.Archived {
			archived = append(archived, c.Name)
			if c.Pinned {
				t.Errorf("archived chat %q is pinned", c.Name)
			}
		}
	}
	if len(archived) != 3 {
		t.Fatalf("archived chats %v, want 3", archived)
	}
}

func TestChatStateToggles(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	id := LongURLChatID

	if err := b.ToggleChatPin(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, b, time.Second)
	if ev.Type != model.EventChatUpdate || ev.ChatID != id || ev.Chat == nil || !ev.Chat.Pinned || !ev.Chat.PinnedAt.Equal(fixedNow) {
		t.Fatalf("pin event %+v", ev)
	}
	// The event carries a copy: later changes don't leak into it.
	if err := b.ToggleChatPin(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if !ev.Chat.Pinned {
		t.Fatal("event chat aliased the stored chat")
	}
	ev = waitEvent(t, b, time.Second)
	if ev.Chat.Pinned || !ev.Chat.PinnedAt.IsZero() {
		t.Fatalf("unpin event %+v", ev.Chat)
	}

	if err := b.ToggleChatArchive(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if ev = waitEvent(t, b, time.Second); ev.Type != model.EventChatUpdate || !ev.Chat.Archived {
		t.Fatalf("archive event %+v", ev)
	}
	chats, _ := b.ListChats(ctx)
	if !chatByID(t, chats, id).Archived {
		t.Fatal("archive not stored")
	}

	if err := b.MuteChatFor(ctx, id, fixedNow.Add(8*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ev = waitEvent(t, b, time.Second); ev.Type != model.EventChatMuted || ev.ChatID != id || !ev.Muted ||
		ev.Chat == nil || !ev.Chat.MutedUntil.Equal(fixedNow.Add(8*time.Hour)) {
		t.Fatalf("mute event %+v", ev)
	}
	chats, _ = b.ListChats(ctx)
	if c := chatByID(t, chats, id); !c.Muted || !c.MutedUntil.Equal(fixedNow.Add(8*time.Hour)) {
		t.Fatalf("timed mute stored as %+v", c)
	}
	if err := b.MuteChatFor(ctx, id, fixedNow); err == nil {
		t.Fatal("mute ending now accepted")
	}
	if err := b.MuteChatFor(ctx, id, time.Time{}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, b, time.Second)
	chats, _ = b.ListChats(ctx)
	if c := chatByID(t, chats, id); !c.Muted || !c.MutedUntil.IsZero() {
		t.Fatalf("forever mute stored as %+v", c)
	}
	if err := b.ToggleChatMute(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if ev = waitEvent(t, b, time.Second); ev.Type != model.EventChatMuted || ev.Muted {
		t.Fatalf("unmute event %+v", ev)
	}
	if err := b.ToggleChatMute(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, b, time.Second)
}

func TestChatStateErrors(t *testing.T) {
	b := newTB(t, Options{})
	ctx := context.Background()
	calls := map[string]func(context.Context, string) error{
		"pin":     func(c context.Context, id string) error { return b.ToggleChatPin(c, id, true) },
		"archive": func(c context.Context, id string) error { return b.ToggleChatArchive(c, id, true) },
		"mute":    func(c context.Context, id string) error { return b.ToggleChatMute(c, id, true) },
		"mutefor": func(c context.Context, id string) error { return b.MuteChatFor(c, id, fixedNow.Add(time.Hour)) },
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, call := range calls {
		if err := call(ctx, "nobody@s.whatsapp.net"); err == nil {
			t.Errorf("%s: unknown chat accepted", name)
		}
		if err := call(ctx, ""); err == nil {
			t.Errorf("%s: empty chat accepted", name)
		}
		if err := call(cancelled, AliceChatID); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: cancelled ctx = %v", name, err)
		}
	}
	_ = b.Close()
	for name, call := range calls {
		if err := call(ctx, AliceChatID); !errors.Is(err, ErrClosed) {
			t.Errorf("%s after Close = %v", name, err)
		}
	}
}
