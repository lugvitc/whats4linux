package settings

import (
	"testing"
	"time"
)

func TestUpdateSettings(t *testing.T) {
	withConfigDir(t)
	LoadSettings()
	if UpdateChannel() != "" || !AutoCheckUpdates() || !LastUpdateCheck().IsZero() {
		t.Fatalf("defaults: %q %v %v", UpdateChannel(), AutoCheckUpdates(), LastUpdateCheck())
	}
	at := time.Unix(1800000000, 0)
	for _, err := range []error{SetUpdateChannel("nightly"), SetAutoCheckUpdates(false), SetLastUpdateCheck(at)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	same := func(when string) {
		t.Helper()
		if UpdateChannel() != "nightly" || AutoCheckUpdates() || !LastUpdateCheck().Equal(at) {
			t.Errorf("%s: %q %v %v", when, UpdateChannel(), AutoCheckUpdates(), LastUpdateCheck())
		}
	}
	same("saved")
	// The UI saves its own snapshot, which does not know these keys.
	if err := SaveSettings(map[string]any{"theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	same("after the UI saved")
	if err := CloseSettings(); err != nil {
		t.Fatal(err)
	}
	LoadSettings() // numbers are float64 now
	same("after a restart")

	// Edited by hand.
	if err := Update(func(m map[string]any) {
		m[updateChannelKey], m[autoCheckUpdatesKey], m[lastUpdateCheckKey] = 7, "no", "yesterday"
	}); err != nil {
		t.Fatal(err)
	}
	if UpdateChannel() != "" || !AutoCheckUpdates() || !LastUpdateCheck().IsZero() {
		t.Errorf("nonsense: %q %v %v", UpdateChannel(), AutoCheckUpdates(), LastUpdateCheck())
	}
}
