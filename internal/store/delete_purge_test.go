package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMarkDeletedPurgesWAL verifies that revoking a message and running the
// post-revoke checkpoint leaves no copy of the old text in the WAL file
// (issue #146).
func TestMarkDeletedPurgesWAL(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	const secret = "super-secret-revoke-body-424242"
	mustSave(t, s, msg("c@s.whatsapp.net", "m1", 100, secret))

	if err := s.MarkDeleted("c@s.whatsapp.net", "m1"); err != nil {
		t.Fatalf("MarkDeleted: %v", err)
	}

	// MarkDeleted already checkpoints; run one more TRUNCATE and require it
	// to succeed without a busy condition.
	var busy, logFrames, checkpointed int
	if err := s.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).
		Scan(&busy, &logFrames, &checkpointed); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if busy != 0 {
		t.Fatalf("checkpoint busy=%d, want 0", busy)
	}

	wal, err := os.ReadFile(dbPath + "-wal")
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read wal: %v", err)
	}
	if strings.Contains(string(wal), secret) {
		t.Fatal("revoked message text still present in the WAL")
	}
}

// TestCheckpointWALSafeOnClosedStore ensures the best-effort checkpoint does
// not panic on a nil/closed store.
func TestCheckpointWALSafeOnClosedStore(t *testing.T) {
	var nilStore *Store
	nilStore.checkpointWAL()

	s := newTestStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s.checkpointWAL() // must be a no-op, not panic
}
