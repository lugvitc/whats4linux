package updater

import (
	"testing"
	"time"
)

func TestVersionOrder(t *testing.T) {
	// Every version is newer than all before it.
	order := []string{
		"0.0.1", "0.1.0-alpha", "0.1.0-alpha.1", "0.1.0-alpha.beta", "0.1.0-beta", "0.1.0-beta.2", "0.1.0-beta.11",
		"0.1.0-rc.1", "0.1.0", "v0.1.1", "0.2", "0.10.0", "1.0.0",
		"2026.12.31", "2026.12.31.7", "2027.01.01", "2027.01.01.99", "2027.01.01.130", "2027.01.02.1", "2027.10.01",
	}
	for i, a := range order {
		for j, b := range order {
			x, ok1 := parseVersion(a)
			y, ok2 := parseVersion(b)
			if !ok1 || !ok2 {
				t.Fatalf("cannot parse %q or %q", a, b)
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := x.compare(y); got != want {
				t.Errorf("%s against %s: %d, want %d", a, b, got, want)
			}
		}
	}
	a, _ := parseVersion("1.2")
	b, _ := parseVersion("1.2.0+build.7")
	if a.compare(b) != 0 {
		t.Error("1.2 and 1.2.0+build.7 differ")
	}
}

func TestBadVersions(t *testing.T) {
	for _, s := range []string{
		"", "1", "x", "development build", "utvecklingsversion", "nightly", "Nightly Build", "1..2", "1.2.3.4.5",
		"1.2.3-", "1.2.3-rc..1", "-1.2", "1.2.99999999999", " 1.2", "1.2.3 (beta)",
	} {
		if v, ok := parseVersion(s); ok {
			t.Errorf("%q parsed as %v", s, v)
		}
	}
}

func TestOfferFor(t *testing.T) {
	day := func(s string) time.Time {
		at, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	for _, c := range []struct {
		name, running string
		build, ch     Channel
		version       string
		published     time.Time
		want          Offer
	}{
		{"stable, newer", "0.1.0", Stable, Stable, "0.1.1", time.Time{}, Update},
		{"stable, same", "0.1.0", Stable, Stable, "0.1.0", time.Time{}, NoOffer},
		{"stable, a release was withdrawn", "0.2.0", Stable, Stable, "0.1.0", time.Time{}, NoOffer},
		{"candidate to final", "0.2.0-rc.1", Stable, Stable, "0.2.0", time.Time{}, Update},
		{"nightly, next day", "2027.01.01.130", Nightly, Nightly, "2027.01.02.131", time.Time{}, Update},
		{"nightly, later the same day", "2027.01.01.130", Nightly, Nightly, "2027.01.01.131", time.Time{}, Update},
		{"nightly from before run numbers", "2027.01.01", Nightly, Nightly, "2027.01.01.131", time.Time{}, Update},
		{"nightly, same", "2027.01.01.130", Nightly, Nightly, "2027.01.01.130", time.Time{}, NoOffer},
		{"nightly to an old stable", "2027.01.01.130", Nightly, Stable, "0.1.0", day("2026-12-30 20:00"), Older},
		{"nightly to a stable of the same day", "2027.01.01.130", Nightly, Stable, "0.2.0", day("2027-01-01 23:59"), Older},
		{"nightly to a newer stable", "2027.01.01.130", Nightly, Stable, "0.2.0", day("2027-01-02 00:00"), Switch},
		{"stable to nightly", "0.1.0", Stable, Nightly, "2027.01.01.130", day("2026-01-06 00:00"), Switch},
		{"unknown nightly to stable", "strange", Nightly, Stable, "0.2.0", day("2030-01-01 00:00"), Older},
		{"unknown stable", "strange", Stable, Stable, "0.2.0", time.Time{}, NoOffer},
	} {
		if got := offerFor(c.running, c.build, Release{Channel: c.ch, Version: c.version, Published: c.published}); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestChannels(t *testing.T) {
	for in, want := range map[string]Channel{"stable": Stable, "nightly": Nightly, "": Nightly, "Stable": Nightly, "beta": Nightly} {
		if got := ParseChannel(in, Nightly); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for in, want := range map[string]Channel{"release": Stable, "nightly": Nightly, "snapshot": "", "nix": "", "appimage": "", "": ""} {
		if got, ok := BuildChannel(in); got != want || ok != (want != "") {
			t.Errorf("build type %q: %q %v", in, got, ok)
		}
	}
}
