package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}

// stepSleep replaces the reconnect wait: each wait is reported on waits
// and returns once the test sends on release (or the context ends).
type stepSleep struct {
	waits   chan time.Duration
	release chan struct{}
}

func newStepSleep(b *Backend) *stepSleep {
	s := &stepSleep{waits: make(chan time.Duration, 64), release: make(chan struct{})}
	b.sleep = func(ctx context.Context, d time.Duration) bool {
		s.waits <- d
		select {
		case <-s.release:
			return true
		case <-ctx.Done():
			return false
		}
	}
	return s
}

// next returns the next requested wait.
func (s *stepSleep) next(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-s.waits:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("no reconnect wait")
		return 0
	}
}

// statuses returns the Status of every EventStatus queued so far.
func statuses(b *Backend) []model.LoginStatus {
	var out []model.LoginStatus
	for _, e := range ofType(drain(b), model.EventStatus) {
		out = append(out, e.Status)
	}
	return out
}

// waitStatus drains events until status s arrives; it returns everything
// seen up to and including it.
func waitStatus(t *testing.T, b *Backend, s model.LoginStatus) []model.LoginStatus {
	t.Helper()
	var seen []model.LoginStatus
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-b.Events():
			if ev.Type != model.EventStatus {
				continue
			}
			seen = append(seen, ev.Status)
			if ev.Status == s {
				return seen
			}
		case <-deadline:
			t.Fatalf("status %q never published (saw %v)", s, seen)
		}
	}
}

func TestBackoffSequence(t *testing.T) {
	var bo backoff
	var got []time.Duration
	for range 9 {
		got = append(got, bo.delay())
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 60}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(got, want) {
		t.Fatalf("delays %v, want %v", got, want)
	}
}

func TestSleepCtx(t *testing.T) {
	if !sleepCtx(context.Background(), time.Millisecond) {
		t.Fatal("elapsed wait reported cancelled")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepCtx(ctx, time.Hour) {
		t.Fatal("cancelled wait reported elapsed")
	}
}

// A paired device starting without network shows its local chats at once
// (M1 review: an offline start used to show "Logged out" forever) and
// keeps retrying in the background.
func TestPairedOfflineStartShowsLocalChats(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.emit(msgEvent(dm, dm, "m1", false, t0, text("kept offline")))
	drain(b)
	fk.setConnected(false)
	fk.connect = func(context.Context) error { return errors.New("dial tcp: network is unreachable") }
	sl := newStepSleep(b)

	if err := b.Login(context.Background()); err != nil {
		t.Fatalf("offline Login: %v", err)
	}
	if d := sl.next(t); d != time.Second {
		t.Fatalf("first retry after %v", d)
	}
	if got := statuses(b); !slices.Equal(got, []model.LoginStatus{model.LoginLoggedIn, model.LoginConnecting, model.LoginDisconnected}) {
		t.Fatalf("statuses %v", got)
	}
	chats, err := b.ListChats(context.Background())
	if err != nil || len(chats) != 1 || chats[0].ID != dm {
		t.Fatalf("local chats offline: %+v %v", chats, err)
	}
	// The network comes back: the retry connects.
	fk.connect = nil
	sl.release <- struct{}{}
	waitFor(t, fk.IsConnected)
	fk.emit(&events.Connected{})
	if got := waitStatus(t, b, model.LoginConnected); !slices.Equal(got, []model.LoginStatus{model.LoginConnecting, model.LoginConnected}) {
		t.Fatalf("statuses after network returned %v", got)
	}
}

// Review focus 1: a drop mid-session reconnects with 1 s → 60 s backoff,
// reset once connected.
func TestReconnectAfterDisconnect(t *testing.T) {
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	// Connected (as after pairing) starts the supervisor watching for a
	// drop; a Login-started one could still be checking the link when the
	// test cuts it.
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)
	if fk.count("ConnectContext") != 0 {
		t.Fatal("dialled while connected")
	}

	// Wi-Fi off: the link drops and every dial fails for a while.
	fails := 8
	fk.connect = func(context.Context) error {
		if fails > 0 {
			fails--
			return errors.New("offline")
		}
		return nil
	}
	fk.setConnected(false)
	fk.emit(&events.Disconnected{})
	var waits []time.Duration
	for range 9 {
		waits = append(waits, sl.next(t))
		sl.release <- struct{}{}
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 60}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(waits, want) {
		t.Fatalf("backoff %v, want %v", waits, want)
	}
	waitFor(t, fk.IsConnected)
	fk.emit(&events.Connected{})
	seen := waitStatus(t, b, model.LoginConnected)
	if seen[0] != model.LoginDisconnected || !slices.Contains(seen, model.LoginConnecting) {
		t.Fatalf("statuses during the outage %v", seen)
	}
	if fk.count("ConnectContext") != 9 {
		t.Fatalf("dials %d", fk.count("ConnectContext"))
	}

	// Connected again: the next drop starts over at 1 s.
	fk.setConnected(false)
	fk.emit(&events.Disconnected{})
	if d := sl.next(t); d != time.Second {
		t.Fatalf("backoff not reset: %v", d)
	}
	sl.release <- struct{}{}
	waitFor(t, fk.IsConnected)

	// Drops reported while a redial is already pending are coalesced into
	// one more redial.
	fk.setConnected(false)
	fk.emit(&events.Disconnected{})
	if d := sl.next(t); d != 2*time.Second {
		t.Fatalf("wait after the second drop %v", d)
	}
	b.connectionLost()
	b.connectionLost()
	sl.release <- struct{}{}
	sl.next(t) // the one pending drop
	sl.release <- struct{}{}
	select {
	case d := <-sl.waits:
		t.Fatalf("extra redial after %v", d)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestConnectionEvents(t *testing.T) {
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	now := t0
	b.now = func() time.Time { return now }
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)

	// Keepalives failing: Connecting, Connected again once restored.
	fk.emit(&events.KeepAliveTimeout{ErrorCount: 1, LastSuccess: now.Add(-time.Minute)})
	fk.emit(&events.KeepAliveRestored{})
	if got := statuses(b); !slices.Equal(got, []model.LoginStatus{model.LoginConnecting, model.LoginConnected}) {
		t.Fatalf("keepalive statuses %v", got)
	}
	if fk.count("Disconnect") != 0 {
		t.Fatal("short keepalive failure redialled")
	}
	// Two consecutive misses on a socket that still claims to be up.
	last := now.Add(-65 * time.Second)
	fk.emit(&events.KeepAliveTimeout{ErrorCount: 1, LastSuccess: last})
	fk.emit(&events.KeepAliveTimeout{ErrorCount: 2, LastSuccess: last})
	if d := sl.next(t); d != time.Second {
		t.Fatalf("redial wait %v", d)
	}
	if fk.count("Disconnect") != 1 || fk.IsConnected() {
		t.Fatal("dead socket kept")
	}
	fk.emit(&events.KeepAliveRestored{})
	if b.connStatus() != model.LoginDisconnected {
		t.Fatal("stale keepalive restored a disconnected socket")
	}
	sl.release <- struct{}{}
	waitFor(t, fk.IsConnected)
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)

	// A connect failure (server-side, not logged out) redials too.
	fk.setConnected(false)
	fk.emit(&events.ConnectFailure{Reason: events.ConnectFailureServiceUnavailable})
	if d := sl.next(t); d != time.Second {
		t.Fatalf("connect failure wait %v", d)
	}
	sl.release <- struct{}{}
	waitFor(t, fk.IsConnected)

	// Another client took the session: no fight over it, but no silent
	// offline either (L6): a clear error the user can retry.
	drain(b)
	fk.emit(&events.StreamReplaced{})
	evs := drain(b)
	if len(evs) != 1 || evs[0].Type != model.EventStatus || evs[0].Status != model.LoginError || evs[0].Error != errStreamReplaced {
		t.Fatalf("stream replaced events %+v", evs)
	}
	// Unrelated events are not connection events.
	if b.handleConnEvent(&events.PushNameSetting{}) {
		t.Fatal("push name taken for a connection event")
	}
}

func TestKeepAliveDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, fk := newPairedFake(t)
		fk.emit(&events.Connected{})
		waitStatus(t, b, model.LoginConnected)

		// A reply to the next ping cancels the pending redial.
		miss := func() {
			fk.emit(&events.KeepAliveTimeout{ErrorCount: 1, LastSuccess: time.Now().Add(-35 * time.Second)})
		}
		miss()
		time.Sleep(25 * time.Second)
		fk.emit(&events.KeepAliveRestored{})
		time.Sleep(keepAliveMaxFail)
		if fk.count("Disconnect") != 0 || b.connStatus() != model.LoginConnected {
			t.Fatal("restored connection dropped")
		}

		// No second event arrives. The deadline is measured from the
		// last success, not from the first timeout.
		last := time.Now().Add(-35 * time.Second)
		miss()
		time.Sleep(keepAliveMaxFail - 35*time.Second + reconnectMin)
		synctest.Wait()
		if fk.count("Disconnect") != 1 || fk.count("ConnectContext") != 1 {
			t.Fatal("stalled connection was not replaced exactly once")
		}
		fk.emit(&events.Connected{})
		waitStatus(t, b, model.LoginConnected)

		// A delayed failure for the old socket cannot drop the new one.
		fk.emit(&events.KeepAliveTimeout{ErrorCount: 2, LastSuccess: last})
		synctest.Wait()
		if fk.count("Disconnect") != 1 || b.connStatus() != model.LoginConnected {
			t.Fatal("stale timeout replaced a healthy socket")
		}

		// Losing the session to another client must cancel the timer.
		time.Sleep(35 * time.Second)
		miss()
		fk.emit(&events.StreamReplaced{})
		time.Sleep(keepAliveMaxFail)
		if fk.count("ConnectContext") != 1 || fk.count("Disconnect") != 1 {
			t.Fatal("redialled after the session was replaced")
		}
	})
}

func TestSupervisorEdges(t *testing.T) {
	// ErrAlreadyConnected counts as connected.
	b, fk := newPairedFake(t)
	fk.setConnected(false)
	fk.connect = func(context.Context) error { return whatsmeow.ErrAlreadyConnected }
	sl := newStepSleep(b)
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
	select {
	case d := <-sl.waits:
		t.Fatalf("retried an established connection after %v", d)
	case <-time.After(20 * time.Millisecond):
	}

	// Close during a dial stops the supervisor without a retry.
	b2, fk2 := newPairedFake(t)
	fk2.setConnected(false)
	dialing := make(chan struct{})
	fk2.connect = func(ctx context.Context) error {
		close(dialing)
		<-ctx.Done()
		return ctx.Err()
	}
	if err := b2.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-dialing
	if err := b2.Close(); err != nil {
		t.Fatal(err)
	}
	// Close during the backoff wait, and a supervisor never starts after.
	b3, fk3 := newPairedFake(t)
	fk3.setConnected(false)
	fk3.connect = func(context.Context) error { return errors.New("down") }
	sl3 := newStepSleep(b3)
	if err := b3.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	sl3.next(t)
	if err := b3.Close(); err != nil {
		t.Fatal(err)
	}
	b3.conn.mu.Lock()
	b3.conn.cancel = nil // as if none had run
	b3.conn.mu.Unlock()
	b3.startSupervisor(b3.cur(), true)
	b3.conn.mu.Lock()
	started := b3.conn.cancel != nil
	b3.conn.mu.Unlock()
	if started {
		t.Fatal("supervisor started after Close")
	}
	b3.connectionLost() // no supervisor: nothing to wake

	// Close while waiting for a drop.
	b4, _ := newPairedFake(t)
	if err := b4.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := b4.Close(); err != nil {
		t.Fatal(err)
	}
	// The wait itself sees the cancellation (no step sleep here).
	b5, fk5 := newPairedFake(t)
	fk5.setConnected(false)
	fk5.connect = func(context.Context) error { return errors.New("down") }
	b5.sleep = func(ctx context.Context, d time.Duration) bool {
		b5.cancel()
		return sleepCtx(ctx, d)
	}
	if err := b5.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return b5.ctx.Err() != nil })
	b5.connWG.Wait()
}

// The QR flow ends on timeout; Login then starts a fresh one (M1 review:
// the timeout was never re-armed).
func TestQRTimeoutThenRetry(t *testing.T) {
	fk := newFakeWA()
	b, _ := newFakeBackend(t, fk)
	var flows []chan whatsmeow.QRChannelItem
	fk.qr = func(context.Context) (<-chan whatsmeow.QRChannelItem, error) {
		ch := make(chan whatsmeow.QRChannelItem, 4)
		flows = append(flows, ch)
		return ch, nil
	}
	ctx := context.Background()
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	flows[0] <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "c1"}
	flows[0] <- whatsmeow.QRChannelTimeout
	close(flows[0])
	waitTasks(b)
	evs := drain(b)
	if len(evs) != 2 || evs[0].QR != "c1" || evs[1].Status != model.LoginTimeout {
		t.Fatalf("first flow %+v", evs)
	}
	// Try again: a new channel, a new code.
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if len(flows) != 2 {
		t.Fatalf("flows %d", len(flows))
	}
	// A phone without multi-device scanning is not the end of the flow.
	flows[1] <- whatsmeow.QRChannelScannedWithoutMultidevice
	flows[1] <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "c2"}
	// A failure ends it: the consumer stops reading and cancels the flow.
	flows[1] <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventError, Error: errors.New("passkey failed")}
	waitTasks(b)
	evs = drain(b)
	if len(evs) != 2 || evs[0].QR != "c2" || evs[1].Status != model.LoginError {
		t.Fatalf("second flow %+v", evs)
	}
	if err := b.Login(ctx); err != nil || len(flows) != 3 {
		t.Fatalf("retry after error: %v flows %d", err, len(flows))
	}

	// No network at all: the attempt reports error and returns it.
	off := newFakeWA()
	ob, _ := newFakeBackend(t, off)
	off.connect = func(context.Context) error { return errors.New("no network") }
	if err := ob.Login(ctx); err == nil {
		t.Fatal("offline QR login succeeded")
	}
	if got := statuses(ob); !slices.Equal(got, []model.LoginStatus{model.LoginError}) {
		t.Fatalf("offline QR statuses %v", got)
	}
	off.connect = nil
	off.qr = func(context.Context) (<-chan whatsmeow.QRChannelItem, error) { return nil, errors.New("qr refused") }
	if err := ob.Login(ctx); err == nil {
		t.Fatal("QR channel error swallowed")
	}
	if got := statuses(ob); !slices.Equal(got, []model.LoginStatus{model.LoginError}) {
		t.Fatalf("QR channel error statuses %v", got)
	}
}

// accountFiles lays out a config and cache directory with the account's
// files, unrelated files and symlinks pointing outside; it returns the
// paths that must survive a wipe.
func accountFiles(t *testing.T, p paths, outside string) (gone, kept []string) {
	t.Helper()
	write := func(path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	// data.db-wal/-shm are recreated by the fresh store: other companions
	// show the prefix match.
	for _, n := range []string{"session.db-journal", "session.db-shm", "data.db-journal", "data.db.bak"} {
		write(filepath.Join(p.config, n))
		gone = append(gone, filepath.Join(p.config, n))
	}
	for _, d := range []string{"images", "avatars", "thumbs", "media"} {
		write(filepath.Join(p.cache, d, "f"))
		gone = append(gone, filepath.Join(p.cache, d))
	}
	// Outside targets reached through symlinks stay.
	write(filepath.Join(outside, "photos", "keep.jpg"))
	write(filepath.Join(outside, "notes.txt"))
	link(filepath.Join(outside, "photos"), filepath.Join(p.cache, "media", "linked-dir"))
	link(filepath.Join(outside, "notes.txt"), filepath.Join(p.config, "data.db-link"))
	gone = append(gone, filepath.Join(p.config, "data.db-link"))
	kept = append(kept, filepath.Join(outside, "photos", "keep.jpg"), filepath.Join(outside, "notes.txt"))
	// Not account data.
	for _, n := range []string{"settings.json", "app_settings.json", "custom.css"} {
		write(filepath.Join(p.config, n))
		kept = append(kept, filepath.Join(p.config, n))
	}
	write(filepath.Join(p.config, "data.db.d", "inner")) // a directory named like a database
	write(filepath.Join(p.cache, "assets", "wallpaper.png"))
	write(filepath.Join(p.cache, "fake", "default", "avatars", "a.png"))
	kept = append(kept, filepath.Join(p.config, "data.db.d", "inner"), filepath.Join(p.cache, "assets", "wallpaper.png"),
		filepath.Join(p.cache, "fake", "default", "avatars", "a.png"))
	return gone, kept
}

func checkWiped(t *testing.T, gone, kept []string) {
	t.Helper()
	for _, p := range gone {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s survived the wipe (%v)", p, err)
		}
	}
	for _, p := range kept {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s removed: %v", p, err)
		}
	}
}

// Review focus 2: logging out wipes the account, and the next login in the
// same process starts from a fresh QR with nothing of the old account.
func TestLogoutWipesAndRestartsQR(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	fk.emit(&events.Connected{})
	fk.emit(msgEvent(dm, dm, "m1", false, t0, text("old account")))
	fk.emit(msgEvent("222@lid", "222@lid", "m2", false, t0, text("lid chat")))
	b.SetActiveChat(dm)
	b.avatarMu.Lock()
	b.avatarNone["x@s.whatsapp.net"] = true
	b.avatarFailed["y@s.whatsapp.net"] = t0
	b.avatarMu.Unlock()
	waitTasks(b)
	outside := t.TempDir()
	gone, kept := accountFiles(t, b.paths, outside)
	gone = append(gone, b.paths.session+"-wal")
	if err := os.WriteFile(b.paths.session+"-wal", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldStore := b.st()

	next := newFakeWA()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if fk.count("Logout") != 1 || fk.handlerCount() != 0 || fk.IsConnected() {
		t.Fatalf("old client: unlink %d handlers %d connected %v", fk.count("Logout"), fk.handlerCount(), fk.IsConnected())
	}
	if next.handlerCount() != 1 || b.client() != next || b.st() == oldStore {
		t.Fatal("new session not attached")
	}
	checkWiped(t, gone, kept)
	for _, f := range []string{b.paths.session, b.paths.data} {
		if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s not recreated private: %v", f, err)
		}
	}
	evs := drain(b)
	if lo := ofType(evs, model.EventLoggedOut); len(lo) != 1 {
		t.Fatalf("logout events %+v", evs)
	}
	if chats, err := b.ListChats(ctx); err != nil || len(chats) != 0 {
		t.Fatalf("old chats after logout: %+v %v", chats, err)
	}
	if msgs, err := b.FetchMessages(ctx, dm, 10, nil); err != nil || len(msgs) != 0 {
		t.Fatalf("old messages after logout: %+v %v", msgs, err)
	}
	b.chatMu.Lock()
	caches := len(b.lidChats) + len(b.kindKnown) + len(b.parents)
	b.chatMu.Unlock()
	b.avatarMu.Lock()
	avatars := len(b.avatarNone) + len(b.avatarFailed) + len(b.avatarRetry) + len(b.avatarFetching)
	b.avatarMu.Unlock()
	if caches != 0 || avatars != 0 || b.isActiveChat(dm) || b.connStatus() != "" {
		t.Fatalf("old state kept: chat caches %d avatars %d active %v conn %q", caches, avatars, b.isActiveChat(dm), b.connStatus())
	}
	// The old client is detached: its late events are not stored.
	fk.emit(msgEvent(dm, dm, "late", false, t0, text("late")))
	if chats, _ := b.ListChats(ctx); len(chats) != 0 {
		t.Fatal("old client still feeds the store")
	}

	// Log in again: a fresh QR flow on the new client.
	next.qr = func(context.Context) (<-chan whatsmeow.QRChannelItem, error) {
		ch := make(chan whatsmeow.QRChannelItem, 1)
		ch <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "fresh"}
		return ch, nil
	}
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return next.count("GetQRChannel") == 1 })
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventQR && ev.QR == "fresh" {
				if fk.count("GetQRChannel") != 0 {
					t.Fatal("QR asked of the old client")
				}
				return
			}
		case <-deadline:
			t.Fatal("no fresh QR after logout")
		}
	}
}

func TestLogoutWhileOffline(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.setConnected(false)
	fk.connect = func(context.Context) error { return errors.New("offline") }
	fk.logout = func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("unlink without a deadline")
		}
		return whatsmeow.ErrNotConnected
	}
	sl := newStepSleep(b)
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	sl.next(t) // the supervisor is waiting to retry
	outside := t.TempDir()
	gone, kept := accountFiles(t, b.paths, outside)
	next := newFakeWA()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }

	logoutErr := b.Logout(context.Background())
	if logoutErr == nil {
		t.Fatal("offline logout should report the failed unlink")
	}
	if !errors.Is(logoutErr, model.ErrDeviceUnlinkFailed) {
		t.Fatalf("offline logout error %v must wrap ErrDeviceUnlinkFailed", logoutErr)
	}
	checkWiped(t, gone, kept)
	dials := fk.count("ConnectContext")
	b.conn.mu.Lock()
	running := b.conn.cancel != nil
	b.conn.mu.Unlock()
	if running {
		t.Fatal("old supervisor still running")
	}
	time.Sleep(10 * time.Millisecond)
	if fk.count("ConnectContext") != dials {
		t.Fatal("old client redialled after logout")
	}
	if lo := ofType(drain(b), model.EventLoggedOut); len(lo) != 1 {
		t.Fatal("offline logout not announced")
	}
}

// Unlinked from the phone: whatsmeow reports LoggedOut and the backend
// wipes and resets like a local logout.
func TestRemoteLogout(t *testing.T) {
	b, fk := newPairedFake(t)
	next := newFakeWA()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	fk.emit(msgEvent(dm, dm, "m1", false, t0, text("hi")))
	old := b.sess.Load()
	fk.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
	waitFor(t, func() bool { return b.client() == next })
	b.connWG.Wait()
	if fk.count("Logout") != 0 {
		t.Fatal("remote logout sent an unlink")
	}
	if lo := ofType(drain(b), model.EventLoggedOut); len(lo) != 1 {
		t.Fatal("remote logout not announced")
	}
	if chats, _ := b.ListChats(context.Background()); len(chats) != 0 {
		t.Fatal("chats kept after remote logout")
	}
	// A stale report for the replaced session does nothing.
	b.remoteLogout(old)
	b.connWG.Wait()
	if b.client() != next || len(drain(b)) != 0 {
		t.Fatal("stale remote logout reset the new session")
	}
	// Nor does one while closing.
	markClosing(b)
	b.remoteLogout(b.sess.Load())
	b.connWG.Wait()
	b2, fk2 := newPairedFake(t)
	b2.loginMu.Lock()
	fk2.emit(&events.LoggedOut{})
	markClosing(b2)
	b2.loginMu.Unlock()
	b2.connWG.Wait()
	if b2.client() != fk2 {
		t.Fatal("remote logout ran while closing")
	}
}

func TestResetSessionFailures(t *testing.T) {
	// The fresh session cannot be opened: error status, no client.
	b, _ := newPairedFake(t)
	b.newSession = func() (*session, error) { return &session{}, errors.New("disk full") }
	if err := b.Logout(context.Background()); err == nil {
		t.Fatal("failed reset reported success")
	}
	if got := statuses(b); !slices.Equal(got, []model.LoginStatus{model.LoginError}) {
		t.Fatalf("statuses %v", got)
	}
	if err := b.Login(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Login without a session: %v", err)
	}

	// The wipe fails: the new session is not opened over the old files.
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	b2, _ := newPairedFake(t)
	opened := false
	b2.newSession = func() (*session, error) { opened = true; return nil, nil }
	images := filepath.Join(b2.paths.cache, "images")
	if err := os.MkdirAll(filepath.Join(images, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(images, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(images, 0o700) })
	if err := b2.Logout(context.Background()); err == nil || opened {
		t.Fatalf("wipe failure: err %v opened %v", err, opened)
	}

	// Close got in during the reset: no new session.
	b3, _ := newPairedFake(t)
	b3.loginMu.Lock()
	markClosing(b3)
	err := b3.resetSession()
	b3.loginMu.Unlock()
	if !errors.Is(err, ErrClosed) || b3.client() != nil {
		t.Fatalf("reset while closing: %v", err)
	}
}

func TestWipeAccountDataErrors(t *testing.T) {
	dir := t.TempDir()
	// A config "directory" that is a file: listing fails, the cache is still wiped.
	cfg := filepath.Join(dir, "cfg")
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "cache")
	if err := os.MkdirAll(filepath.Join(cache, "thumbs"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := paths{config: cfg, cache: cache}
	if err := p.wipeAccountData(); err == nil {
		t.Fatal("unlistable config dir not reported")
	}
	if _, err := os.Stat(filepath.Join(cache, "thumbs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache not wiped after a config error")
	}
	// Nothing there at all is fine.
	missing := paths{config: filepath.Join(dir, "none"), cache: filepath.Join(dir, "none2")}
	if err := missing.wipeAccountData(); err != nil {
		t.Fatalf("wipe of missing dirs: %v", err)
	}
	// A database file that cannot be removed (read-only config dir).
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ro, "data.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if err := (paths{config: ro, cache: missing.cache}).wipeAccountData(); err == nil {
		t.Fatal("undeletable database not reported")
	}
}

// Background work queued for a session that has ended never runs against
// the next one.
func TestStaleWorkDropped(t *testing.T) {
	b, _ := newPairedFake(t)
	ran := make(chan struct{}, 1)
	b.sessGate.Lock()
	if !b.startBackground(func() { ran <- struct{}{} }) {
		b.sessGate.Unlock()
		t.Fatal("task refused")
	}
	b.sess.Store(&session{store: b.st(), wa: b.client()}) // what a Logout does
	b.sessGate.Unlock()
	b.tasks.Wait()
	select {
	case <-ran:
		t.Fatal("task of the ended session ran")
	default:
	}
	// An avatar request cleared by the reset is not fetched.
	fetched := false
	b.fetchAvatar = func(context.Context, string) (string, error) { fetched = true; return "", nil }
	b.fetchAvatarNow("gone@s.whatsapp.net")
	if fetched {
		t.Fatal("cleared avatar request fetched")
	}
}

func TestResetEdges(t *testing.T) {
	// A remote logout whose reset fails is logged; the UI gets the error.
	b, fk := newPairedFake(t)
	b.newSession = func() (*session, error) { return &session{}, errors.New("disk full") }
	fk.emit(&events.LoggedOut{})
	waitFor(t, func() bool { return b.client() == nil })
	b.connWG.Wait()
	if got := statuses(b); !slices.Equal(got, []model.LoginStatus{model.LoginError}) {
		t.Fatalf("statuses %v", got)
	}

	// A reset with a QR flow still marked running cancels it.
	b2, _ := newPairedFake(t)
	b2.newSession = func() (*session, error) { return b2.openTestSession(newFakeWA()) }
	cancelled := false
	b2.lifecycleMu.Lock()
	b2.loginCancel, b2.qrRunning = func() { cancelled = true }, true
	b2.lifecycleMu.Unlock()
	if err := b2.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	b2.lifecycleMu.Lock()
	running := b2.qrRunning
	b2.lifecycleMu.Unlock()
	if !cancelled || running {
		t.Fatalf("QR flow cancelled %v running %v", cancelled, running)
	}

	// Repeated connection states are published once.
	b2.setConn(model.LoginConnecting)
	b2.setConn(model.LoginConnecting)
	if got := statuses(b2); !slices.Equal(got, []model.LoginStatus{model.LoginConnecting}) {
		t.Fatalf("repeated status %v", got)
	}
}

// eventsAfterLogout returns the events published after EventLoggedOut.
func eventsAfterLogout(t *testing.T, evs []model.Event) []model.Event {
	t.Helper()
	for i, ev := range evs {
		if ev.Type == model.EventLoggedOut {
			return evs[i+1:]
		}
	}
	t.Fatalf("no EventLoggedOut in %+v", evs)
	return nil
}

// Review fix 1: operations in flight when Logout starts are cancelled and
// finish on the old session before it is wiped; nothing of theirs reaches
// the fresh session.
func TestOperationsStraddlingLogout(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	img := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(img, testPNG(t, 4, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	// A media send blocked in its upload, a download blocked in the
	// network, an avatar refresh blocked on the server.
	stored := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/png"), DirectPath: proto.String("/x"), MediaKey: []byte{1}}}
	b.handleEvent(msgEvent(dm, dm, "in1", false, t0, stored))
	blocked := make(chan string, 3)
	// Each answers late, after Logout cancelled it, and the transfers
	// even succeed: what they store must not reach the next session.
	late := func(ctx context.Context) {
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
	}
	fk.upload = func(ctx context.Context, data []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		blocked <- "upload"
		late(ctx)
		return whatsmeow.UploadResponse{URL: "https://mmg.example/u", DirectPath: "/u", MediaKey: []byte{9},
			FileEncSHA256: []byte{8}, FileSHA256: []byte{7}, FileLength: uint64(len(data))}, nil
	}
	png := testPNG(t, 2, 2)
	fk.download = func(ctx context.Context, _ whatsmeow.DownloadableMessage) ([]byte, error) {
		blocked <- "download"
		late(ctx)
		return png, nil
	}
	fk.downloadPath = func(ctx context.Context, _ string) ([]byte, error) {
		blocked <- "download"
		late(ctx)
		return png, nil
	}
	fk.picture = func(ctx context.Context, _ types.JID, _ *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
		blocked <- "avatar"
		late(ctx)
		return nil, ctx.Err()
	}
	type result struct {
		op  string
		err error
	}
	errs := make(chan result, 3)
	go func() {
		_, err := b.Send(ctx, dm, Outgoing{Kind: OutImage, Path: img, Mime: "image/png"})
		errs <- result{"send", err}
	}()
	go func() { _, err := b.DownloadMedia(ctx, dm, "in1"); errs <- result{"download", err} }()
	go func() { _, err := b.RefreshAvatar(ctx, dm); errs <- result{"avatar", err} }()
	for range 3 {
		select {
		case <-blocked:
		case <-time.After(5 * time.Second):
			t.Fatal("operations never reached the network")
		}
	}
	next := newFakeWA()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case r := <-errs:
			// Late successes land in the old session, wiped below.
			t.Logf("%s: %v", r.op, r.err)
		case <-time.After(5 * time.Second):
			t.Fatal("operation still running after Logout")
		}
	}
	if chats, _ := b.ListChats(ctx); len(chats) != 0 {
		t.Fatalf("old chats in the new session: %+v", chats)
	}
	if msgs, _ := b.FetchMessages(ctx, dm, 10, nil); len(msgs) != 0 {
		t.Fatalf("old messages in the new session: %+v", msgs)
	}
	for _, d := range accountCacheDirs {
		if files, _ := os.ReadDir(filepath.Join(b.paths.cache, d)); len(files) != 0 {
			t.Fatalf("cache/%s has old files: %v", d, files)
		}
	}
	for _, ev := range eventsAfterLogout(t, drain(b)) {
		if ev.Type != model.EventStatus || ev.Status.IsConnection() {
			t.Fatalf("old account's event after logout: %+v", ev)
		}
	}
	// The old client was not used after the reset; the new one not at all.
	if next.count("Upload")+next.count("Download")+next.count("GetProfilePictureInfo") != 0 {
		t.Fatal("a stale operation used the new client")
	}
}

func TestOperationsRefusedOnEndedSession(t *testing.T) {
	b, _ := newPairedFake(t)
	ctx := context.Background()
	b.cur().end()
	if _, err := b.ListChats(ctx); !errors.Is(err, ErrNotReady) {
		t.Fatalf("ListChats on an ended session: %v", err)
	}
	if p := b.CachedImagePath("x"); p != "" {
		t.Fatalf("CachedImagePath on an ended session: %q", p)
	}
	if err := b.AnswerCall(""); !errors.Is(err, ErrNotReady) {
		t.Fatalf("AnswerCall on an ended session: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ListChats(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx: %v", err)
	}
	markClosing(b)
	if _, err := b.ListChats(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("closing: %v", err)
	}
	// A failed reset leaves an ended session: operations refuse, nothing panics.
	b2, _ := newPairedFake(t)
	b2.newSession = func() (*session, error) { return nil, errors.New("disk full") }
	_ = b2.Logout(ctx)
	if _, err := b2.ListChats(ctx); !errors.Is(err, ErrNotReady) {
		t.Fatalf("ListChats after a failed reset: %v", err)
	}
	// Nested operations register again.
	b3, _ := newPairedFake(t)
	_, done1, err1 := b3.op(ctx)
	_, done2, err2 := b3.op(ctx)
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	done2()
	done1()
}

func TestDrainWarnsOnSlowOperations(t *testing.T) {
	old := drainWarnAfter
	drainWarnAfter = time.Millisecond
	t.Cleanup(func() { drainWarnAfter = old })
	s := &session{}
	s.ops.Add(1)
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.ops.Done()
	}()
	rl := &recLog{}
	if !s.drain(rl) {
		t.Fatal("drain gave up on an operation that returned")
	}
	if !rl.has("WARN", "waiting for cancelled operations") {
		t.Fatalf("no warning logged: %v", rl.lines)
	}
	// A fast drain logs nothing.
	drainWarnAfter = time.Hour
	quiet := &recLog{}
	if !(&session{}).drain(quiet) || len(quiet.lines) != 0 {
		t.Fatalf("fast drain logged %v", quiet.lines)
	}
}

// Controller addition: an operation ignoring its cancellation cannot hold
// up Logout forever; drain gives up after the cap with an error logged.
func TestDrainGivesUpAfterCap(t *testing.T) {
	oldWarn, oldCap := drainWarnAfter, drainGiveUpAfter
	drainWarnAfter, drainGiveUpAfter = time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { drainWarnAfter, drainGiveUpAfter = oldWarn, oldCap })
	s := &session{}
	s.ops.Add(1)
	t.Cleanup(s.ops.Done)
	rl := &recLog{}
	start := time.Now()
	if s.drain(rl) {
		t.Fatal("drain reported done with an operation still running")
	}
	if d := time.Since(start); d < 30*time.Millisecond || d > 5*time.Second {
		t.Fatalf("gave up after %v", d)
	}
	if !rl.has("WARN", "waiting") || !rl.has("ERROR", "logging out without them") {
		t.Fatalf("log %v", rl.lines)
	}
}

// Logout completes despite a stuck operation once the cap passes, but it
// cannot open the next session under it: the straggler resolves the old,
// ended session (closed stores) and the next account's store stays empty.
// The UI is cleared and told to restart; Login repeats that.
func TestLogoutProceedsPastStuckOperation(t *testing.T) {
	oldWarn, oldCap := drainWarnAfter, drainGiveUpAfter
	drainWarnAfter, drainGiveUpAfter = time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { drainWarnAfter, drainGiveUpAfter = oldWarn, oldCap })
	b, _ := newPairedFake(t)
	rl := &recLog{}
	b.log = rl
	old := b.cur()
	_, opDone, err := b.op(context.Background()) // never returns before Logout
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opDone)
	opened := 0
	b.newSession = func() (*session, error) {
		opened++
		return b.openTestSession(newFakeWA().pair())
	}
	if _, err := os.Stat(b.paths.data); err != nil {
		t.Fatalf("no data db before logout: %v", err)
	}
	drain(b)
	done := make(chan error, 1)
	go func() { done <- b.Logout(context.Background()) }()
	select {
	case err := <-done:
		if !errors.Is(err, errOpsStuck) {
			t.Fatalf("Logout: %v, want errOpsStuck", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Logout hung on a stuck operation")
	}
	if opened != 0 || b.cur() != old || !old.isClosed() {
		t.Fatalf("opened %d next sessions; old current %v closed %v", opened, b.cur() == old, old.isClosed())
	}
	if !rl.has("ERROR", "logging out without them") {
		t.Fatalf("log %v", rl.lines)
	}
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventLoggedOut || evs[1].Status != model.LoginError || evs[1].Error != errRestartNeeded {
		t.Fatalf("events %+v", evs)
	}
	// The straggler writes through the current session: closed stores.
	if err := b.st().SaveMessage(model.Message{ID: "late", ChatID: dm, At: time.Now()}); !errors.Is(err, store.ErrClosed) {
		t.Fatalf("straggler write: %v", err)
	}
	if err := b.st().TouchChat(dm, "late", time.Now(), true); !errors.Is(err, store.ErrClosed) {
		t.Fatalf("straggler touch: %v", err)
	}
	// New operations are refused; Login says a restart is needed and
	// opens nothing either.
	if _, _, err := b.op(context.Background()); !errors.Is(err, errSessionEnded) {
		t.Fatalf("op after stuck logout: %v", err)
	}
	if err := b.Login(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Login: %v", err)
	}
	if evs := drain(b); len(evs) != 1 || evs[0].Error != errRestartNeeded {
		t.Fatalf("Login events %+v", evs)
	}
	if opened != 0 {
		t.Fatalf("Login opened a session")
	}
	// The account's files are wiped all the same.
	if _, err := os.Stat(b.paths.data); !os.IsNotExist(err) {
		t.Fatalf("data db survived: %v", err)
	}
}

// Review fix 2: a Connected from the old client while Logout runs cannot
// leave a supervisor on it; the new session's own Connected starts one.
func TestNoStraySupervisorAcrossLogout(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.emit(&events.Connected{})
	waitTasks(b)
	// The old client reports Connected inside the reset's window (after
	// the session ended, before its handler is removed) and once more
	// after.
	setClient(b, raceWA{fakeWA: fk, before: func() { fk.emit(&events.Connected{}) }})
	next := newFakeWA().pair()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	if err := b.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	fk.emit(&events.Connected{})
	b.conn.mu.Lock()
	stray := b.conn.cancel != nil
	b.conn.mu.Unlock()
	if stray || b.connStatus() != "" {
		t.Fatalf("supervisor after logout: running %v status %q", stray, b.connStatus())
	}
	// A supervisor cannot start for the ended session directly either.
	if b.startSupervisor(&session{wa: fk, closed: true}, true) {
		t.Fatal("supervisor started for an ended session")
	}
	// The new session's own Connected starts its supervisor.
	next.setConnected(true)
	next.emit(&events.Connected{})
	b.conn.mu.Lock()
	running := b.conn.cancel != nil
	b.conn.mu.Unlock()
	if !running || b.connStatus() != model.LoginConnected {
		t.Fatalf("new session supervisor running %v status %q", running, b.connStatus())
	}
}

// raceWA runs before just ahead of RemoveEventHandler.
type raceWA struct {
	*fakeWA
	before func()
}

func (r raceWA) RemoveEventHandler(id uint32) bool {
	if r.before != nil {
		r.before()
	}
	return r.fakeWA.RemoveEventHandler(id)
}

// Review fix 4: the QR flow is over before the UI hears of it, so an
// immediate Try again starts a new flow instead of being a no-op.
func TestTerminalQRStatusEndsFlowFirst(t *testing.T) {
	for _, item := range []whatsmeow.QRChannelItem{whatsmeow.QRChannelTimeout, whatsmeow.QRChannelClientOutdated} {
		fk := newFakeWA()
		b, _ := newFakeBackend(t, fk)
		fk.qr = func(context.Context) (<-chan whatsmeow.QRChannelItem, error) {
			ch := make(chan whatsmeow.QRChannelItem, 1)
			ch <- item
			return ch, nil // stays open: only the terminal item ends the flow
		}
		if err := b.Login(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitStatus(t, b, qrEventStatus(item))
		if err := b.Login(context.Background()); err != nil {
			t.Fatal(err)
		}
		if n := fk.count("GetQRChannel"); n != 2 {
			t.Fatalf("%s: Try again right after the status started %d flows", item.Event, n)
		}
	}
}

func qrEventStatus(item whatsmeow.QRChannelItem) model.LoginStatus {
	ev, _ := qrEvent(item)
	return ev.Status
}

// Review fix 5: a ban or an outdated client is a login error with a reason,
// not an endless "Connecting…"; Try again redials.
func TestConnectionRefused(t *testing.T) {
	b, fk := newPairedFake(t)
	sl := newStepSleep(b)
	fk.emit(&events.Connected{})
	waitStatus(t, b, model.LoginConnected)
	for _, c := range []struct {
		evt  any
		want string
	}{
		{&events.TemporaryBan{Code: events.TempBanSentToTooManyPeople, Expire: time.Hour}, "temporarily banned"},
		{&events.ClientOutdated{}, "Update the app"},
	} {
		fk.setConnected(false)
		fk.emit(c.evt)
		evs := ofType(drain(b), model.EventStatus)
		if len(evs) != 1 || evs[0].Status != model.LoginError || !strings.Contains(evs[0].Error, c.want) {
			t.Fatalf("%T: %+v", c.evt, evs)
		}
		select {
		case d := <-sl.waits:
			t.Fatalf("%T redialled after %v", c.evt, d)
		case <-time.After(20 * time.Millisecond):
		}
		// Try again: Login redials through the backoff.
		if err := b.Login(context.Background()); err != nil {
			t.Fatal(err)
		}
		sl.next(t)
		sl.release <- struct{}{}
		waitFor(t, fk.IsConnected)
		fk.emit(&events.Connected{})
		waitStatus(t, b, model.LoginConnected)
	}
}

// Review fix 6: a reset that cannot open the next session still clears the
// old account from the UI and says a restart is needed; Login repeats it.
func TestResetFailureClearsAndExplains(t *testing.T) {
	b, _ := newPairedFake(t)
	b.newSession = func() (*session, error) { return nil, errors.New("disk full") }
	if err := b.Logout(context.Background()); err == nil {
		t.Fatal("failed reset reported success")
	}
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventLoggedOut || evs[1].Status != model.LoginError || evs[1].Error != errRestartNeeded {
		t.Fatalf("events %+v", evs)
	}
	if err := b.Login(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Login: %v", err)
	}
	if evs := drain(b); len(evs) != 1 || evs[0].Error != errRestartNeeded {
		t.Fatalf("Login events %+v", evs)
	}
}

// Review fix 9: every cache subdirectory the store or the backend writes
// account data into is on the Logout wipe list.
func TestAccountCacheDirsCoverEveryWriter(t *testing.T) {
	wiped := map[string]bool{}
	for _, d := range accountCacheDirs {
		wiped[d] = true
	}
	// Backend-owned: every paths field under the cache directory.
	p, err := resolvePaths(Options{ConfigDir: "/c", CacheDir: "/k"})
	if err != nil {
		t.Fatal(err)
	}
	v := reflect.ValueOf(p)
	for i := range v.NumField() {
		path := v.Field(i).String()
		if filepath.Dir(path) == p.cache && !wiped[filepath.Base(path)] {
			t.Errorf("paths.%s (%s) is not wiped by Logout", v.Type().Field(i).Name, path)
		}
	}
	// Backend cache writes go through those fields only.
	re := regexp.MustCompile(`writeCacheFile\(([^,]+),`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			if arg := m[1]; arg != "b.paths.media" && arg != "b.paths.thumbs" && arg != "dir string" {
				t.Errorf("%s: cache write into %s: add its directory to accountCacheDirs", f, arg)
			}
		}
	}
	// Store-owned: every cacheSubdir("name").
	sub := regexp.MustCompile(`cacheSubdir\("([^"]+)"\)`)
	storeFiles, _ := filepath.Glob("../store/*.go")
	found := 0
	for _, f := range storeFiles {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range sub.FindAllStringSubmatch(string(src), -1) {
			found++
			if !wiped[m[1]] {
				t.Errorf("%s: store cache dir %q is not wiped by Logout", f, m[1])
			}
		}
	}
	if found == 0 {
		t.Fatal("no store cache directories found: the scan is broken")
	}
}

// Every public operation refuses an ended session (no nil store or client
// dereference, no write anywhere).
func TestEveryOperationRefusesEndedSession(t *testing.T) {
	b, _ := newPairedFake(t)
	b.cur().end()
	ctx := context.Background()
	errOf := func(_ any, err error) error { return err }
	ops := map[string]error{
		"GroupMembers":         errOf(b.GroupMembers(ctx, dm)),
		"SetTyping":            b.SetTyping(ctx, dm, true),
		"PlaceCall":            b.PlaceCall(ctx, dm),
		"PlaceVideoCall":       b.PlaceVideoCall(ctx, dm),
		"SetCallMuted":         b.SetCallMuted("", true),
		"SetCallCamera":        b.SetCallCamera("", true),
		"AnswerCall":           b.AnswerCall(""),
		"RejectCall":           b.RejectCall(""),
		"AudioDevices":         errOf(b.AudioDevices()),
		"SetAudioInput":        b.SetAudioInput("x"),
		"SetAudioOutput":       b.SetAudioOutput("x"),
		"CallHistory":          errOf(b.CallHistory(dm, 1)),
		"ListChats":            errOf(b.ListChats(ctx)),
		"Chat":                 errOf(b.Chat(ctx, dm)),
		"ListChannels":         errOf(b.ListChannels(ctx)),
		"MarkRead":             b.MarkRead(ctx, dm, []string{"x"}),
		"ToggleChatPin":        b.ToggleChatPin(ctx, dm, true),
		"ToggleChatArchive":    b.ToggleChatArchive(ctx, dm, true),
		"ToggleChatMute":       b.ToggleChatMute(ctx, dm, true),
		"SendChatPresence":     b.SendChatPresence(ctx, dm, types.ChatPresenceComposing, ""),
		"Communities":          errOf(b.Communities(ctx)),
		"CommunityDetails":     errOf(b.CommunityDetails(ctx, group)),
		"Self":                 errOf(b.Self(ctx)),
		"Contact":              errOf(b.Contact(ctx, dm)),
		"Contacts":             errOf(b.Contacts(ctx)),
		"Groups":               errOf(b.Groups(ctx)),
		"GroupInfo":            errOf(b.GroupInfo(ctx, group)),
		"Poll":                 errOf(b.Poll(dm, "p")),
		"SendPollVote":         b.SendPollVote(ctx, dm, "p", []string{"a"}),
		"FetchMessages":        errOf(b.FetchMessages(ctx, dm, 10, nil)),
		"SendText":             errOf(b.SendText(ctx, dm, "hi")),
		"Send":                 errOf(b.Send(ctx, dm, Outgoing{Kind: OutText, Text: "hi"})),
		"SendReaction":         b.SendReaction(ctx, dm, dm, "m", "👍"),
		"Reactions":            errOf(b.Reactions(dm, []string{"m"})),
		"PinnedMessages":       errOf(b.PinnedMessages(dm)),
		"PinMessage":           b.PinMessage(ctx, dm, "m", true),
		"SendContact":          errOf(b.SendContact(ctx, dm, "A", "+1")),
		"AvatarPath":           errOf(b.AvatarPath(ctx, dm)),
		"RefreshAvatar":        errOf(b.RefreshAvatar(ctx, dm)),
		"SelfAvatarPath":       errOf(b.SelfAvatarPath(ctx)),
		"DownloadMedia":        errOf(b.DownloadMedia(ctx, dm, "m")),
		"ThumbnailPath":        errOf(b.ThumbnailPath(dm, "m")),
		"LinkPreview":          errOf(b.LinkPreview(dm, "m")),
		"LinkPreviewImagePath": errOf(b.LinkPreviewImagePath(ctx, dm, "m")),
		"SaveImageTo":          b.SaveImageTo(ctx, dm, "m", filepath.Join(t.TempDir(), "x.png")),
		"RefreshGroups":        b.RefreshGroups(ctx),
		"MuteChatFor":          b.MuteChatFor(ctx, dm, time.Now().Add(time.Hour)),
	}
	for name, err := range ops {
		if !errors.Is(err, ErrNotReady) {
			t.Errorf("%s on an ended session: %v", name, err)
		}
	}
	if b.CachedImagePath("m") != "" || b.SuggestedFileName(dm, "m", "image/png") != "" || !reflect.DeepEqual(b.CurrentCall(), model.Call{State: "idle"}) {
		t.Error("string/struct operations answered on an ended session")
	}
}
