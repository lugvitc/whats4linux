package backend

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// oggPageBytes builds one Ogg page with a valid CRC.
func oggPageBytes(serial uint32, seq uint32, granule uint64, headerType byte, payload []byte) []byte {
	var segs []byte
	n := len(payload)
	for n >= 255 {
		segs = append(segs, 255)
		n -= 255
	}
	segs = append(segs, byte(n))
	p := make([]byte, 27, 27+len(segs)+len(payload))
	copy(p, "OggS")
	p[5] = headerType
	binary.LittleEndian.PutUint64(p[6:], granule)
	binary.LittleEndian.PutUint32(p[14:], serial)
	binary.LittleEndian.PutUint32(p[18:], seq)
	p[26] = byte(len(segs))
	p = append(p, segs...)
	p = append(p, payload...)
	binary.LittleEndian.PutUint32(p[22:], oggCRC(p))
	return p
}

func opusHead(preSkip uint16) []byte {
	h := make([]byte, 19)
	copy(h, "OpusHead")
	h[8], h[9] = 1, 1
	binary.LittleEndian.PutUint16(h[10:], preSkip)
	binary.LittleEndian.PutUint32(h[12:], 48000)
	return h
}

func vorbisID(rate uint32) []byte {
	h := make([]byte, 30)
	copy(h, "\x01vorbis")
	h[11] = 2
	binary.LittleEndian.PutUint32(h[12:], rate)
	return h
}

// oggFile is a first page with head, filler pages and a last page at granule.
func oggFile(head []byte, granule uint64, filler int) []byte {
	var f []byte
	f = append(f, oggPageBytes(7, 0, 0, 2, head)...)
	for i := range filler {
		f = append(f, oggPageBytes(7, uint32(i+1), uint64(i*960), 0, bytes.Repeat([]byte{0x4f, 0x67, 0x67, 0x53}, 64))...)
	}
	f = append(f, oggPageBytes(7, uint32(filler+1), granule, 4, []byte{1, 2, 3})...)
	return f
}

func bmffBox(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

func mvhdV0(scale, dur uint32) []byte {
	p := make([]byte, 100)
	binary.BigEndian.PutUint32(p[12:], scale)
	binary.BigEndian.PutUint32(p[16:], dur)
	return bmffBox("mvhd", p)
}

func mvhdV1(scale uint32, dur uint64) []byte {
	p := make([]byte, 112)
	p[0] = 1
	binary.BigEndian.PutUint32(p[20:], scale)
	binary.BigEndian.PutUint64(p[24:], dur)
	return bmffBox("mvhd", p)
}

func tkhd(version byte, w, h int) []byte {
	n, off := 84, 76
	if version == 1 {
		n, off = 96, 88
	}
	p := make([]byte, n)
	p[0] = version
	binary.BigEndian.PutUint32(p[off:], uint32(w)<<16)
	binary.BigEndian.PutUint32(p[off+4:], uint32(h)<<16)
	return bmffBox("tkhd", p)
}

func hdlr(kind string) []byte {
	p := make([]byte, 24)
	copy(p[8:], kind)
	return bmffBox("hdlr", p)
}

func trak(parts ...[]byte) []byte { return bmffBox("trak", parts...) }

func mp4File(brand string, moov ...[]byte) []byte {
	return append(bmffBox("ftyp", []byte(brand+"\x00\x00\x00\x00")), bmffBox("moov", moov...)...)
}

func wavFile(byteRate uint32, dataLen int, sizeField uint32, extra ...[]byte) []byte {
	fmtChunk := make([]byte, 16)
	binary.LittleEndian.PutUint16(fmtChunk[0:], 1)
	binary.LittleEndian.PutUint16(fmtChunk[2:], 1)
	binary.LittleEndian.PutUint32(fmtChunk[4:], byteRate)
	binary.LittleEndian.PutUint32(fmtChunk[8:], byteRate)
	var f []byte
	f = append(f, "RIFF\x00\x00\x00\x00WAVE"...)
	for _, e := range extra {
		f = append(f, e...)
	}
	f = append(f, "fmt \x10\x00\x00\x00"...)
	f = append(f, fmtChunk...)
	f = append(f, "data"...)
	f = binary.LittleEndian.AppendUint32(f, sizeField)
	return append(f, make([]byte, dataLen)...)
}

func probe(data []byte, mime string) (time.Duration, error) {
	return probeDuration(bytes.NewReader(data), int64(len(data)), mime)
}

func TestProbeDuration(t *testing.T) {
	opus := oggFile(opusHead(312), 48000*7+312, 3)
	vorbis := oggFile(vorbisID(44100), 44100*3+22050, 0)
	bigTail := oggFile(opusHead(0), 48000*90, 300) // last page beyond the first 64 KiB
	odd := append([]byte("ODDC\x03\x00\x00\x00abc\x00"), []byte{}...)
	for _, tc := range []struct {
		name string
		data []byte
		mime string
		want time.Duration
	}{
		{"ogg opus pre-skip", opus, "audio/ogg; codecs=opus", 7 * time.Second},
		{"ogg vorbis", vorbis, "audio/ogg", 3500 * time.Millisecond},
		{"ogg long", bigTail, "", 90 * time.Second},
		{"mp4 v0", mp4File("isom", mvhdV0(1000, 12345)), "video/mp4", 12345 * time.Millisecond},
		{"mp4 v1", mp4File("isom", mvhdV1(90000, 90000*65)), "video/mp4", 65 * time.Second},
		{"m4a", mp4File("M4A ", bmffBox("udta"), mvhdV0(44100, 44100*4)), "audio/mp4", 4 * time.Second},
		{"3gp size-0 moov", append(bmffBox("ftyp", []byte("3gp4")), append([]byte{0, 0, 0, 0, 'm', 'o', 'o', 'v'}, mvhdV0(10, 25)...)...), "video/3gpp", 2500 * time.Millisecond},
		{"mp4 64-bit box", append(bmffBox("ftyp", []byte("isom")), append([]byte{0, 0, 0, 1, 'm', 'o', 'o', 'v', 0, 0, 0, 0, 0, 0, 0, byte(16 + len(mvhdV0(1, 3)))}, mvhdV0(1, 3)...)...), "", 3 * time.Second},
		{"wav", wavFile(16000, 32000, 32000), "audio/wav", 2 * time.Second},
		{"wav streaming size", wavFile(8000, 4000, 0xFFFFFFFF), "", 500 * time.Millisecond},
		{"wav zero size", wavFile(8000, 8000, 0), "", time.Second},
		{"wav odd chunk", wavFile(1000, 1000, 1000, odd), "", time.Second},
		{"wav short data", wavFile(1000, 500, 1000), "", 500 * time.Millisecond},
	} {
		got, err := probe(tc.data, tc.mime)
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestProbeDurationRejects(t *testing.T) {
	opus := oggFile(opusHead(312), 48000*7, 0)
	corrupt := append([]byte(nil), opus...)
	corrupt[len(corrupt)-1] ^= 0xff // last page CRC no longer matches
	noGranule := oggFile(opusHead(0), oggNoGranule, 0)
	otherSerial := append(oggPageBytes(7, 0, 0, 2, opusHead(0)), oggPageBytes(9, 1, 48000, 4, []byte{1})...)
	preSkipped := oggFile(opusHead(5000), 100, 0)
	unknownCodec := oggFile([]byte("FLAC....padding...."), 100, 0)
	shortHead := oggFile([]byte("Opus"), 100, 0)
	badVersion := append([]byte(nil), opus...)
	badVersion[4] = 1
	loop1 := append(bmffBox("ftyp", []byte("isom")), 0, 0, 0, 1, 'f', 'r', 'e', 'e', 0, 0, 0, 0, 0, 0, 0, 1)
	huge := append(bmffBox("ftyp", []byte("isom")), 0xff, 0xff, 0xff, 0xff, 'm', 'o', 'o', 'v')
	tooSmall := append(bmffBox("ftyp", []byte("isom")), 0, 0, 0, 4, 'm', 'o', 'o', 'v')
	var many []byte
	many = append(many, bmffBox("ftyp", []byte("isom"))...)
	for range 10000 {
		many = append(many, bmffBox("free")...)
	}
	many = append(many, bmffBox("moov", mvhdV0(1, 5))...)
	big64 := append(bmffBox("ftyp", []byte("isom")), 0, 0, 0, 1, 'm', 'o', 'o', 'v', 0xff, 0, 0, 0, 0, 0, 0, 0)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("hello, this is not media at all")},
		{"truncated ogg", opus[:40]},
		{"ogg bad crc", corrupt},
		{"ogg no granule", noGranule},
		{"ogg other stream", otherSerial},
		{"ogg granule < pre-skip", preSkipped},
		{"ogg unknown codec", unknownCodec},
		{"ogg short head", shortHead},
		{"ogg bad version", badVersion},
		{"ogg zero rate", oggFile(vorbisID(0), 100, 0)},
		{"ogg huge granule", oggFile(opusHead(0), 1<<62, 0)},
		{"mp4 no moov", bmffBox("ftyp", []byte("isom"))},
		{"mp4 no mvhd", mp4File("isom", bmffBox("trak"))},
		{"mp4 zero timescale", mp4File("isom", mvhdV0(0, 5))},
		{"mp4 unknown duration v0", mp4File("isom", mvhdV0(1, 0xFFFFFFFF))},
		{"mp4 unknown duration v1", mp4File("isom", mvhdV1(1, 1<<64-1))},
		{"mp4 bad version", mp4File("isom", bmffBox("mvhd", []byte{2, 0, 0, 0}))},
		{"mp4 short mvhd", mp4File("isom", bmffBox("mvhd", []byte{0, 0}))},
		{"mp4 short mvhd v0", mp4File("isom", bmffBox("mvhd", make([]byte, 10)))},
		{"mp4 short mvhd v1", mp4File("isom", bmffBox("mvhd", append([]byte{1}, make([]byte, 20)...)))},
		{"mp4 1-byte loop", loop1},
		{"mp4 box larger than file", huge},
		{"mp4 box smaller than header", tooSmall},
		{"mp4 10000 boxes", many},
		{"mp4 64-bit size overflow", big64},
		{"mp4 truncated 64-bit header", append(bmffBox("ftyp", []byte("isom")), 0, 0, 0, 1, 'm', 'o', 'o', 'v', 0)},
		{"wav no fmt", append([]byte("RIFF\x00\x00\x00\x00WAVEdata\x04\x00\x00\x00"), 1, 2, 3, 4)},
		{"wav short fmt", []byte("RIFF\x00\x00\x00\x00WAVEfmt \x04\x00\x00\x00abcd")},
		{"wav no data", []byte("RIFF\x00\x00\x00\x00WAVE")},
	} {
		if d, err := probe(tc.data, ""); !errors.Is(err, ErrUnknownFormat) || d != 0 {
			t.Errorf("%s: %v, %v", tc.name, d, err)
		}
	}
}

func TestProbeVideoSize(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		w, h int
	}{
		{"v0 video track", mp4File("isom", mvhdV0(1, 1), trak(tkhd(0, 640, 360), bmffBox("mdia", hdlr("vide")))), 640, 360},
		{"v1 video track", mp4File("isom", trak(tkhd(1, 1920, 1080), bmffBox("mdia", hdlr("vide")))), 1920, 1080},
		{"audio track first", mp4File("isom", trak(tkhd(0, 0, 0), bmffBox("mdia", hdlr("soun"))),
			trak(bmffBox("mdia", hdlr("vide")), tkhd(0, 320, 240))), 320, 240},
		{"sized non-video track skipped", mp4File("isom", trak(tkhd(0, 99, 99), bmffBox("mdia", hdlr("text"))),
			trak(tkhd(0, 100, 50))), 100, 50},
	} {
		w, h, err := probeVideoSize(bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || w != tc.w || h != tc.h {
			t.Errorf("%s: %dx%d %v", tc.name, w, h, err)
		}
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("not an mp4 file....")},
		{"no moov", bmffBox("ftyp", []byte("isom"))},
		{"audio only", mp4File("isom", trak(tkhd(0, 0, 0), bmffBox("mdia", hdlr("soun"))))},
		{"bad tkhd version", mp4File("isom", trak(bmffBox("tkhd", append([]byte{3}, make([]byte, 90)...))))},
		{"short tkhd", mp4File("isom", trak(bmffBox("tkhd", make([]byte, 20))))},
		{"empty tkhd", mp4File("isom", trak(bmffBox("tkhd")))},
		{"short hdlr", mp4File("isom", trak(tkhd(0, 0, 0), bmffBox("mdia", bmffBox("hdlr", []byte{1})), bmffBox("x")))},
		{"broken child", mp4File("isom", trak(tkhd(0, 0, 0)), []byte{0, 0, 0, 3, 'x', 'x', 'x', 'x'})},
		{"broken trak child", mp4File("isom", trak(tkhd(0, 0, 0), []byte{0, 0, 0, 2, 'x', 'x', 'x', 'x'}))},
	} {
		if w, h, err := probeVideoSize(bytes.NewReader(tc.data), int64(len(tc.data))); !errors.Is(err, ErrUnknownFormat) || w != 0 || h != 0 {
			t.Errorf("%s: %dx%d %v", tc.name, w, h, err)
		}
	}
}

func TestIsAnimatedWebP(t *testing.T) {
	head := func(chunk string, flags byte) []byte {
		h := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk + "\x0a\x00\x00\x00")
		return append(h, flags, 0, 0, 0)
	}
	if !isAnimatedWebP(head("VP8X", 0x02)) || !isAnimatedWebP(head("VP8X", 0x12)) {
		t.Fatal("animated not detected")
	}
	for _, h := range [][]byte{head("VP8X", 0x10), head("VP8 ", 0x02), head("VP8L", 0xff), head("VP8X", 0x02)[:20], nil,
		append([]byte("RIFX"), head("VP8X", 2)[4:]...)} {
		if isAnimatedWebP(h) {
			t.Fatalf("false positive %q", h)
		}
	}
}

func TestRatioDuration(t *testing.T) {
	if d, err := ratioDuration(3, 2); err != nil || d != 1500*time.Millisecond {
		t.Fatal(d, err)
	}
	if _, err := ratioDuration(1<<40, 1); err == nil {
		t.Fatal("implausible length accepted")
	}
	if d, err := ratioDuration(uint64(1<<31-1)*(1<<32-1)+(1<<32-2), 1<<32-1); err != nil || d <= 0 {
		t.Fatal("large values overflowed", d, err)
	}
}

// countingReaderAt counts the bytes requested from it.
type countingReaderAt struct {
	r     io.ReaderAt
	bytes atomic.Int64
	calls atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	c.bytes.Add(int64(len(p)))
	c.calls.Add(1)
	return c.r.ReadAt(p, off)
}

func TestProbeBoundedReads(t *testing.T) {
	var many []byte
	many = append(many, bmffBox("ftyp", []byte("isom"))...)
	for range 20000 {
		many = append(many, bmffBox("free")...)
	}
	c := &countingReaderAt{r: bytes.NewReader(many)}
	if _, err := probeDuration(c, int64(len(many)), ""); err == nil {
		t.Fatal("no error")
	}
	if c.calls.Load() > probeMaxBoxes+8 {
		t.Fatalf("%d reads for a box flood", c.calls.Load())
	}
	big := oggFile(opusHead(0), 48000, 2000)
	c = &countingReaderAt{r: bytes.NewReader(big)}
	if d, err := probeDuration(c, int64(len(big)), ""); err != nil || d != time.Second {
		t.Fatal(d, err)
	}
	if c.bytes.Load() > probeTailBytes+1024 {
		t.Fatalf("ogg read %d bytes", c.bytes.Load())
	}
}

func TestProbeOggCandidateCap(t *testing.T) {
	base := oggFile(opusHead(0), 48000*2, 0)
	within := append(append([]byte(nil), base...), bytes.Repeat([]byte("OggS"), maxOggCandidates-2)...)
	if d, err := probe(within, ""); err != nil || d != 2*time.Second {
		t.Fatalf("within the cap: %v %v", d, err)
	}
	beyond := append(append([]byte(nil), base...), bytes.Repeat([]byte("OggS"), maxOggCandidates+10)...)
	if d, err := probe(beyond, ""); !errors.Is(err, ErrUnknownFormat) || d != 0 {
		t.Fatalf("beyond the cap: %v %v", d, err)
	}
}
