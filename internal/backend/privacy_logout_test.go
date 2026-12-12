package backend

import (
	"context"
	"errors"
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
