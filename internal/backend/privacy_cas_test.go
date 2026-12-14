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
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// rrStored is the stored read-receipt value (nil: none).
func rrStored() any { return settings.Snapshot()[keyReadReceipts] }

// A failed change never rolls read receipts back to on when "on" was only
// the default of an unknown setting; a known "on" is restored.
func TestPrivacyRollbackNeverTurnsUnknownReceiptsOn(t *testing.T) {
	m6sTestSettings(t)
	b, pw := m6sTestPrivacy(t)
	ctx := context.Background()
	boom := errors.New("boom")
	pw.setErr = func(name types.PrivacySettingType, _ types.PrivacySetting, _ int) error {
		if name == types.PrivacySettingTypeMessages {
			return boom
		}
		return nil
	}
	if err := b.applyPrivacyKnown(ctx, privacyState{true, false}, privacyState{false, true}, false); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=none"}) || pw.p.ReadReceipts != types.PrivacySettingNone {
		t.Fatalf("unknown: rolled back to on %v", got)
	}
	pw.sets, pw.p.ReadReceipts = nil, types.PrivacySettingAll
	if err := b.applyPrivacyKnown(ctx, privacyState{true, false}, privacyState{false, true}, true); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=none", "readreceipts=all"}) {
		t.Fatalf("known: not rolled back %v", got)
	}
	// privacyUndo likewise; rolling back to off is always allowed.
	pw.sets = nil
	b.privacyUndoKnown(privacyState{false, false}, privacyState{true, false}, false)
	b.privacyUndoKnown(privacyState{true, false}, privacyState{false, false}, false)
	if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=none"}) {
		t.Fatalf("undo %v", got)
	}
	if !rollbackAllowed(privacyCatBlockUnknown, true, false) || rollbackAllowed(privacyCatReadReceipts, true, false) ||
		!rollbackAllowed(privacyCatReadReceipts, false, false) || !rollbackAllowed(privacyCatReadReceipts, true, true) {
		t.Fatal("rollbackAllowed")
	}
}

// The same through SaveSettings: turning unknown receipts off, then a
// later step failing (autostart, cancelled context, file write), leaves
// the server off.
func TestSaveSettingsFailureKeepsUnknownReceiptsOff(t *testing.T) {
	for _, step := range []string{"autostart", "cancel", "write"} {
		t.Run(step, func(t *testing.T) {
			m6sTestSettings(t)
			a := m6sTestAutostart(t)
			b, pw := m6sTestPrivacy(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := model.DefaultSettings()
			s.ReadReceipts, s.StartAtLogin = false, true
			switch step {
			case "autostart":
				if err := os.MkdirAll(a.dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(t.TempDir(), "x"), a.Path()); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				pw.setErr = func(types.PrivacySettingType, types.PrivacySetting, int) error { cancel(); return nil }
			case "write":
				_ = settings.CloseSettings()
			}
			if err := b.SaveSettings(ctx, s); err == nil {
				t.Fatal("no failure")
			}
			if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=none"}) || pw.p.ReadReceipts != types.PrivacySettingNone {
				t.Fatalf("server turned back on: %v", got)
			}
			if rrStored() != nil {
				t.Fatalf("stored %v", rrStored())
			}
		})
	}
}

func TestPrivacyCAS(t *testing.T) {
	for _, c := range []struct{ base, want, cur, got bool }{
		{true, false, true, false}, // changed from the stored value: applied
		{false, true, false, true},
		{true, true, false, false}, // unchanged by the caller: stored kept
		{false, false, true, true},
		{true, false, false, false}, // stale base: stored kept
		{false, true, true, true},
	} {
		if got := privacyCAS(c.base, c.want, c.cur); got != c.got {
			t.Errorf("privacyCAS(%v,%v,%v) = %v", c.base, c.want, c.cur, got)
		}
	}
}

// The race: a fresh pairing (read receipts unknown, the UI shows the
// default on), the server has them off, and the user saves something else
// while the post-connect sync holds the lock and stores "off". The queued
// save must not turn the server on.
func TestSaveSettingsFromStaleBaseNeverTurnsReceiptsOn(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	pw.p.ReadReceipts = types.PrivacySettingNone
	ctx := context.Background()
	pw.pmu.Lock()
	pw.fetchErr = errors.New("offline")
	pw.pmu.Unlock()
	base, err := b.LoadSettings(ctx) // what the UI holds: the default
	if err != nil || !base.ReadReceipts || rrStored() != nil {
		t.Fatalf("base %+v %v", base, err)
	}
	pw.pmu.Lock()
	pw.fetchErr = nil
	pw.pmu.Unlock()

	settingsSvcMu.Lock() // the sync runs
	type res struct {
		s   model.Settings
		err error
	}
	done := make(chan res, 1)
	s := base
	s.Theme = "dark"
	go func() {
		got, err := b.SaveSettingsFrom(ctx, base, s)
		done <- res{got, err}
	}()
	time.Sleep(20 * time.Millisecond) // the save waits for the lock
	if err := settings.Update(func(m map[string]any) { m[keyReadReceipts] = false }); err != nil {
		t.Fatal(err)
	}
	settingsSvcMu.Unlock()
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := pw.setLog(); len(got) != 0 || pw.p.ReadReceipts != types.PrivacySettingNone {
		t.Fatalf("server changed: %v", got)
	}
	if r.s.ReadReceipts || r.s.Theme != "dark" || rrStored() != false {
		t.Fatalf("effective %+v stored %v", r.s, rrStored())
	}
	// A real change from the stored value is applied.
	base = r.s
	s = base
	s.ReadReceipts = true
	got, err := b.SaveSettingsFrom(ctx, base, s)
	if err != nil || !got.ReadReceipts || rrStored() != true || pw.p.ReadReceipts != types.PrivacySettingAll {
		t.Fatalf("real change %+v %v %v", got, err, pw.setLog())
	}
	// Block unknown follows the same rule.
	pw.p.Messages = types.PrivacySettingAll
	stale := base // BlockUnknown false, matches
	s = got
	s.BlockUnknown = true
	if _, err := b.SaveSettingsFrom(ctx, stale, s); err != nil {
		t.Fatal(err)
	}
	if pw.p.Messages != types.PrivacySettingContacts {
		t.Fatal("block unknown not applied")
	}
	// Invalid input is still refused.
	bad := s
	bad.Theme = "nope"
	if _, err := b.SaveSettingsFrom(ctx, base, bad); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("invalid: %v", err)
	}
}

// Receipt sends under the settings lock carry a deadline.
func TestReceiptSendBounded(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	var deadlines []time.Duration
	fk.markRead = func(ctx context.Context, _ []types.MessageID, _, _ types.JID) error {
		d, ok := ctx.Deadline()
		if !ok {
			t.Error("no deadline")
		}
		deadlines = append(deadlines, time.Until(d))
		return nil
	}
	ctx := context.Background()
	if err := b.MarkStatusViewed(ctx, "", "s1"); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(dm, dm, "c1", false, t0, text("a")))
	if err := b.MarkRead(ctx, dm, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	if len(deadlines) != 2 || deadlines[0] > receiptSendTimeout || deadlines[1] > receiptSendTimeout {
		t.Fatalf("deadlines %v", deadlines)
	}
}

// The post-connect sync retries while the value is unknown and stops once
// it is stored, on a disconnect and on a newer connection.
func TestPrivacySyncRetries(t *testing.T) {
	prevD, prevE := privacySyncDelays, privacySyncEvery
	privacySyncDelays, privacySyncEvery = []time.Duration{time.Millisecond, time.Millisecond}, 2*time.Millisecond
	t.Cleanup(func() { privacySyncDelays, privacySyncEvery = prevD, prevE })

	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	fetches := func() int { pw.pmu.Lock(); defer pw.pmu.Unlock(); return len(pw.fetches) }
	pw.pmu.Lock()
	pw.fetchErr = errors.New("iq timeout")
	pw.pmu.Unlock()
	b.handleEvent(&events.Connected{})
	waitFor(t, func() bool { return fetches() >= 4 }) // retried past the listed delays
	pw.pmu.Lock()
	pw.fetchErr = nil
	pw.pmu.Unlock()
	waitFor(t, func() bool { return rrStored() == true })
	n := fetches()
	time.Sleep(30 * time.Millisecond)
	if fetches() != n {
		t.Fatal("kept syncing once known")
	}

	// Unknown again (a lost file) and offline: the retries stop.
	setLocalReadReceipts(t, nil)
	pw.pmu.Lock()
	pw.fetchErr = errors.New("iq timeout")
	pw.pmu.Unlock()
	b.startPrivacySync()
	waitFor(t, func() bool { return fetches() > n+1 })
	pw.fakeWA.setConnected(false)
	time.Sleep(10 * time.Millisecond)
	n = fetches()
	time.Sleep(30 * time.Millisecond)
	if fetches() != n {
		t.Fatal("kept syncing while disconnected")
	}
	// A newer connection's loop replaces the old one.
	pw.fakeWA.setConnected(true)
	gen := b.privacySyncGen.Load()
	b.privacySyncAttempt(gen-1, 0) // stale
	time.Sleep(10 * time.Millisecond)
	b.privacySyncGen.Add(1) // stops the running one too
	time.Sleep(10 * time.Millisecond)
	n = fetches()
	time.Sleep(30 * time.Millisecond)
	if fetches() != n {
		t.Fatal("stale loops kept syncing")
	}
}

// The phone's privacy changes, as whatsmeow delivers them (the cache
// updated, an event with only the Changed flag), are stored and published
// at once.
func TestPrivacyEventFromPhone(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	pw.modelCache = true
	drain(b)
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, types.PrivacySettingNone)
	waitFor(t, func() bool { return rrStored() == false })
	published := false
	waitFor(t, func() bool {
		for _, e := range m6sTestSettingsEvents(b) {
			published = published || !e.ReadReceipts
		}
		return published
	})
	pw.phoneChange(types.PrivacySettingTypeMessages, types.PrivacySettingContacts)
	waitFor(t, func() bool { return settingsFromMap(settings.Snapshot()).BlockUnknown })
	// An unrecognised value changes nothing.
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, "weird")
	waitPrivacyIdle(t, b)
	if rrStored() != false {
		t.Fatalf("unrecognised value stored %v", rrStored())
	}
	// Another category's event is no trigger, even with a changed cache.
	c := *pw.cache.Load()
	c.ReadReceipts = types.PrivacySettingAll
	pw.cache.Store(&c)
	pw.phoneChange(types.PrivacySettingTypeLastSeen, types.PrivacySettingAll)
	time.Sleep(30 * time.Millisecond)
	if rrStored() != false {
		t.Fatalf("stored %v", rrStored())
	}
	// Turned on from the phone.
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, types.PrivacySettingAll)
	waitFor(t, func() bool { return rrStored() == true })
}

// Changes are applied one pass at a time and coalesce: whatever order the
// events arrive in, the newest cached value wins.
func TestPrivacyEventsSerialised(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	pw.modelCache = true
	fetches := func() int { pw.pmu.Lock(); defer pw.pmu.Unlock(); return len(pw.fetches) }
	settingsSvcMu.Lock() // a save runs: the first pass waits
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, types.PrivacySettingNone)
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, types.PrivacySettingAll)
	pw.phoneChange(types.PrivacySettingTypeReadReceipts, types.PrivacySettingNone)
	before := fetches()
	settingsSvcMu.Unlock()
	waitFor(t, func() bool { return rrStored() == false })
	waitPrivacyIdle(t, b)
	// The worker applies the hooks' copies: no fetch of its own.
	if n := fetches() - before; n != 0 {
		t.Fatalf("%d fetches by the worker", n)
	}
	// Not logged in / closed: nothing runs.
	_ = b.Close()
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingAll})
	b.privacy.mu.Lock()
	running := b.privacy.running
	b.privacy.mu.Unlock()
	if running {
		t.Fatal("worker marked running after Close")
	}
}

// The retries are bounded per connection, stop at once for a client
// without privacy settings, and Close/logout stop the pending timer.
func TestPrivacySyncBounded(t *testing.T) {
	prevD, prevE, prevM := privacySyncDelays, privacySyncEvery, privacySyncMax
	privacySyncDelays, privacySyncEvery, privacySyncMax = []time.Duration{time.Millisecond}, time.Millisecond, 4
	t.Cleanup(func() { privacySyncDelays, privacySyncEvery, privacySyncMax = prevD, prevE, prevM })
	timer := func(b *Backend) *time.Timer {
		b.privacy.mu.Lock()
		defer b.privacy.mu.Unlock()
		return b.privacy.timer
	}

	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	fetches := func() int { pw.pmu.Lock(); defer pw.pmu.Unlock(); return len(pw.fetches) }
	pw.pmu.Lock()
	pw.p.ReadReceipts = "" // never a usable value
	pw.pmu.Unlock()
	b.startPrivacySync()
	waitFor(t, func() bool { return fetches() == privacySyncMax })
	time.Sleep(30 * time.Millisecond)
	if fetches() != privacySyncMax || rrStored() != nil {
		t.Fatalf("%d fetches, want %d", fetches(), privacySyncMax)
	}

	// Without privacy settings: one attempt, no timer.
	b2, _ := newPairedFake(t)
	b2.startPrivacySync()
	time.Sleep(20 * time.Millisecond)
	if timer(b2) != nil {
		t.Fatal("retrying a client without privacy settings")
	}

	// A pending retry is stopped by logout and by Close.
	privacySyncDelays, privacySyncEvery = []time.Duration{time.Hour}, time.Hour
	b3, pw3 := m6sTestPrivacy(t)
	pw3.pmu.Lock()
	pw3.fetchErr = errors.New("iq timeout")
	pw3.pmu.Unlock()
	b3.startPrivacySync()
	waitFor(t, func() bool { return timer(b3) != nil })
	if err := b3.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if timer(b3) != nil {
		t.Fatal("timer kept after logout")
	}
	b4, pw4 := m6sTestPrivacy(t)
	pw4.pmu.Lock()
	pw4.fetchErr = errors.New("iq timeout")
	pw4.pmu.Unlock()
	b4.startPrivacySync()
	waitFor(t, func() bool { return timer(b4) != nil })
	_ = b4.Close()
	if timer(b4) != nil {
		t.Fatal("timer kept after Close")
	}
}

// waitPrivacyIdle waits until no phone-change pass runs.
func waitPrivacyIdle(t *testing.T, b *Backend) {
	t.Helper()
	waitFor(t, func() bool {
		b.privacy.mu.Lock()
		defer b.privacy.mu.Unlock()
		return !b.privacy.running
	})
}

// whatsmeow rewrites its cached privacy struct in place on its notification
// goroutine while our worker applies earlier changes: only the hook's copy
// (taken on that goroutine) may be read. Under -race this fails if any of
// our code reads the shared struct elsewhere.
func TestPrivacyCacheNoRace(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	pw.modelCache = true
	vals := []types.PrivacySetting{types.PrivacySettingNone, types.PrivacySettingAll}
	done := make(chan struct{})
	go func() { // whatsmeow's node-handling goroutine
		defer close(done)
		for i := range 200 {
			pw.phoneChange(types.PrivacySettingTypeReadReceipts, vals[i%2])
			if i%3 == 0 {
				pw.phoneChange(types.PrivacySettingTypeMessages, types.PrivacySettingContacts)
			}
		}
	}()
	<-done
	waitPrivacyIdle(t, b)
	if rrStored() != true { // the last change: vals[199%2]
		t.Fatalf("stored %v", rrStored())
	}
	if !settingsFromMap(settings.Snapshot()).BlockUnknown {
		t.Fatal("block unknown not applied")
	}
}

// A worker whose session ended before it ran gives its slot back: the next
// phone change (after logout and login) starts a new one.
func TestPrivacyWorkerSkippedBySessionSwap(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := m6sTestPrivacy(t)
	running := func() bool { b.privacy.mu.Lock(); defer b.privacy.mu.Unlock(); return b.privacy.running }
	old := b.sess.Load()
	b.sessGate.Lock() // the task waits for the gate
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingNone})
	b.sess.Store(&session{wa: old.wa}) // logout + login swapped the session
	b.sessGate.Unlock()
	waitFor(t, func() bool { return !running() })
	if rrStored() != nil {
		t.Fatal("a skipped worker wrote")
	}
	b.sess.Store(old)
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingNone})
	waitFor(t, func() bool { return rrStored() == false })
	waitPrivacyIdle(t, b)
}

// stopPrivacySync (logout, Close) ends the epoch: a worker still running
// writes nothing and the slot is free for the next session's changes.
func TestPrivacyWorkerStoppedByLogout(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := m6sTestPrivacy(t)
	settingsSvcMu.Lock() // the worker blocks in its pass
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingNone})
	time.Sleep(10 * time.Millisecond)
	b.stopPrivacySync()
	b.privacy.mu.Lock()
	if b.privacy.running || b.privacy.dirty || b.privacy.latest != nil {
		b.privacy.mu.Unlock()
		settingsSvcMu.Unlock()
		t.Fatal("not reset")
	}
	b.privacy.mu.Unlock()
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingAll}) // the new session
	settingsSvcMu.Unlock()
	waitFor(t, func() bool { return rrStored() == true })
	waitPrivacyIdle(t, b)
	time.Sleep(20 * time.Millisecond)
	if rrStored() != true {
		t.Fatal("the old epoch's worker wrote")
	}
}

// A phone change captured before a save that changed privacy is not
// applied over it: the server's current value decides (LoadSettings).
func TestPrivacyPhoneChangeOlderThanSave(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	ctx := context.Background()
	if _, err := b.LoadSettings(ctx); err != nil { // stores all (true)
		t.Fatal(err)
	}
	settingsSvcMu.Lock()
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingNone}) // captured now
	time.Sleep(10 * time.Millisecond)
	settingsSvcMu.Unlock()
	// Make the worker see a save between capture and apply.
	b.privacy.mu.Lock()
	b.privacy.latest, b.privacy.latestS, b.privacy.running = &types.PrivacySettings{ReadReceipts: types.PrivacySettingNone}, b.privacy.saveGen, true
	b.privacy.mu.Unlock()
	waitPrivacyIdle(t, b)
	setLocalReadReceipts(t, true)
	pw.pmu.Lock()
	pw.p.ReadReceipts = types.PrivacySettingAll // the save's value on the server
	pw.pmu.Unlock()
	b.privacy.noteSave()
	reconcile := b.applyPhonePrivacy(b.privacy.epoch, types.PrivacySettings{ReadReceipts: types.PrivacySettingNone}, b.privacy.saveGen-1)
	if !reconcile || rrStored() != true {
		t.Fatalf("older change applied: reconcile %v stored %v", reconcile, rrStored())
	}
	// Through the worker: reconciled from the server.
	b.privacy.mu.Lock()
	gen := b.privacy.saveGen
	b.privacy.mu.Unlock()
	b.notePrivacyChange(types.PrivacySettings{ReadReceipts: types.PrivacySettingNone})
	b.privacy.mu.Lock()
	b.privacy.latestS = gen - 1 // as if captured before the last save
	b.privacy.mu.Unlock()
	waitPrivacyIdle(t, b)
	if rrStored() != true {
		t.Fatalf("stored %v", rrStored())
	}
}
