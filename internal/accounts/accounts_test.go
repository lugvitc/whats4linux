package accounts

import (
	"path/filepath"
	"testing"
)

func TestNormalizeID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", DefaultID},
		{"  ", DefaultID},
		{"Work Phone", "work-phone"},
		{"Personal!@#", "personal"},
		{"---Client_2---", "client_2"},
	}
	for _, tc := range cases {
		if got := NormalizeID(tc.in); got != tc.want {
			t.Errorf("NormalizeID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLoadSaveRegistry(t *testing.T) {
	dir := t.TempDir()
	reg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load empty: %v", err)
	}
	if len(reg.Accounts) != 1 || reg.Accounts[0].ID != DefaultID {
		t.Fatalf("unexpected default registry: %+v", reg.Accounts)
	}
	reg.Upsert(Account{ID: "Work", Name: "Work", Color: "#2F80ED"})
	if err := Save(dir, reg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load saved: %v", err)
	}
	a, ok := loaded.Find("work")
	if !ok || a.Name != "Work" || a.Color != "#2F80ED" {
		t.Fatalf("Find(work) = %+v, %v", a, ok)
	}
	if loaded.Remove(DefaultID) {
		t.Fatalf("should not remove default account")
	}
	if !loaded.Remove("work") {
		t.Fatalf("expected work account to be removed")
	}
}

func TestDirsAndAppID(t *testing.T) {
	cfg, cache := Dirs("/cfg", "/cache", DefaultID)
	if cfg != "/cfg" || cache != "/cache" {
		t.Fatalf("default dirs changed: %s, %s", cfg, cache)
	}
	cfg, cache = Dirs("/cfg", "/cache", "my-work")
	if cfg != filepath.Join("/cfg", "accounts", "my-work") || cache != filepath.Join("/cache", "accounts", "my-work") {
		t.Fatalf("unexpected account dirs: %s, %s", cfg, cache)
	}
	if got := AppIDFor("io.github.lugvitc.whats4linux", "my-work"); got != "io.github.lugvitc.whats4linux.acct_my_work" {
		t.Fatalf("AppIDFor = %q", got)
	}
	if got := AppIDFor("io.github.lugvitc.whats4linux", DefaultID); got != "io.github.lugvitc.whats4linux" {
		t.Fatalf("AppIDFor(default) = %q", got)
	}
}

func TestParseHexRGB(t *testing.T) {
	r, g, b := ParseHexRGB("#2F80ED")
	if r != 0x2F || g != 0x80 || b != 0xED {
		t.Fatalf("got %02X%02X%02X", r, g, b)
	}
}
