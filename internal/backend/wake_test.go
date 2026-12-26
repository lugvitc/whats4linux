package backend

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// Waking from sleep replaces the connection at once: the old socket died
// without a word, and the next keepalives would take over a minute to
// notice.
func TestWakeRedialsAtOnce(t *testing.T) {
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	b.wokeUp() // nothing keeps a connection yet
	if fk.count("ConnectContext") != 0 {
		t.Fatal("dialled before the login")
	}
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)

	b.wokeUp()
	waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
	if fk.count("Disconnect") != 1 {
		t.Fatalf("old socket closed %d times", fk.count("Disconnect"))
	}
	fk.emit(&events.Connected{})
	seen := waitStatus(t, b, model.LoginConnected)
	if !slices.Equal(seen, []model.LoginStatus{model.LoginConnecting, model.LoginConnected}) {
		t.Fatalf("statuses %v", seen)
	}
	select {
	case d := <-sl.waits:
		t.Fatalf("waited %v", d)
	case <-time.After(20 * time.Millisecond):
	}
}

// Asleep while waiting to redial: no need to sit out the rest of the
// minute, and the waits start small again (the network is usually a moment
// late).
func TestWakeCutsTheReconnectWaitShort(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.setConnected(false)
	fk.connect = func(context.Context) error { return errors.New("offline") }
	sl := newStepSleep(b)
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		if d := sl.next(t); d != want {
			t.Fatalf("wait %v, want %v", d, want)
		}
		if want < 4*time.Second {
			sl.release <- struct{}{}
		}
	}
	dials := fk.count("ConnectContext")
	b.wokeUp()
	if d := sl.next(t); d != time.Second {
		t.Fatalf("wait after waking %v", d)
	}
	if n := fk.count("ConnectContext"); n != dials+1 {
		t.Fatalf("%d dials after waking", n-dials)
	}
}

// Asleep in the middle of a dial: it is stuck on the old network, so a new
// one replaces it.
func TestWakeReplacesAStuckDial(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.setConnected(false)
	dialing := make(chan struct{}, 8)
	first := true
	fk.connect = func(ctx context.Context) error {
		dialing <- struct{}{}
		if first {
			first = false
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-dialing
	b.wokeUp()
	waitFor(t, fk.IsConnected)
	if n := fk.count("ConnectContext"); n != 2 {
		t.Fatalf("%d dials", n)
	}
}

// WhatsApp refused the link (another client took over): waking up must not
// steal the session back.
func TestWakeRespectsRefusal(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)
	fk.emit(&events.StreamReplaced{})
	b.wokeUp()
	time.Sleep(20 * time.Millisecond)
	if fk.count("ConnectContext") != 0 || fk.count("Disconnect") != 0 {
		t.Fatal("redialled a refused link")
	}
	b.resumeAfterRefusal() // Try again still works
	waitStatus(t, b, model.LoginDisconnected)
}

// Waking after a logout, or while the app closes, does nothing.
func TestWakeWithoutSession(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)
	b.stopSupervisor() // as Logout does
	b.wokeUp()
	if fk.count("ConnectContext") != 0 {
		t.Fatal("dialled without a session")
	}

	fk.emit(&events.Connected{})
	markClosing(b)
	b.wokeUp()
	if fk.count("ConnectContext") != 0 {
		t.Fatal("dialled while closing")
	}
}

// Options.Wake runs for the life of the backend; Close waits for it.
func TestWakeOption(t *testing.T) {
	dir := t.TempDir()
	started, ended := make(chan func(), 1), make(chan struct{})
	b, err := New(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop,
		Wake: func(ctx context.Context, woke func()) {
			started <- woke
			<-ctx.Done()
			close(ended)
		}})
	if err != nil {
		t.Fatal(err)
	}
	(<-started)() // not linked: harmless
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	default:
		t.Fatal("Close left the watcher running")
	}
}
