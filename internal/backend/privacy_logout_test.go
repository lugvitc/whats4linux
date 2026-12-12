package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// M5 integration (privacy TOCTOU): a logout's stopPrivacySync waits for a
// phone change being written; once it returned, the old account's worker
// writes nothing. privacyBeforeWrite holds the worker between its epoch
// check and its write while stopPrivacySync runs on another goroutine;
// were the check and the write not under privacy.mu, the stop would finish
// first and the write land after it.
func TestPrivacyWriteNotAfterLogoutStop(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := m6sTestPrivacy(t)
	setLocalReadReceipts(t, true)
	stopped := make(chan any, 1)
	privacyBeforeWrite = func() {
		go func() {
			b.stopPrivacySync()
			stopped <- rrStored() // the value the moment the stop returned
		}()
		select {
		case v := <-stopped: // the stop did not wait for us
			stopped <- v
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Cleanup(func() { privacyBeforeWrite = nil })
	b.privacy.mu.Lock()
	epoch, gen := b.privacy.epoch, b.privacy.saveGen
	b.privacy.mu.Unlock()
	b.applyPhonePrivacy(epoch, types.PrivacySettings{ReadReceipts: types.PrivacySettingNone}, gen)
	atStop := <-stopped
	if atStop != rrStored() {
		t.Fatalf("written after the stop returned: %v at stop, %v after", atStop, rrStored())
	}
	// The next worker of the ended epoch writes nothing.
	privacyBeforeWrite = nil
	if b.applyPhonePrivacy(epoch, types.PrivacySettings{ReadReceipts: types.PrivacySettingAll}, gen) || rrStored() != false {
		t.Fatalf("stale epoch wrote %v", rrStored())
	}
}

// snapCacheFailWA fails every cached (snapshot) privacy read; fresh
// fetches work.
type snapCacheFailWA struct{ *privacyWA }

func (w snapCacheFailWA) TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error) {
	if !ignoreCache {
		return nil, errors.New("cache read failed")
	}
	return w.privacyWA.TryFetchPrivacySettings(ctx, true)
}

// A failed cache snapshot no longer drops the phone's change: the server's
// values are read instead (one fresh fetch).
func TestPrivacySnapshotFailureReloads(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	setClient(b, snapCacheFailWA{pw})
	setLocalReadReceipts(t, true)
	pw.pmu.Lock()
	pw.p.ReadReceipts = types.PrivacySettingNone // changed on the phone
	pw.pmu.Unlock()
	privacyEventHook(b, b.cur(), &events.PrivacySettings{ReadReceiptsChanged: true})
	waitTasks(b)
	if rrStored() != false {
		t.Fatalf("phone change dropped: %v", rrStored())
	}
	pw.pmu.Lock()
	fresh := 0
	for _, ic := range pw.fetches {
		if ic {
			fresh++
		}
	}
	pw.pmu.Unlock()
	if fresh != 1 {
		t.Fatalf("%d fresh fetches, want 1", fresh)
	}
	// Not a trigger: other categories and events.
	privacyEventHook(b, b.cur(), &events.PrivacySettings{LastSeenChanged: true})
	privacyEventHook(b, b.cur(), &events.Connected{})
	waitTasks(b)
	pw.pmu.Lock()
	n := len(pw.fetches)
	pw.pmu.Unlock()
	if n != 1 {
		t.Fatalf("non-triggers fetched: %d", n)
	}
}

// Logging out forgets the account's read-receipt value (app_settings.json
// outlives accounts), so the next account fails closed until its own value
// is known; Close keeps it (same account on the next start).
func TestLogoutForgetsReadReceipts(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, fk := newPairedFake(t)
	ctx := context.Background()
	if err := settings.Update(func(m map[string]any) { m[keyReadReceipts] = true; m["theme"] = "dark" }); err != nil {
		t.Fatal(err)
	}
	next := newFakeWA()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok := settings.Snapshot()[keyReadReceipts]; ok {
		t.Fatalf("read receipts kept across accounts: %v", v)
	}
	if settings.Snapshot()["theme"] != "dark" {
		t.Fatal("other settings lost")
	}
	if readReceiptType() != types.ReceiptTypeReadSelf {
		t.Fatal("next account not fail-closed")
	}
	_ = fk
	// Nothing stored: a second forget is a no-op.
	b.forgetAccountPrivacy()

	// Close keeps the value.
	setLocalReadReceipts(t, true)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if rrStored() != true {
		t.Fatal("Close forgot the read-receipt value")
	}
}

// M5 review: the logout reset must fail closed even when deleting the value
// fails (an unwritable settings dir): the process-level override keeps
// receipts read-self and the value unknown until a server value for the new
// account is stored; block unknown is forgotten too.
func TestForgetPrivacyUnwritableSettings(t *testing.T) {
	path := m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	if err := settings.Update(func(m map[string]any) { m[keyReadReceipts] = true; m[keyBlockUnknown] = true }); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if settings.Update(func(m map[string]any) { m["probe"] = 1 }) == nil {
		t.Skip("settings dir still writable (running as root?)")
	}
	b.forgetAccountPrivacy() // the delete fails
	if rrStored() != true {
		t.Fatal("test setup: the value should still be in memory")
	}
	if readReceiptType() != types.ReceiptTypeReadSelf || readReceiptsStored() {
		t.Fatal("failed delete left receipts open")
	}
	// The new account's server value clears it (none here), once writable.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pw.pmu.Lock()
	pw.p.ReadReceipts = types.PrivacySettingNone
	pw.pmu.Unlock()
	if _, err := b.LoadSettings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rrStored() != false || rrForgotten.Load() || readReceiptType() != types.ReceiptTypeReadSelf {
		t.Fatalf("server value not stored: %v forgotten %v", rrStored(), rrForgotten.Load())
	}
	// And a phone change to "all" turns real receipts on again.
	pw.modelCache = true
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, types.PrivacySettingAll)
	waitFor(t, func() bool { return readReceiptType() == types.ReceiptTypeRead })
	waitPrivacyIdle(t, b)
}

// A successful forget deletes both values; the override stays until the
// server's value is stored by a load after it.
func TestForgetPrivacyDeletesBoth(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := m6sTestPrivacy(t)
	if err := settings.Update(func(m map[string]any) { m[keyReadReceipts] = true; m[keyBlockUnknown] = true }); err != nil {
		t.Fatal(err)
	}
	b.forgetAccountPrivacy()
	snap := settings.Snapshot()
	if _, ok := snap[keyReadReceipts]; ok {
		t.Fatal("read receipts kept")
	}
	if _, ok := snap[keyBlockUnknown]; ok {
		t.Fatal("block unknown kept")
	}
	if !rrForgotten.Load() {
		t.Fatal("override not set")
	}
	// A load after the forget (waiting on the lock meanwhile) stores the
	// new account's value and clears the override.
	settingsSvcMu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = b.LoadSettings(context.Background())
	}()
	time.Sleep(10 * time.Millisecond) // the load waits on the lock
	settingsSvcMu.Unlock()
	<-done
	if rrStored() != true || rrForgotten.Load() {
		t.Fatalf("load did not store the server value: %v", rrStored())
	}
}

// forgetAccountPrivacy never waits longer than forgetPrivacyWait for the
// settings lock (logout must not hang); the override still closes receipts.
func TestForgetPrivacyBoundedWait(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := m6sTestPrivacy(t)
	setLocalReadReceipts(t, true)
	old := forgetPrivacyWait
	forgetPrivacyWait = 50 * time.Millisecond
	t.Cleanup(func() { forgetPrivacyWait = old })
	settingsSvcMu.Lock()
	start := time.Now()
	b.forgetAccountPrivacy()
	took := time.Since(start)
	settingsSvcMu.Unlock()
	if took > time.Second {
		t.Fatalf("forget blocked %v", took)
	}
	if rrStored() != true || readReceiptType() != types.ReceiptTypeReadSelf {
		t.Fatal("skipped delete left receipts open")
	}
}

// Snapshot failures while a reload is pending or running coalesce: one
// worker, few fresh fetches, not one per event.
func TestPrivacySnapshotFailuresCoalesce(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	setClient(b, snapCacheFailWA{pw})
	settingsSvcMu.Lock() // hold the worker's first LoadSettings
	for range 20 {
		privacyEventHook(b, b.cur(), &events.PrivacySettings{ReadReceiptsChanged: true})
	}
	settingsSvcMu.Unlock()
	waitPrivacyIdle(t, b)
	waitTasks(b)
	pw.pmu.Lock()
	n := len(pw.fetches)
	pw.pmu.Unlock()
	if n < 1 || n > 2 {
		t.Fatalf("%d fresh fetches for 20 failures, want 1 or 2", n)
	}
}

// forgetDuringFetchWA logs out (forgetAccountPrivacy) while a privacy fetch
// of the old account is in flight.
type forgetDuringFetchWA struct {
	*privacyWA
	b *Backend
}

func (w forgetDuringFetchWA) TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error) {
	w.b.forgetAccountPrivacy() // the load holds settingsSvcMu: the forget times out
	return w.privacyWA.TryFetchPrivacySettings(ctx, ignoreCache)
}

// A LoadSettings of the old account that was in flight when the logout
// forgot the value (and could not take the lock) writes nothing and leaves
// the override set.
func TestLoadSettingsDuringForgetWritesNothing(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	old := forgetPrivacyWait
	forgetPrivacyWait = 10 * time.Millisecond
	t.Cleanup(func() { forgetPrivacyWait = old })
	setClient(b, forgetDuringFetchWA{pw, b})
	if _, err := b.LoadSettings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, ok := settings.Snapshot()[keyReadReceipts]; ok || !rrForgotten.Load() {
		t.Fatalf("old account's value written after the logout: %v, override %v", v, rrForgotten.Load())
	}
}
