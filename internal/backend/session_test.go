package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types/events"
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
	// Failing for longer than keepAliveMaxFail: the dead socket is dropped
	// and redialled.
	fk.emit(&events.KeepAliveTimeout{ErrorCount: 9, LastSuccess: now.Add(-keepAliveMaxFail - time.Second)})
	if fk.count("Disconnect") != 1 {
		t.Fatal("dead socket kept")
	}
	if d := sl.next(t); d != time.Second {
		t.Fatalf("redial wait %v", d)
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

	// Another client took the session: offline, no fight over it.
	drain(b)
	fk.emit(&events.StreamReplaced{})
	if got := statuses(b); !slices.Equal(got, []model.LoginStatus{model.LoginDisconnected}) {
		t.Fatalf("stream replaced statuses %v", got)
	}
	// Unrelated events are not connection events.
	if b.handleConnEvent(&events.PushNameSetting{}) {
		t.Fatal("push name taken for a connection event")
	}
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
	b3.startSupervisor(fk3, true)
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

	if err := b.Logout(context.Background()); err != nil {
		t.Fatalf("offline logout: %v", err)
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
