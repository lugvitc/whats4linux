package emoji

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/lugvitc/whats4linux/internal/fileopen"
)

// MaxRecents is the number of recently used emojis kept (three rows of nine).
const MaxRecents = 27

// maxStateFile is the largest state file LoadState reads.
const maxStateFile = 16 << 10

// State is the per-user tray state: recently used emojis and the skin tone.
type State struct {
	Recents []string // newest first, ≤ MaxRecents, base sequences
	Tone    Tone
}

type stateFile struct {
	Recents []string `json:"recents"`
	Tone    int      `json:"tone"`
}

// Use returns a copy of s with char (any variant, mapped to its base) moved
// to the front of Recents, capped at MaxRecents. Unknown sequences return s
// unchanged. s itself is never modified.
func (s State) Use(char string) State {
	e, ok := Lookup(char)
	if !ok {
		return s
	}
	recents := make([]string, 0, min(len(s.Recents)+1, MaxRecents))
	recents = append(recents, e.Char)
	for _, r := range s.Recents {
		if len(recents) == MaxRecents {
			break
		}
		if r != e.Char {
			recents = append(recents, r)
		}
	}
	return State{Recents: recents, Tone: s.Tone}
}

// normalize maps recents to base sequences, drops unknown and duplicate
// entries, caps the list and resets an invalid tone.
func normalize(recents []string, tone int) State {
	var st State
	if tone >= 0 && tone <= int(ToneDark) {
		st.Tone = Tone(tone)
	}
	seen := make(map[string]bool, len(recents))
	for _, r := range recents {
		if len(st.Recents) == MaxRecents {
			break
		}
		e, ok := Lookup(r)
		if !ok || seen[e.Char] {
			continue
		}
		seen[e.Char] = true
		st.Recents = append(st.Recents, e.Char)
	}
	return st
}

// LoadState reads the state saved by SaveState. A missing file returns the
// zero State and nil. A corrupt, oversized (> 16 KiB), non-regular or
// symlinked file also returns the zero State and nil (the file is ignored and
// overwritten by the next save); unknown or duplicate recents are filtered
// out. Only real I/O failures (e.g. permission denied) return an error, again
// with the zero State, which is always safe to use.
func LoadState(path string) (State, error) {
	f, err := fileopen.NoFollow(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
			return State{}, nil
		}
		return State{}, fmt.Errorf("emoji: load state: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return State{}, fmt.Errorf("emoji: load state: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxStateFile {
		return State{}, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxStateFile+1))
	if err != nil {
		return State{}, fmt.Errorf("emoji: load state: %w", err)
	}
	if len(b) > maxStateFile {
		return State{}, nil
	}
	var sf stateFile
	if json.Unmarshal(b, &sf) != nil {
		return State{}, nil
	}
	return normalize(sf.Recents, sf.Tone), nil
}

// SaveState writes s (normalised like LoadState) atomically: a 0600 temp
// file in the same directory, fsync, rename. The directory is created 0700
// when missing. A symlink at path is refused.
func SaveState(path string, s State) error {
	if path == "" {
		return errors.New("emoji: save state: empty path")
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("emoji: save state: %s is a symlink", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("emoji: save state: %w", err)
	}
	st := normalize(s.Recents, int(s.Tone))
	if st.Recents == nil {
		st.Recents = []string{}
	}
	b, _ := json.Marshal(stateFile{Recents: st.Recents, Tone: int(st.Tone)}) // cannot fail: strings and an int
	tmp, err := os.CreateTemp(dir, ".emoji-state-*.tmp")
	if err != nil {
		return fmt.Errorf("emoji: save state: %w", err)
	}
	name := tmp.Name()
	if err := writeSync(tmp, b); err != nil {
		os.Remove(name)
		return fmt.Errorf("emoji: save state: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return fmt.Errorf("emoji: save state: %w", err)
	}
	return nil
}

func writeSync(f *os.File, b []byte) error {
	_, err := f.Write(b)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
