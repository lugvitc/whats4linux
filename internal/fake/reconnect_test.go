package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func statuses(t *testing.T, b *Backend, n int) []model.LoginStatus {
	t.Helper()
	var out []model.LoginStatus
	for range n {
		ev := waitEvent(t, b, time.Second)
		if ev.Type != model.EventStatus {
			t.Fatalf("event %+v", ev)
		}
		out = append(out, ev.Status)
	}
	return out
}

func TestReconnect(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	if err := b.Reconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if got := statuses(t, b, 2); got[0] != model.LoginConnecting || got[1] != model.LoginConnected {
		t.Fatalf("statuses %v", got)
	}
	// Offline scenario: never connects.
	off := newTB(t, Options{Scenario: "offline"})
	if err := off.Reconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if got := statuses(t, off, 2); got[0] != model.LoginConnecting || got[1] != model.LoginDisconnected {
		t.Fatalf("offline statuses %v", got)
	}
}

func TestReconnectErrors(t *testing.T) {
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := newTB(t, Options{})
	if err := b.Reconnect(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	qr := newTB(t, Options{Scenario: "login"})
	if err := qr.Reconnect(context.Background()); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("before login: %v", err)
	}
	if err := b.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, b, time.Second) // EventLoggedOut
	if err := b.Reconnect(context.Background()); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("after logout: %v", err)
	}
	select {
	case ev := <-b.Events():
		t.Fatalf("error path emitted %+v", ev)
	default:
	}
	_ = b.Close()
	if err := b.Reconnect(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
