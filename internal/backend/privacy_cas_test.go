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

// The phone's privacy changes are stored and published at once.
func TestPrivacyEventFromPhone(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := m6sTestPrivacy(t)
	drain(b)
	b.handleEvent(&events.PrivacySettings{NewSettings: types.PrivacySettings{ReadReceipts: types.PrivacySettingNone}, ReadReceiptsChanged: true})
	waitFor(t, func() bool { return rrStored() == false })
	published := false
	waitFor(t, func() bool {
		for _, e := range m6sTestSettingsEvents(b) {
			published = published || !e.ReadReceipts
		}
		return published
	})
	// Block unknown.
	b.handleEvent(&events.PrivacySettings{NewSettings: types.PrivacySettings{Messages: types.PrivacySettingContacts}, MessagesChanged: true})
	waitFor(t, func() bool { return settingsFromMap(settings.Snapshot()).BlockUnknown })
	// Unrecognised values, unflagged categories and other events: nothing.
	b.handleEvent(&events.PrivacySettings{NewSettings: types.PrivacySettings{ReadReceipts: "weird"}, ReadReceiptsChanged: true})
	b.handleEvent(&events.PrivacySettings{NewSettings: types.PrivacySettings{ReadReceipts: types.PrivacySettingAll}, LastSeenChanged: true})
	b.handleEvent(&events.PrivacySettings{NewSettings: types.PrivacySettings{ReadReceipts: types.PrivacySettingNone}, ReadReceiptsChanged: true}) // same value
	time.Sleep(30 * time.Millisecond)
	if rrStored() != false {
		t.Fatalf("stored %v", rrStored())
	}
	// Turned on from the phone.
	b.handleEvent(&events.PrivacySettings{NewSettings: types.PrivacySettings{ReadReceipts: types.PrivacySettingAll}, ReadReceiptsChanged: true})
	waitFor(t, func() bool { return rrStored() == true })
}
