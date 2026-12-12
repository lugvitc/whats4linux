package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// newMB builds a scenario backend with temp dirs, the fixed clock and a
// short StatusStep.
func newMB(t *testing.T, scenario string) *Backend {
	t.Helper()
	return newTB(t, Options{Scenario: scenario, Seed: 1, MediaDir: t.TempDir(), StatusStep: 5 * time.Millisecond})
}

// waitFor reads events until one satisfies ok (other events are skipped).
func waitFor(t *testing.T, b *Backend, ok func(model.Event) bool) model.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, open := <-b.Events():
			if !open {
				t.Fatal("events channel closed")
			}
			if ok(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("timed out waiting for event")
		}
	}
}

// drain discards buffered events.
func drain(b *Backend) {
	for {
		select {
		case <-b.Events():
		default:
			return
		}
	}
}

// noEvent fails if an event is buffered.
func noEvent(t *testing.T, b *Backend) {
	t.Helper()
	select {
	case ev := <-b.Events():
		t.Fatalf("unexpected event %+v", ev)
	default:
	}
}

func isType(tp model.EventType) func(model.Event) bool {
	return func(ev model.Event) bool { return ev.Type == tp }
}

// msgOf returns a stored message (a copy).
func msgOf(t *testing.T, b *Backend, chatID, id string) model.Message {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, id)
	if err != nil {
		t.Fatalf("message %s/%s: %v", chatID, id, err)
	}
	return b.msgs[chatID][i]
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("err = %v, want %v", err, target)
	}
}

func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

var bg = context.Background()
