package emoji

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestStateUse(t *testing.T) {
	var s State
	s = s.Use("👍🏽") // variant → base
	if !slices.Equal(s.Recents, []string{"👍"}) {
		t.Fatalf("got %q", s.Recents)
	}
	s.Tone = ToneDark
	s = s.Use("❤").Use("😀").Use("👍")
	if !slices.Equal(s.Recents, []string{"👍", "😀", "❤️"}) || s.Tone != ToneDark {
		t.Fatalf("got %+v", s)
	}

	// Unknown → unchanged.
	if u := s.Use("bogus"); !slices.Equal(u.Recents, s.Recents) {
		t.Fatal("unknown changed state")
	}
	if u := s.Use(""); !slices.Equal(u.Recents, s.Recents) {
		t.Fatal("empty changed state")
	}

	// Input not mutated.
	before := slices.Clone(s.Recents)
	_ = s.Use("😂")
	if !slices.Equal(s.Recents, before) {
		t.Fatal("input mutated")
	}

	// Cap at MaxRecents, newest first, oldest dropped.
	all := ByCategory(FoodDrink)
	var c State
	for _, e := range all[:40] {
		c = c.Use(e.Char)
	}
	if len(c.Recents) != MaxRecents || c.Recents[0] != all[39].Char || c.Recents[MaxRecents-1] != all[13].Char {
		t.Fatalf("cap: %d %q", len(c.Recents), c.Recents[0])
	}
	// Re-using an entry at the end moves it to the front without growing.
	c2 := c.Use(all[13].Char)
	if len(c2.Recents) != MaxRecents || c2.Recents[0] != all[13].Char || slices.Index(c2.Recents[1:], all[13].Char) >= 0 {
		t.Fatal("dedupe at cap")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSaveState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "deeper", "emoji_state.json")

	// Missing file.
	if s, err := LoadState(path); err != nil || s.Recents != nil || s.Tone != ToneNone {
		t.Fatalf("missing: %+v %v", s, err)
	}

	// Round trip; directories created 0700, file 0600.
	in := State{Recents: []string{"👍", "❤️", "😀"}, Tone: ToneMediumDark}
	if err := SaveState(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := LoadState(path)
	if err != nil || !slices.Equal(out.Recents, in.Recents) || out.Tone != in.Tone {
		t.Fatalf("round trip: %+v %v", out, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	for _, d := range []string{filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		if fi, _ := os.Stat(d); fi.Mode().Perm() != 0o700 {
			t.Errorf("dir %s mode %v", d, fi.Mode().Perm())
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".emoji-state-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}

	// Empty state saves as an empty list.
	if err := SaveState(path, State{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"recents":[],"tone":0}` {
		t.Errorf("empty state file %s", b)
	}

	// Save normalises: variants, unknown, duplicates, cap, invalid tone.
	many := []string{"👍🏿", "bogus", "👍"}
	for _, e := range ByCategory(Objects)[:40] {
		many = append(many, e.Char)
	}
	if err := SaveState(path, State{Recents: many, Tone: 42}); err != nil {
		t.Fatal(err)
	}
	out, _ = LoadState(path)
	if len(out.Recents) != MaxRecents || out.Recents[0] != "👍" || out.Recents[1] != ByCategory(Objects)[0].Char || out.Tone != ToneNone {
		t.Fatalf("normalised: %d %q %d", len(out.Recents), out.Recents[:2], out.Tone)
	}
}

func TestLoadStateIgnoresBadFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	cases := map[string]string{
		"corrupt":     "{not json",
		"wrong types": `{"recents": "👍", "tone": "x"}`,
		"array":       `[1,2,3]`,
		"empty":       ``,
		"17 KiB":      `{"recents":["👍"],"tone":1,"pad":"` + strings.Repeat("x", 17<<10) + `"}`,
	}
	for name, content := range cases {
		writeFile(t, path, content)
		if s, err := LoadState(path); err != nil || s.Recents != nil || s.Tone != ToneNone {
			t.Errorf("%s: %+v %v", name, s, err)
		}
	}

	// Unknown/duplicate entries are filtered, bad tones reset, oversized lists capped.
	long := make([]string, 0, 60)
	for _, e := range ByCategory(Symbols)[:60] {
		long = append(long, e.Char)
	}
	for name, c := range map[string]struct {
		json string
		want []string
		tone Tone
	}{
		"filtered": {`{"recents":["👍","nope","👍🏽","❤","","\u0000"],"tone":3}`, []string{"👍", "❤️"}, ToneMedium},
		"neg tone": {`{"recents":[],"tone":-1}`, nil, ToneNone},
		"big tone": {`{"recents":null,"tone":261}`, nil, ToneNone},
		"max tone": {`{"tone":5}`, nil, ToneDark},
		"extra":    {`{"recents":["😀"],"tone":0,"future":true}`, []string{"😀"}, ToneNone},
		"long":     {mustJSON(t, map[string]any{"recents": long, "tone": 1}), long[:MaxRecents], ToneLight},
	} {
		writeFile(t, path, c.json)
		s, err := LoadState(path)
		if err != nil || !slices.Equal(s.Recents, c.want) || s.Tone != c.tone {
			t.Errorf("%s: %+v %v", name, s, err)
		}
	}

	// A directory or FIFO at the path is ignored.
	if s, err := LoadState(dir); err != nil || s.Recents != nil {
		t.Errorf("dir: %+v %v", s, err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err == nil {
		if s, err := LoadState(fifo); err != nil || s.Recents != nil {
			t.Errorf("fifo: %+v %v", s, err)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStateSymlinksRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.json")
	if err := SaveState(target, State{Recents: []string{"👍"}}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadState(link); err != nil || s.Recents != nil {
		t.Fatalf("load through symlink: %+v %v", s, err)
	}
	if err := SaveState(link, State{Recents: []string{"😀"}}); err == nil {
		t.Fatal("save through symlink allowed")
	}
	if s, _ := LoadState(target); !slices.Equal(s.Recents, []string{"👍"}) {
		t.Fatal("symlink target modified")
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	// Dangling symlink: still refused.
	dangling := filepath.Join(dir, "dangling.json")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(dangling, State{}); err == nil {
		t.Fatal("save through dangling symlink allowed")
	}
	if _, err := os.Stat(filepath.Join(dir, "nowhere")); !os.IsNotExist(err) {
		t.Fatal("dangling target created")
	}
}

func TestStateIOErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	dir := t.TempDir()

	// Unreadable file → real error, zero State.
	path := filepath.Join(dir, "s.json")
	writeFile(t, path, `{"recents":["👍"]}`)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadState(path); err == nil || s.Recents != nil {
		t.Fatalf("unreadable: %+v %v", s, err)
	}

	// Empty path.
	if err := SaveState("", State{}); err == nil {
		t.Fatal("empty path accepted")
	}
	// Parent is a regular file → MkdirAll fails.
	file := filepath.Join(dir, "file")
	writeFile(t, file, "x")
	if err := SaveState(filepath.Join(file, "s.json"), State{}); err == nil {
		t.Fatal("save under a file accepted")
	}
	// Read-only directory → CreateTemp fails.
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(filepath.Join(ro, "s.json"), State{}); err == nil {
		t.Fatal("save into read-only dir accepted")
	}
	// Path is a non-empty directory → rename fails, temp removed.
	target := filepath.Join(dir, "isdir")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(target, State{}); err == nil {
		t.Fatal("save over a directory accepted")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".emoji-state-*")); len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
}

func TestWriteSyncClosedFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if writeSync(f, []byte("x")) == nil {
		t.Fatal("write to closed file succeeded")
	}
}

func TestSaveStateConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	smileys := ByCategory(SmileysPeople)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := State{Tone: Tone(i % 6)}.Use(smileys[i].Char)
			if err := SaveState(path, st); err != nil {
				errs <- fmt.Errorf("save %d: %w", i, err)
			}
			if _, err := LoadState(path); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	s, err := LoadState(path)
	if err != nil || len(s.Recents) != 1 {
		t.Fatalf("final state %+v %v", s, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".emoji-state-*")); len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
}
