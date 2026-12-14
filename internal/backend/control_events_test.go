package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types/events"
)

// L5: with the buffer full, control events (status, logout, notification)
// are held, never dropped, and arrive in order before any later event; the
// retry timer delivers them when nothing else is published.
func TestControlEventsNeverDropped(t *testing.T) {
	p := newPublisher(1, nil)
	p.retryEvery = time.Millisecond
	p.publish(ev("fill"))
	ctl := []model.Event{
		{Type: model.EventStatus, Status: model.LoginConnecting},
		{Type: model.EventLoggedOut},
		{Type: model.EventNotify, ChatID: "c"},
	}
	start := time.Now()
	for _, e := range ctl {
		if !p.publish(e) {
			t.Fatalf("control event %d not accepted", e.Type)
		}
	}
	if d := time.Since(start); d > maxPublishLatency {
		t.Fatalf("holding control events blocked for %v", d)
	}
	if p.controlPending() != 3 {
		t.Fatalf("held %d", p.controlPending())
	}
	// A later ordinary event may not overtake them: dropped (refresh).
	if p.publish(ev("late")) {
		t.Fatal("an ordinary event overtook held control events")
	}
	var got []model.EventType
	deadline := time.After(2 * time.Second)
	for len(got) < 4 {
		select {
		case e := <-p.events():
			if e.Type != model.EventChatListRefresh {
				got = append(got, e.Type)
			}
		case <-deadline:
			t.Fatalf("control events not delivered by the retry timer: %v", got)
		}
	}
	want := []model.EventType{model.EventNewMessage, model.EventStatus, model.EventLoggedOut, model.EventNotify}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	if p.controlPending() != 0 {
		t.Fatal("still held")
	}
	p.close()
	if p.publish(model.Event{Type: model.EventStatus}) {
		t.Fatal("publish after close")
	}
}

// L5: a UI that never reads again cannot grow the held queue without bound.
func TestControlQueueBounded(t *testing.T) {
	p := newPublisher(1, nil)
	p.retryEvery = time.Hour
	p.publish(ev("fill"))
	for range maxControlPending + 5 {
		p.publish(model.Event{Type: model.EventNotify})
	}
	if n := p.controlPending(); n != maxControlPending {
		t.Fatalf("held %d", n)
	}
	p.close()
}

// L6: after pairing WhatsApp asks for a fresh login (ManualLoginReconnect):
// the supervisor dials it and retries a failure with backoff, instead of
// whatsmeow's one-shot reconnect leaving the device offline for good.
func TestLoginReconnectSupervised(t *testing.T) {
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	fails := 1
	fk.connect = func(context.Context) error {
		if fails > 0 {
			fails--
			return errors.New("dial failed")
		}
		return nil
	}
	fk.emit(&events.ManualLoginReconnect{})
	if d := sl.next(t); d != time.Second {
		t.Fatalf("first retry after %v", d)
	}
	sl.release <- struct{}{}
	waitFor(t, func() bool { return fk.count("ConnectContext") == 2 })
	if fk.count("Disconnect") == 0 {
		t.Fatal("pairing socket not dropped first")
	}
	// Closing: no reconnect is started.
	_ = b.Close()
	b.loginReconnect(b.cur())
}

// L6: after StreamReplaced the error's Try again (Login) redials.
func TestStreamReplacedTryAgainRedials(t *testing.T) {
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)
	fk.setConnected(false)
	fk.emit(&events.StreamReplaced{})
	drain(b)
	dials := fk.count("ConnectContext")
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	sl.next(t)
	sl.release <- struct{}{}
	waitFor(t, func() bool { return fk.count("ConnectContext") > dials })
}

// L7: a Logout whose reset could not finish still logged out (data wiped,
// EventLoggedOut): the error says a restart is needed, not that logging
// out failed.
func TestLogoutResetFailureIsRestartNeeded(t *testing.T) {
	b, _ := newPairedFake(t)
	b.newSession = func() (*session, error) { return nil, errors.New("disk full") }
	if err := b.Logout(context.Background()); !errors.Is(err, model.ErrRestartNeeded) {
		t.Fatalf("Logout: %v, want ErrRestartNeeded", err)
	}
	// Before anything is wiped (not logged in): a plain failure.
	b2, _ := newTestBackend(t)
	if err := b2.Logout(context.Background()); err == nil || errors.Is(err, model.ErrRestartNeeded) {
		t.Fatalf("unpaired Logout: %v", err)
	}
}
