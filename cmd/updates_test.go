package cmd

import (
	"io"
	"testing"

	"github.com/lugvitc/whats4linux/internal/updater"
)

func TestNewUpdates(t *testing.T) {
	prev := detectTarget
	t.Cleanup(func() { detectTarget = prev })
	detectTarget = func() updater.Target { return updater.Target{Method: updater.AppImage, Path: "/x"} }
	log := newTextLogger(io.Discard, "", "ERROR")
	for _, c := range []struct {
		build, screenshot string
		want              updater.Channel // "" = no updater
	}{
		{"release", "", updater.Stable},
		{"nightly", "", updater.Nightly},
		{"snapshot", "", ""},
		{"nix", "", ""},
		{"", "", ""},
		{"release", "x.png", ""},
	} {
		m := newUpdates(BuildArgs{BuildType: c.build, Version: "0.1.0"}, c.screenshot, t.TempDir(), log)
		if c.want == "" {
			if m != nil {
				t.Errorf("%+v: has an updater", c)
			}
		} else if m == nil || m.Build() != c.want || !m.CanInstall() {
			t.Errorf("%+v: %+v", c, m)
		}
	}
}

// A demo run never looks at GitHub.
func TestFakeRunUsesFakeUpdates(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	runs := stubFakeUI(t, 0)
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	got := (*runs)[0]
	if got.Updates == nil || got.AutoUpdateCheck {
		t.Fatalf("updates %v, automatic %v", got.Updates, got.AutoUpdateCheck)
	}
	got.Updates.Check(t.Context())
	if s := got.Updates.Snapshot(); s.Release.Version != "9.9.9" {
		t.Fatalf("not the fake source: %+v", s)
	}
}
