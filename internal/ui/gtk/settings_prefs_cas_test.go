package gtkui

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// With a model.SettingsBaseSaver the save carries the base it was made
// from, and the privacy fields the backend kept at the stored value replace
// ours in the saved, applied and queued settings.
func TestPrefsSaveFromMergesRefusedFields(t *testing.T) {
	r := newPrefTestRig(t)
	var bases []model.Settings
	r.p.saveFrom = func(_ context.Context, base, s model.Settings) (model.Settings, error) {
		bases = append(bases, base)
		r.saves = append(r.saves, s)
		eff := s
		eff.ReadReceipts = false // stored off (learned while the UI showed the default)
		return eff, nil
	}
	start := r.h.Prefs()
	if !start.ReadReceipts {
		t.Fatal("rig default")
	}
	r.p.Update(setScale(110), nil)
	r.p.Update(setScale(120), nil) // queued: still holds ReadReceipts true
	r.run(t)
	if len(bases) != 1 || !settingsEqual(bases[0], start) {
		t.Fatalf("base %+v", bases)
	}
	if r.p.Saved().ReadReceipts || r.h.Prefs().ReadReceipts || r.h.Prefs().FontScale != 120 {
		t.Fatalf("refused field not merged: saved %v applied %+v", r.p.Saved().ReadReceipts, r.h.Prefs())
	}
	r.run(t) // the queued save no longer carries the stale "on"
	if len(r.saves) != 2 || r.saves[1].ReadReceipts || r.saves[1].FontScale != 120 {
		t.Fatalf("queued save %+v", r.saves)
	}
	if bases[1].ReadReceipts {
		t.Fatal("second base kept the stale value")
	}
	// A change of our own that the backend applies stays.
	r.p.saveFrom = func(_ context.Context, _, s model.Settings) (model.Settings, error) { return s, nil }
	r.p.Update(func(s model.Settings) model.Settings { s.ReadReceipts = true; return s }, nil)
	r.run(t)
	if !r.p.Saved().ReadReceipts || !r.h.Prefs().ReadReceipts {
		t.Fatal("own change lost")
	}
}
