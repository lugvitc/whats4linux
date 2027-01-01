package gtkui

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// customSoundTestDir gives the sounds a configuration folder of their own.
func customSoundTestDir(t *testing.T) string {
	t.Helper()
	prev := misc.ConfigDir
	misc.ConfigDir = filepath.Join(t.TempDir(), "not there yet")
	t.Cleanup(func() { misc.ConfigDir = prev })
	return filepath.Join(misc.ConfigDir, "sounds")
}

// customSoundTestFile writes a file and gives its path.
func customSoundTestFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStoreCustomSound(t *testing.T) {
	dir := customSoundTestDir(t)
	content := []byte("the sound")
	source := customSoundTestFile(t, "My ring.OGG", content)
	first, err := storeCustomSound(source, "call", "")
	if err != nil {
		t.Fatal(err)
	}
	path := customSoundPath(first)
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) || filepath.Base(path) != "My ring.OGG" || !strings.HasPrefix(path, dir) {
		t.Fatalf("stored %q as %s: %v", got, path, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]fs.FileMode{path: 0o600, filepath.Dir(path): 0o700, dir: 0o700} {
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
				t.Errorf("%s: mode %v, %v", path, st.Mode(), err)
			}
		}
	}
	s := model.DefaultSettings()
	s.IncomingCallRingtone, s.IncomingCallSoundFile = model.SoundPresetCustom, first
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	// The same file again, also when our copy was damaged.
	if err := os.WriteFile(path, []byte("THE SOUND"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err := storeCustomSound(source, "call", first); err != nil || again != first {
		t.Fatalf("again: %q, %v", again, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, content) {
		t.Fatalf("damaged copy kept: %q", got)
	}

	// A copy that is fine is left alone: it may be open.
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := storeCustomSound(source, "call", first); err != nil || again != first {
		t.Fatalf("once more: %q, %v", again, err)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Errorf("a good copy was replaced, %v", err)
	}

	// A new file with the old name has another path, and what is in the settings
	// stays until the next one. Files of the other sound are not ours to remove.
	store := func(kind, content, before string) string {
		t.Helper()
		stored, err := storeCustomSound(customSoundTestFile(t, "My ring.OGG", []byte(content)), kind, before)
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	message := store("message", "ping", "")
	second := store("call", "2", first)
	if second == first {
		t.Fatal("another sound has the same path")
	}
	third := store("call", "3", second)
	for stored, want := range map[string]bool{first: false, second: true, third: true, message: true} {
		if _, err := os.Stat(customSoundPath(stored)); (err == nil) != want {
			t.Errorf("%s: kept %v, want %v", stored, err == nil, want)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Errorf("%d folders, want 3", len(entries))
	}
	// Our temporary files are gone.
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if strings.HasPrefix(d.Name(), ".") {
			t.Errorf("left behind: %s", p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStoreCustomSoundName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("file names are text here")
	}
	// The settings are JSON: bytes that are no text would come back as others.
	customSoundTestDir(t)
	stored, err := storeCustomSound(customSoundTestFile(t, "r\xffng.wav", []byte("x")), "call", "")
	if err != nil || filepath.Base(stored) != "r_ng.wav" {
		t.Fatalf("%q, %v", stored, err)
	}
	if _, err := os.Stat(customSoundPath(stored)); err != nil {
		t.Fatal(err)
	}
}

func TestStoreCustomSoundRefuses(t *testing.T) {
	dir := customSoundTestDir(t)
	folder := filepath.Join(t.TempDir(), "folder.wav")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	largest := make([]byte, maxCustomSoundBytes)
	for what, source := range map[string]string{
		"no sound":     customSoundTestFile(t, "a.txt", []byte("x")),
		"no extension": customSoundTestFile(t, "wav", []byte("x")),
		"too large":    customSoundTestFile(t, "a.wav", append(largest, 0)),
		"empty":        customSoundTestFile(t, "a.wav", nil),
		"a folder":     folder,
		"no name":      "",
	} {
		if stored, err := storeCustomSound(source, "call", ""); !errors.Is(err, errCustomSoundType) || stored != "" {
			t.Errorf("%s: %q, %v", what, stored, err)
		}
	}
	if _, err := storeCustomSound(filepath.Join(t.TempDir(), "a.wav"), "call", ""); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("refused files left something")
	}
	if _, err := storeCustomSound(customSoundTestFile(t, "a.wav", largest), "call", ""); err != nil {
		t.Errorf("a file of the largest size: %v", err)
	}
	// Our folder cannot be made, or there is none.
	fine := customSoundTestFile(t, "a.wav", []byte("x"))
	for _, config := range []string{"", fine} {
		misc.ConfigDir = config
		if _, err := storeCustomSound(fine, "call", ""); err == nil || errors.Is(err, errCustomSoundType) {
			t.Errorf("configuration folder %q: %v", config, err)
		}
	}
}

func TestCustomSoundTypes(t *testing.T) {
	customSoundTestDir(t)
	for _, ext := range customSoundTypes {
		if ext != strings.ToLower(ext) || strings.HasPrefix(ext, ".") {
			t.Errorf("%q", ext)
		}
		if _, err := storeCustomSound(customSoundTestFile(t, "a."+strings.ToUpper(ext), []byte("x")), "call", ""); err != nil {
			t.Errorf("%s: %v", ext, err)
		}
	}
}

func TestCustomSoundCause(t *testing.T) {
	_, err := os.Open("/home/someone/private name.ogg")
	if got := customSoundCause(err); strings.Contains(got.Error(), "private") || !errors.Is(got, syscall.ENOENT) {
		t.Errorf("cause %v", got)
	}
	if got := customSoundCause(errors.New("plain")); got.Error() != "plain" {
		t.Errorf("cause %v", got)
	}
}
