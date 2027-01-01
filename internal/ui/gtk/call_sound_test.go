package gtkui

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSynthToneDeterministic(t *testing.T) {
	cases := []struct {
		k       soundKind
		samples int // duration × rate
	}{
		{soundIncoming, soundRate * 180 / 1000},
		{soundIncomingSoft, soundRate * 220 / 1000},
		{soundOutgoing, soundRate * 120 / 1000},
		{soundWaiting, soundRate * 4420 / 1000},
	}
	for _, c := range cases {
		w := synthTone(c.k)
		if len(w) > 200<<10 {
			t.Errorf("kind %d: %d bytes > 200 KB", c.k, len(w))
		}
		if !bytes.Equal(w, synthTone(c.k)) {
			t.Errorf("kind %d: not deterministic", c.k)
		}
		le := binary.LittleEndian
		if string(w[0:4]) != "RIFF" || string(w[8:12]) != "WAVE" || string(w[12:16]) != "fmt " || string(w[36:40]) != "data" {
			t.Fatalf("kind %d: bad chunk IDs % x", c.k, w[:44])
		}
		if got := le.Uint32(w[4:8]); int(got) != len(w)-8 {
			t.Errorf("kind %d: RIFF size %d, file %d", c.k, got, len(w))
		}
		if le.Uint32(w[16:20]) != 16 || le.Uint16(w[20:22]) != 1 || le.Uint16(w[22:24]) != 1 {
			t.Errorf("kind %d: fmt chunk not 16-byte PCM mono", c.k)
		}
		if le.Uint32(w[24:28]) != soundRate || le.Uint32(w[28:32]) != soundRate*2 || le.Uint16(w[32:34]) != 2 || le.Uint16(w[34:36]) != 16 {
			t.Errorf("kind %d: rate/byte rate/align/bits wrong", c.k)
		}
		data := le.Uint32(w[40:44])
		if int(data) != c.samples*2 || len(w) != 44+c.samples*2 {
			t.Errorf("kind %d: data %d bytes, want %d", c.k, data, c.samples*2)
		}
		// Audible, no clipping, silent at both ends (no clicks).
		peak := 0
		for i := 44; i < len(w); i += 2 {
			v := int(int16(le.Uint16(w[i:])))
			peak = max(peak, v, -v)
		}
		if peak < 3000 || peak >= 32767 {
			t.Errorf("kind %d: peak %d", c.k, peak)
		}
		first := int16(le.Uint16(w[44:]))
		last := int16(le.Uint16(w[len(w)-2:]))
		if first != 0 || last < -200 || last > 200 {
			t.Errorf("kind %d: edges %d .. %d", c.k, first, last)
		}
	}
	if synthTone(soundKind(99)) != nil || synthTone(soundKind(-1)) != nil {
		t.Error("unknown kind should give nil")
	}
	if bytes.Equal(synthTone(soundIncoming), synthTone(soundIncomingSoft)) {
		t.Error("sound presets are identical")
	}
}

func TestCallRingtonesAreLongAndSeparateFromMessageSounds(t *testing.T) {
	for _, tc := range []struct {
		ring, message soundKind
	}{
		{soundRing, soundIncoming},
		{soundRingSoft, soundIncomingSoft},
		{soundRingDoubleChime, soundIncomingSingleChime},
		{soundRingConfirmation, soundIncomingConfirmation},
		{soundRingBong, soundIncomingBong},
	} {
		ring, err := soundData(tc.ring)
		if err != nil {
			t.Fatal(err)
		}
		message, err := soundData(tc.message)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(ring, []byte("OggS")) || len(ring) < 80<<10 || bytes.Equal(ring, message) {
			t.Errorf("call sound %d is not a long recording or reuses message sound %d (%d bytes)", tc.ring, tc.message, len(ring))
		}
	}
}

func TestSoundPreviewStopsAfterFiveSeconds(t *testing.T) {
	prevAfter := soundPreviewAfter
	var delay time.Duration
	var fire func()
	var canceled bool
	soundPreviewAfter = func(d time.Duration, f func()) func() {
		delay, fire = d, f
		return func() { canceled = true }
	}
	t.Cleanup(func() { soundPreviewAfter = prevAfter })

	k := soundRingCustom
	s := &mediaStream{}
	p := &soundPlayer{streams: map[soundKind]*mediaStream{k: s}}
	p.limitPreview(k, s)
	if delay != 5*time.Second {
		t.Fatalf("preview timeout %v, want 5s", delay)
	}
	fire()
	if !s.released || p.streams[k] != nil || canceled {
		t.Fatalf("preview not stopped on timeout: released=%v stream=%v canceled=%v", s.released, p.streams[k], canceled)
	}

	s = &mediaStream{}
	p.streams[k] = s
	p.limitPreview(k, s)
	oldFire := fire
	p.stopPreview(k)
	oldFire()
	if s.released || !canceled {
		t.Fatalf("canceled preview stopped a later sound: released=%v canceled=%v", s.released, canceled)
	}
}

func TestSoundFile(t *testing.T) {
	dir := t.TempDir()
	p, err := soundFile(dir, soundIncoming)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != dir || filepath.Base(p) != "incoming.wav" {
		t.Errorf("path %q", p)
	}
	st, err := os.Lstat(p)
	if err != nil || st.Mode().Perm() != 0o600 || !st.Mode().IsRegular() {
		t.Fatalf("mode %v err %v", st.Mode(), err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, synthTone(soundIncoming)) {
		t.Error("content differs")
	}

	// Same size: kept as is (not rewritten).
	same := bytes.Repeat([]byte{'x'}, len(synthTone(soundIncoming)))
	if err := os.WriteFile(p, same, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := soundFile(dir, soundIncoming); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, same) {
		t.Error("same-size file rewritten")
	}
	// Right size, wrong mode (world-readable or writable): rewritten, 0600.
	for _, mode := range []os.FileMode{0o644, 0o666, 0o400} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := soundFile(dir, soundIncoming); err != nil {
			t.Fatalf("mode %v: %v", mode, err)
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, synthTone(soundIncoming)) {
			t.Errorf("mode %v: file not rewritten", mode)
		}
		if st, _ := os.Lstat(p); st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v: rewritten mode %v", mode, st.Mode())
		}
		if err := os.WriteFile(p, same, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Wrong size (truncated, and wider permissions): rewritten, 0600.
	if err := os.WriteFile(p, []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := soundFile(dir, soundIncoming); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, synthTone(soundIncoming)) {
		t.Error("wrong-size file not rewritten")
	}
	if st, _ := os.Lstat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("rewritten mode %v", st.Mode())
	}

	// A symlinked file is refused; its target is untouched.
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, soundFileName(soundRing))); err != nil {
		t.Fatal(err)
	}
	if _, err := soundFile(dir, soundRing); err == nil {
		t.Error("symlinked file accepted")
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Error("symlink target written")
	}
	// A directory in the file's place is refused.
	if err := os.Mkdir(filepath.Join(dir, soundFileName(soundOutgoing)), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := soundFile(dir, soundOutgoing); err == nil {
		t.Error("directory accepted as the sound file")
	}

	// A symlinked directory is refused.
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := soundFile(link, soundRing); err == nil {
		t.Error("symlinked dir accepted")
	}
	if ents, _ := os.ReadDir(real); len(ents) != 0 {
		t.Errorf("wrote through the dir symlink: %v", ents)
	}
	// Missing directory, a file as directory, unknown kind, empty dir.
	if _, err := soundFile(filepath.Join(dir, "missing"), soundRing); err == nil {
		t.Error("missing dir accepted")
	}
	if _, err := soundFile(p, soundRing); err == nil {
		t.Error("file accepted as dir")
	}
	if _, err := soundFile(dir, soundKind(42)); err == nil {
		t.Error("unknown kind accepted")
	}
	if _, err := soundFile("", soundRing); err == nil {
		t.Error("empty dir accepted")
	}
	// No temp files left behind.
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("leftover %s", e.Name())
		}
	}
}

func TestEmbeddedSoundAssets(t *testing.T) {
	for _, k := range []soundKind{soundRing, soundRingSoft, soundRingDoubleChime, soundIncomingSingleChime, soundIncomingConfirmation, soundIncomingBong, soundRingConfirmation, soundRingBong} {
		data, err := soundData(k)
		if err != nil || len(data) == 0 || soundFileName(k) == "" {
			t.Errorf("sound %d: %d bytes, %v", k, len(data), err)
		}
	}
}

func TestSoundFilePermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	// Read-only directory: the temporary file cannot be created.
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if _, err := soundFile(ro, soundRing); err == nil {
		t.Error("read-only dir accepted")
	}
	// A directory that cannot be searched: the file cannot be looked up.
	noX := t.TempDir()
	if err := os.Chmod(noX, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noX, 0o700) })
	if _, err := soundFile(noX, soundRing); err == nil {
		t.Error("unsearchable dir accepted")
	}
}

func TestSoundFileConcurrent(t *testing.T) {
	dir := t.TempDir()
	kinds := []soundKind{soundRing, soundIncoming, soundOutgoing}
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 32 {
		k := kinds[i%len(kinds)]
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := soundFile(dir, k)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []soundKind{soundRing, soundIncoming, soundOutgoing} {
		got, err := os.ReadFile(filepath.Join(dir, soundFileName(k)))
		want, wantErr := soundData(k)
		if err != nil || wantErr != nil || !bytes.Equal(got, want) {
			t.Errorf("kind %d: %v", k, err)
		}
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 3 {
		t.Errorf("entries %d, want 3", len(ents))
	}
}

func TestSoundCacheDir(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	d, err := soundCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if d != filepath.Join(cache, "whats4linux", "sounds") {
		t.Errorf("dir %q", d)
	}
	if st, err := os.Lstat(d); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v err %v", st.Mode(), err)
	}
	// Existing directory with wider permissions: tightened.
	if err := os.Chmod(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := soundCacheDir(); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Lstat(d); st.Mode().Perm() != 0o700 {
		t.Errorf("not tightened: %v", st.Mode())
	}

	// sounds is a symlink → refused.
	cache2 := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache2)
	if err := os.MkdirAll(filepath.Join(cache2, "whats4linux"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(cache2, "whats4linux", "sounds")); err != nil {
		t.Fatal(err)
	}
	if _, err := soundCacheDir(); err == nil {
		t.Error("symlinked sounds dir accepted")
	}
	// whats4linux is a symlink → refused.
	cache3 := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache3)
	if err := os.Symlink(t.TempDir(), filepath.Join(cache3, "whats4linux")); err != nil {
		t.Fatal(err)
	}
	if _, err := soundCacheDir(); err == nil {
		t.Error("symlinked app cache dir accepted")
	}
	// sounds is a regular file → refused.
	cache4 := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache4)
	if err := os.MkdirAll(filepath.Join(cache4, "whats4linux"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache4, "whats4linux", "sounds"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := soundCacheDir(); err == nil {
		t.Error("file accepted as sounds dir")
	}
	// The cache base cannot hold directories: a file, or read-only.
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", notDir)
	if _, err := soundCacheDir(); err == nil {
		t.Error("file as cache base accepted")
	}
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	t.Setenv("XDG_CACHE_HOME", ro)
	if os.Geteuid() != 0 {
		if _, err := soundCacheDir(); err == nil {
			t.Error("read-only cache base accepted")
		}
		noX := t.TempDir()
		if err := os.Chmod(noX, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noX, 0o700) })
		t.Setenv("XDG_CACHE_HOME", noX)
		if _, err := soundCacheDir(); err == nil {
			t.Error("unsearchable cache base accepted")
		}
	}
	// No cache dir can be determined.
	t.Setenv("XDG_CACHE_HOME", "relative/path")
	t.Setenv("HOME", "")
	if _, err := soundCacheDir(); err == nil {
		t.Error("relative cache dir accepted")
	}
}
