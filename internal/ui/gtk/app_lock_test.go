package gtkui

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"
)

func TestHashAndVerifyPasscode(t *testing.T) {
	hash, err := hashPasscode("1234")
	if err != nil {
		t.Fatalf("hashPasscode: %v", err)
	}
	if !verifyPasscode("1234", hash) {
		t.Fatal("expected correct passcode to verify")
	}
	if verifyPasscode("9999", hash) {
		t.Fatal("expected wrong passcode to fail")
	}
	// Legacy unsalted SHA-256 hashes must be rejected.
	sum := sha256.Sum256([]byte("1234"))
	legacy := hex.EncodeToString(sum[:])
	if verifyPasscode("1234", legacy) {
		t.Fatal("legacy unsalted SHA-256 hash must not be accepted")
	}
}

func TestAppLockBackoffAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app_lock.json")
	hash, err := hashPasscode("4321")
	if err != nil {
		t.Fatal(err)
	}
	cfg := appLockConfig{Hash: hash}
	now := time.Now()

	for i := 0; i < appLockFreeAttempts-1; i++ {
		if ok, wait := cfg.verifyAttempt("wrong", now); ok || wait != 0 {
			t.Fatalf("attempt %d: got ok=%v wait=%v, want false/0", i, ok, wait)
		}
	}
	if ok, wait := cfg.verifyAttempt("wrong", now); ok || wait == 0 {
		t.Fatalf("threshold attempt: got ok=%v wait=%v, want false/>0", ok, wait)
	}
	if err := saveAppLockConfigAt(path, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Reload from disk to simulate app restart: lockout must persist.
	reloaded := loadAppLockConfigAt(path)
	if reloaded.FailedAttempts != appLockFreeAttempts {
		t.Fatalf("FailedAttempts=%d, want %d", reloaded.FailedAttempts, appLockFreeAttempts)
	}
	if ok, wait := reloaded.verifyAttempt("4321", now); ok || wait == 0 {
		t.Fatalf("expected lockout to persist and reject even valid pin, got ok=%v wait=%v", ok, wait)
	}

	// After lockout expires, valid pin succeeds and clears failure state.
	after := now.Add(time.Duration(appLockMaxBackoffSec+1) * time.Second)
	if ok, wait := reloaded.verifyAttempt("4321", after); !ok || wait != 0 {
		t.Fatalf("expected valid pin after lockout to succeed, got ok=%v wait=%v", ok, wait)
	}
	if reloaded.FailedAttempts != 0 || reloaded.LockedUntilUnix != 0 {
		t.Fatalf("expected reset after unlock, got %+v", reloaded)
	}
}

func TestAppLockAutoLockSettingsAndIdle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app_lock.json")
	hash, err := hashPasscode("5678")
	if err != nil {
		t.Fatal(err)
	}
	cfg := appLockConfig{
		Hash:             hash,
		AutoLockMinutes:  5,
		LockOnHide:       true,
		LockOnScreenLock: true,
	}
	if err := saveAppLockConfigAt(path, cfg); err != nil {
		t.Fatal(err)
	}
	got := loadAppLockConfigAt(path)
	if got.AutoLockMinutes != 5 || !got.LockOnHide || !got.LockOnScreenLock {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if idx := appLockTimeoutIndex(5); appLockTimeoutChoices[idx] != 5 {
		t.Fatalf("timeout index mismatch: idx=%d", idx)
	}
	now := time.Now()
	if shouldAutoLockIdle(got, now.Add(-4*time.Minute), now) {
		t.Fatal("should not lock before 5m")
	}
	if !shouldAutoLockIdle(got, now.Add(-5*time.Minute), now) {
		t.Fatal("should lock at 5m")
	}
	got.AutoLockMinutes = 0
	if shouldAutoLockIdle(got, now.Add(-24*time.Hour), now) {
		t.Fatal("should never lock when AutoLockMinutes == 0")
	}
}
