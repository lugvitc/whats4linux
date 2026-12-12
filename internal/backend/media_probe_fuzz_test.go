package backend

import (
	"bytes"
	"testing"
)

// maxProbeReadBytes bounds what one probe may request: the Ogg tail and
// first page, or one 16-byte header per walked box plus fixed payloads.
const maxProbeReadBytes = probeTailBytes + 4096 + probeMaxBoxes*(16+32+12+8+1)

func FuzzProbeDuration(f *testing.F) {
	f.Add(oggFile(opusHead(312), 48000*3, 2), "audio/ogg")
	f.Add(oggFile(vorbisID(44100), 44100, 0), "")
	f.Add(mp4File("isom", mvhdV0(1000, 5000), trak(tkhd(0, 640, 360), bmffBox("mdia", hdlr("vide")))), "video/mp4")
	f.Add(mp4File("isom", mvhdV1(1, 9)), "")
	f.Add(wavFile(8000, 800, 800), "audio/wav")
	f.Add([]byte("RIFF\x00\x00\x00\x00WAVEdata\xff\xff\xff\xff"), "")
	f.Add([]byte{0, 0, 0, 1, 'f', 't', 'y', 'p', 0, 0, 0, 0, 0, 0, 0, 1}, "")
	f.Fuzz(func(t *testing.T, data []byte, mime string) {
		c := &countingReaderAt{r: bytes.NewReader(data)}
		d, err := probeDuration(c, int64(len(data)), mime)
		if err == nil && d <= 0 {
			t.Fatalf("non-positive duration %v without error", d)
		}
		if c.bytes.Load() > maxProbeReadBytes {
			t.Fatalf("probeDuration read %d bytes", c.bytes.Load())
		}
		c = &countingReaderAt{r: bytes.NewReader(data)}
		w, h, err := probeVideoSize(c, int64(len(data)))
		if err == nil && (w <= 0 || h <= 0) {
			t.Fatalf("size %dx%d without error", w, h)
		}
		if c.bytes.Load() > maxProbeReadBytes {
			t.Fatalf("probeVideoSize read %d bytes", c.bytes.Load())
		}
		_ = isAnimatedWebP(data)
	})
}
