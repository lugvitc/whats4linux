//go:build unix

package emoji

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestLoadStateIgnoresFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Skip(err)
	}
	if s, err := LoadState(fifo); err != nil || s.Recents != nil {
		t.Errorf("fifo: %+v %v", s, err)
	}
}
