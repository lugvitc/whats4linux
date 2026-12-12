package backend

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types/events"
)

func TestReconnect(t *testing.T) {
	ctx := context.Background()
	t.Run("logged out", func(t *testing.T) {
		fk := newFakeWA()
		b, _ := newFakeBackend(t, fk)
		if err := b.Reconnect(ctx); !errors.Is(err, ErrNotReady) {
			t.Fatalf("unpaired: %v", err)
		}
		if fk.count("Disconnect") != 0 || fk.count("ConnectContext") != 0 {
			t.Fatal("touched the socket")
		}
	})
	t.Run("no client", func(t *testing.T) {
		fk := newFakeWA()
		b, _ := newFakeBackend(t, fk)
		setClient(b, nil)
		err := b.Reconnect(ctx)
		setClient(b, fk) // Close needs it
		if !errors.Is(err, ErrNotReady) {
			t.Fatalf("no client: %v", err)
		}
	})
	t.Run("pairing in progress", func(t *testing.T) {
		b, fk := newPairedFake(t)
		b.lifecycleMu.Lock()
		b.qrRunning = true
		b.lifecycleMu.Unlock()
		if err := b.Reconnect(ctx); !errors.Is(err, ErrNotReady) {
			t.Fatalf("qr: %v", err)
		}
		if fk.count("Disconnect") != 0 {
			t.Fatal("dropped a pairing socket")
		}
	})
	t.Run("errors", func(t *testing.T) {
		b, _ := newPairedFake(t)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if err := b.Reconnect(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled: %v", err)
		}
		b.cur().end()
		if err := b.Reconnect(ctx); !errors.Is(err, ErrNotReady) {
			t.Fatalf("ended session: %v", err)
		}
		markClosing(b)
		if err := b.Reconnect(ctx); !errors.Is(err, ErrClosed) {
			t.Fatalf("closed: %v", err)
		}
	})
	t.Run("online: supervisor redials once", func(t *testing.T) {
		b, fk := newPairedFake(t)
		newStepSleep(b)
		fk.emit(&events.Connected{}) // the supervisor now watches for drops
		waitStatus(t, b, model.LoginConnected)
		if err := b.Reconnect(ctx); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
		if fk.count("Disconnect") != 1 {
			t.Fatalf("disconnects %d", fk.count("Disconnect"))
		}
		seen := waitStatus(t, b, model.LoginConnecting)
		fk.emit(&events.Connected{})
		seen = append(seen, waitStatus(t, b, model.LoginConnected)...)
		if !slices.Equal(seen, []model.LoginStatus{model.LoginConnecting, model.LoginConnected}) {
			t.Fatalf("statuses %v", seen)
		}
		time.Sleep(20 * time.Millisecond)
		if fk.count("ConnectContext") != 1 {
			t.Fatalf("dials %d", fk.count("ConnectContext"))
		}
		// A second reconnect works the same (one more dial).
		if err := b.Reconnect(ctx); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return fk.count("ConnectContext") == 2 })
	})
	t.Run("offline is not an error", func(t *testing.T) {
		b, fk := newPairedFake(t)
		sl := newStepSleep(b)
		fk.connect = func(context.Context) error { return errors.New("network unreachable") }
		fk.setConnected(false)
		if err := b.Reconnect(ctx); err != nil {
			t.Fatalf("offline: %v", err)
		}
		seen := waitStatus(t, b, model.LoginDisconnected)
		if !slices.Equal(seen, []model.LoginStatus{model.LoginConnecting, model.LoginDisconnected}) {
			t.Fatalf("statuses %v", seen)
		}
		if d := sl.next(t); d != reconnectMin {
			t.Fatalf("backoff not reset: %v", d)
		}
	})
	t.Run("after a refusal the user's reconnect dials", func(t *testing.T) {
		b, fk := newPairedFake(t)
		newStepSleep(b)
		fk.emit(&events.Connected{})
		waitStatus(t, b, model.LoginConnected)
		fk.emit(&events.StreamReplaced{})
		waitStatus(t, b, model.LoginError)
		if err := b.Reconnect(ctx); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
	})
	t.Run("a dial in progress is cancelled", func(t *testing.T) {
		b, fk := newPairedFake(t)
		newStepSleep(b)
		started := make(chan struct{}, 4)
		fk.connect = func(c context.Context) error {
			started <- struct{}{}
			<-c.Done()
			return c.Err()
		}
		fk.setConnected(false)
		b.startSupervisor(b.cur(), true)
		<-started
		done := make(chan error, 1)
		go func() { done <- b.Reconnect(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Reconnect blocked on the running dial")
		}
		<-started // the fresh supervisor dials
	})
}
