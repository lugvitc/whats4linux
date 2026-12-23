package gtkui

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestVoiceRecording(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	withCacheDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	// Use a generated tone. Tests must never access the user's microphone.
	input := []string{"-re", "-f", "lavfi", "-i", "sine=frequency=440"}
	finish := make(chan struct{})
	timer := time.AfterFunc(1200*time.Millisecond, func() { close(finish) })
	defer timer.Stop()
	item, err := captureVoice(ctx, finish, nil, input...)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(item.Att.Path)
	if err != nil || item.Att.Kind != model.KindAudio || !item.Att.Voice || !isOutboxFile(tempOf(item)) || !bytes.HasPrefix(data, []byte("OggS")) || !bytes.Contains(data, []byte("OpusHead")) {
		t.Fatalf("invalid voice note %+v %v", item, err)
	}
	if head := bytes.Index(data, []byte("OpusHead")); head < 0 || len(data) < head+16 || binary.LittleEndian.Uint32(data[head+12:head+16]) != 16000 {
		t.Fatal("voice note must be encoded as 16 kHz Opus for WhatsApp phones")
	}
	if err := os.Remove(item.Att.Path); err != nil {
		t.Fatal(err)
	}
	cancelled, stop := context.WithTimeout(ctx, 120*time.Millisecond)
	defer stop()
	if item, err := captureVoice(cancelled, make(chan struct{}), nil, input...); err == nil || item.Temp {
		t.Fatal("cancelled recording was returned")
	}
	dir, _ := outboxPath()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("cancelled recording left %v: %v", files, err)
	}
}

func TestVoiceRecordingPCM(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	withCacheDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pcm := make(chan []byte)
	finish := make(chan struct{})
	go func() {
		// One second of synthetic mono S16 audio, no microphone access.
		data := make([]byte, 48000*2)
		for i := range data {
			data[i] = byte(i)
		}
		select {
		case pcm <- data:
			close(finish)
		case <-ctx.Done():
		}
	}()
	item, err := captureVoice(ctx, finish, pcm)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(item.Att.Path)
	data, err := os.ReadFile(item.Att.Path)
	if err != nil || !bytes.HasPrefix(data, []byte("OggS")) || !bytes.Contains(data, []byte("OpusHead")) {
		t.Fatalf("invalid Opus recording: %v", err)
	}
}
