package gtkui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreCustomSoundIn(t *testing.T) {
	source := filepath.Join(t.TempDir(), "ring.OGG")
	content := []byte("user audio bytes")
	if err := os.WriteFile(source, content, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path, err := storeCustomSoundIn(source, dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "ring.OGG" {
		t.Fatalf("stored filename %q, want original filename ring.OGG", filepath.Base(path))
	}
	if filepath.Ext(path) != ".OGG" {
		t.Fatalf("extension %q", filepath.Ext(path))
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("stored data %q, err %v", got, err)
	}
	if st, err := os.Lstat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("stored file mode %v, err %v", st.Mode(), err)
	}
	if again, err := storeCustomSoundIn(source, dir); err != nil || again != path {
		t.Fatalf("duplicate import %q, %v; want %q", again, err, path)
	}
}

func TestStoreCustomSoundRejectsUnsupportedAndOversizedFiles(t *testing.T) {
	dir := t.TempDir()
	unsupported := filepath.Join(t.TempDir(), "sound.txt")
	if err := os.WriteFile(unsupported, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := storeCustomSoundIn(unsupported, dir); err == nil {
		t.Error("unsupported extension accepted")
	}
	oversized := filepath.Join(t.TempDir(), "sound.wav")
	if err := os.WriteFile(oversized, make([]byte, maxCustomSoundBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := storeCustomSoundIn(oversized, dir); err == nil {
		t.Error("oversized sound accepted")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("rejected imports left files behind: %v", entries)
	}
}
