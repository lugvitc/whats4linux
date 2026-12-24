package voip

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func annexBNAUL(nalType byte, payload ...byte) []byte {
	out := []byte{0, 0, 0, 1, nalType}
	return append(out, payload...)
}

func TestAnnexBReaderSplitsAccessUnits(t *testing.T) {
	frame1 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x67, 0x64, 0x00)...)
	frame1 = append(frame1, annexBNAUL(0x68, 0xee)...)
	frame1 = append(frame1, annexBNAUL(0x65, 1, 2, 3)...)
	frame2 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 4, 5)...)
	frame3 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 6)...)
	stream := append(append(append([]byte(nil), frame1...), frame2...), frame3...)

	// One-byte reads catch start codes split across Fill boundaries.
	p := &annexBReader{r: iotest.OneByteReader(bytes.NewReader(stream))}
	var got [][]byte
	for {
		au, err := p.nextAU()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, au)
	}
	if len(got) != 3 {
		t.Fatalf("access units %d, want 3", len(got))
	}
	// Every AU must carry its AUD, SPS/PPS (when present) and slice NAL.
	for i, want := range [][][]byte{
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x67, 0x64, 0x00), annexBNAUL(0x68, 0xee), annexBNAUL(0x65, 1, 2, 3)},
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 4, 5)},
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 6)},
	} {
		for _, nal := range want {
			if !bytes.Contains(got[i], nal) {
				t.Fatalf("AU %d missing NAL %x: %x", i, nal, got[i])
			}
		}
	}
	if bytes.Contains(got[0], []byte{0x41}) || bytes.Contains(got[1], []byte{0x65}) {
		t.Fatalf("access units mixed frames: %x / %x", got[0], got[1])
	}
}

func TestAnnexBReaderThreeByteStartCodes(t *testing.T) {
	stream := []byte{
		0, 0, 1, 0x09, 0x10,
		0, 0, 1, 0x67, 0x42,
		0, 0, 1, 0x65, 0xaa,
		0, 0, 1, 0x09, 0x10,
		0, 0, 1, 0x41, 0xbb,
	}
	p := &annexBReader{r: bytes.NewReader(stream)}
	au1, err := p.nextAU()
	if err != nil {
		t.Fatal(err)
	}
	au2, err := p.nextAU()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(au1, []byte{0x65, 0xaa}) || bytes.Contains(au1, []byte{0x41, 0xbb}) {
		t.Fatalf("AU1 = %x", au1)
	}
	if !bytes.Contains(au2, []byte{0x41, 0xbb}) {
		t.Fatalf("AU2 = %x", au2)
	}
}

func TestCameraFFmpegArgs(t *testing.T) {
	args, err := cameraFFmpegArgs()
	if err != nil {
		t.Skipf("camera input unsupported on this OS: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"libx264", "-tune zerolatency", "aud=1", "repeat-headers=1", "bframes=0", "-f h264 pipe:1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("camera args missing %q: %v", want, args)
		}
	}
}
