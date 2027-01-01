package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func setVersion(t *testing.T, path string, v int) {
	t.Helper()
	if err := with(path, func(db *sql.DB) error {
		_, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v))
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func marks(t *testing.T, path string) (n int) {
	t.Helper()
	if err := with(path, func(db *sql.DB) error { return db.QueryRow(`SELECT count(*) FROM mark`).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestGoBackToTheOlderDatabase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "it's 100% ?#")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, kept := filepath.Join(dir, "data.db"), filepath.Join(dir, "kept.db")
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }

	if err := KeepOlder(data, kept); err != nil || exists(kept) || exists(data) {
		t.Fatalf("no database yet: %v", err)
	}
	s, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := KeepOlder(data, kept); err != nil || exists(kept) {
		t.Fatalf("no upgrade ahead: %v", err)
	}
	if back, err := PutBack(data, kept); back || err != nil {
		t.Fatalf("nothing happened to the database: %v %v", back, err)
	}

	// The version before this one, then this one, then it fails.
	if err := with(data, func(db *sql.DB) error {
		_, err := db.Exec(`CREATE TABLE mark (x); INSERT INTO mark VALUES (1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	setVersion(t, data, schemaVersion-1)
	if err := KeepOlder(data, kept); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(kept); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the copy: %v %v", fi, err)
	}
	if v, err := versionOf(kept); v != schemaVersion-1 || err != nil || marks(t, kept) != 1 {
		t.Errorf("the copy has version %d, %v", v, err)
	}
	if err := with(data, func(db *sql.DB) error { _, err := db.Exec(`INSERT INTO mark VALUES (2)`); return err }); err != nil {
		t.Fatal(err)
	}
	setVersion(t, data, schemaVersion+1)
	if _, err := Open(data); err == nil {
		t.Fatal("opened the database of a newer version")
	}
	if err := os.WriteFile(data+"-shm", []byte("left over"), 0o600); err != nil {
		t.Fatal(err)
	}
	if back, err := PutBack(data, kept); !back || err != nil {
		t.Fatalf("%v %v", back, err)
	}
	if n := marks(t, data); n != 1 {
		t.Errorf("%d marks", n)
	}
	if exists(data + ".restore") {
		t.Error("left behind")
	}
	setVersion(t, data, schemaVersion) // (the mark table is in no real schema)
	if s, err = Open(data); err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestGoBackImpossible(t *testing.T) {
	dir := t.TempDir()
	data, kept, text := filepath.Join(dir, "data.db"), filepath.Join(dir, "kept.db"), filepath.Join(dir, "text")
	setVersion(t, data, schemaVersion+1)
	if back, err := PutBack(data, kept); back || err != nil {
		t.Errorf("no copy: %v %v", back, err)
	}
	setVersion(t, kept, schemaVersion+1)
	if back, err := PutBack(data, kept); back || err != nil {
		t.Errorf("the copy is too new as well: %v %v", back, err)
	}
	if err := os.WriteFile(text, []byte("this is not a database, but a longer text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if back, err := PutBack(data, text); back || err == nil {
		t.Errorf("damaged copy: %v %v", back, err)
	}
	if back, err := PutBack(text, kept); back || err == nil {
		t.Errorf("damaged database: %v %v", back, err)
	}
	if err := KeepOlder(text, kept); err == nil {
		t.Error("kept a damaged database")
	}
	setVersion(t, kept, schemaVersion-1)
	if err := KeepOlder(kept, filepath.Join(dir, "no", "folder")); err == nil {
		t.Error("no folder for the copy")
	}
	for _, in := range []string{data + ".restore", data + "-wal"} {
		if err := os.MkdirAll(filepath.Join(in, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
		if back, err := PutBack(data, kept); back || err == nil {
			t.Errorf("%s in the way: %v %v", filepath.Base(in), back, err)
		}
		if err := os.RemoveAll(in); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := versionOf(data); v != schemaVersion+1 || err != nil {
		t.Errorf("the database was touched: %d %v", v, err)
	}
}
