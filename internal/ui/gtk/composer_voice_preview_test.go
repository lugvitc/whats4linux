package gtkui

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateVoiceWAV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preview.wav")
	if err := os.WriteFile(path, make([]byte, 44+96000), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateVoiceWAV(path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || string(b[36:40]) != "data" || binary.LittleEndian.Uint32(b[40:44]) != 96000 || binary.LittleEndian.Uint32(b[24:28]) != 48000 {
		t.Fatalf("invalid preview WAV header: %q", b[:44])
	}
}
