package backend

import (
	"context"
	"sync"
	"testing"
	"time"
)

// m6fixRaceWA starts a supervisor (dial=false, as the Connected handler
// does) right after Reconnect dropped the socket: the start Reconnect
// makes next is refused.
type m6fixRaceWA struct {
	*fakeWA
	b     *Backend
	mu    sync.Mutex
	races int // how many Disconnects still race; < 0 = all
}

func (w *m6fixRaceWA) Disconnect() {
	w.fakeWA.Disconnect()
	w.mu.Lock()
	race := w.races != 0
	if w.races > 0 {
		w.races--
	}
	w.mu.Unlock()
	if race {
		w.b.startSupervisor(w.b.cur(), false)
	}
}

func m6fixRacer(t *testing.T, races int) (*Backend, *fakeWA, *stepSleep) {
	t.Helper()
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	setClient(b, &m6fixRaceWA{fakeWA: fk, b: b, races: races})
	return b, fk, sl
}

func TestReconnectRaceReplacesSupervisor(t *testing.T) {
	b, fk, _ := m6fixRacer(t, 1)
	if err := b.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Our supervisor replaced the racer and dials at once (no backoff wait).
	waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
	if n := fk.count("Disconnect"); n != 2 {
		t.Fatalf("disconnects %d", n)
	}
}

func TestReconnectRacePokesRunningSupervisor(t *testing.T) {
	b, fk, sl := m6fixRacer(t, -1)
	if err := b.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Every start was refused: the running supervisor is told the link is
	// down, so it redials after its (reset) backoff instead of idling.
	if d := sl.next(t); d != reconnectMin {
		t.Fatalf("wait %v", d)
	}
	sl.release <- struct{}{}
	waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
}

func TestReconnectRaceConnectedNoPoke(t *testing.T) {
	b, fk, sl := m6fixRacer(t, -1)
	// The racer's link is already up when every start is refused: no poke
	// (it would publish a false "disconnected").
	fk.connect = nil
	b.cur().wa = &m6fixUpWA{m6fixRaceWA: b.cur().wa.(*m6fixRaceWA)}
	if err := b.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-sl.waits:
		t.Fatalf("poked a connected supervisor (wait %v)", d)
	case <-time.After(50 * time.Millisecond):
	}
	if fk.count("ConnectContext") != 0 {
		t.Fatal("dialled")
	}
}

// m6fixUpWA reconnects by itself at once after each drop (the racer's dial
// already succeeded).
type m6fixUpWA struct{ *m6fixRaceWA }

func (w *m6fixUpWA) Disconnect() {
	w.m6fixRaceWA.Disconnect()
	w.fakeWA.setConnected(true)
}

func TestReconnectRaceClosing(t *testing.T) {
	b, _, _ := m6fixRacer(t, -1)
	w := b.cur().wa.(*m6fixRaceWA)
	b.cur().wa = &m6fixCloseWA{m6fixRaceWA: w}
	if err := b.Reconnect(context.Background()); err != ErrClosed {
		t.Fatalf("closing during reconnect: %v", err)
	}
}

// m6fixCloseWA marks the backend closing on a drop.
type m6fixCloseWA struct{ *m6fixRaceWA }

func (w *m6fixCloseWA) Disconnect() {
	w.fakeWA.Disconnect()
	markClosing(w.b)
}
