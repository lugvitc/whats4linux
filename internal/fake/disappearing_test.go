package fake

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestSetDisappearingTimer(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	week := 7 * 24 * time.Hour

	if err := b.SetDisappearingTimer(ctx, GroupChatID, week); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, b, time.Second)
	if ev.Type != model.EventGroupUpdate || ev.ChatID != GroupChatID || ev.Group != nil {
		t.Fatalf("group event %+v", ev)
	}
	if got := b.disappearingTimer(GroupChatID); got != week {
		t.Fatalf("group timer %v", got)
	}

	if err := b.SetDisappearingTimer(ctx, AliceChatID, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	ev = waitEvent(t, b, time.Second)
	if ev.Type != model.EventChatUpdate || ev.ChatID != AliceChatID || ev.Chat == nil || ev.Chat.ID != AliceChatID {
		t.Fatalf("direct event %+v", ev)
	}
	if got := b.disappearingTimer(AliceChatID); got != 24*time.Hour {
		t.Fatalf("direct timer %v", got)
	}
	// Off.
	if err := b.SetDisappearingTimer(ctx, AliceChatID, 0); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, b, time.Second)
	if got := b.disappearingTimer(AliceChatID); got != 0 {
		t.Fatalf("timer after off %v", got)
	}
	// Timers are per backend.
	other := newTB(t, Options{})
	if got := other.disappearingTimer(GroupChatID); got != 0 {
		t.Fatalf("timer leaked across backends: %v", got)
	}
}

func TestSetDisappearingTimerErrors(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	for _, d := range []time.Duration{-1, time.Hour, 30 * 24 * time.Hour} {
		if err := b.SetDisappearingTimer(ctx, AliceChatID, d); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("timer %v: %v", d, err)
		}
	}
	if err := b.SetDisappearingTimer(ctx, "nobody@s.whatsapp.net", 0); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown chat: %v", err)
	}
	b.mu.Lock()
	b.chats["chan@newsletter"] = &model.Chat{ID: "chan@newsletter", Kind: model.ChatNewsletter}
	b.chats["list@broadcast"] = &model.Chat{ID: "list@broadcast", Kind: model.ChatBroadcast}
	b.mu.Unlock()
	for _, id := range []string{"chan@newsletter", "list@broadcast"} {
		if err := b.SetDisappearingTimer(ctx, id, 24*time.Hour); !errors.Is(err, model.ErrUnsupported) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.SetDisappearingTimer(cancelled, AliceChatID, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	select {
	case ev := <-b.Events():
		t.Fatalf("event on error: %+v", ev)
	default:
	}
	_ = b.Close()
	if err := b.SetDisappearingTimer(ctx, AliceChatID, 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestSetDisappearingTimerConcurrent(t *testing.T) {
	b := newTB(t, Options{})
	go func() {
		for range b.Events() {
		}
	}()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				d := model.DisappearingTimers[(i+j)%len(model.DisappearingTimers)]
				if err := b.SetDisappearingTimer(context.Background(), GroupChatID, d); err != nil {
					t.Error(err)
					return
				}
				_ = b.disappearingTimer(GroupChatID)
			}
		}()
	}
	wg.Wait()
}
