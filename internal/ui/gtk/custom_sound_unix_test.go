//go:build unix

package gtkui

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A pipe is refused at once: opening it would wait for its other end.
func TestStoreCustomSoundPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "a.wav")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip(err)
	}
	customSoundTestDir(t)
	done := make(chan error, 1)
	go func() {
		_, err := storeCustomSound(pipe, "call", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("stored a pipe")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waits for the pipe")
	}
}
