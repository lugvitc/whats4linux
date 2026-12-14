package backend

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"time"
)

// ErrUnknownFormat is returned by the probes for files they cannot read.
var ErrUnknownFormat = errors.New("backend: unknown media format")

const (
	probeTailBytes = 64 << 10 // Ogg: bytes read from the end for the last page
	probeMaxBoxes  = 4096     // ISO BMFF boxes / RIFF chunks walked at most
	// maxOggCandidates caps the "OggS" candidates CRC-checked in the tail
	// (a tail full of fake capture patterns would otherwise cost ~64 KiB²).
	maxOggCandidates = 1024
	maxProbeSecs     = 1 << 31 // longer durations are treated as corrupt
)

// probeDuration returns the play time of an audio or video file. It sniffs
// the container (mime is only a hint and may be ""): Ogg Opus/Vorbis (last
// page granule, minus the Opus pre-skip, / sample rate), MP4/M4A/3GP (mvhd
// v0/v1 duration / timescale) and WAV (data size / byte rate). It reads at
// most probeTailBytes from the end (Ogg) or walks at most probeMaxBoxes boxes,
// never allocating from lengths found in the file. 0, ErrUnknownFormat for
// anything else, including truncated or inconsistent files and a zero
// duration. Pure (reads r).
func probeDuration(r io.ReaderAt, size int64, mime string) (time.Duration, error) {
	_ = mime
	d, err := sniffDuration(r, size)
	if err != nil || d <= 0 {
		return 0, ErrUnknownFormat
	}
	return d, nil
}

func sniffDuration(r io.ReaderAt, size int64) (time.Duration, error) {
	var head [12]byte
	if size < int64(len(head)) || !readFull(r, head[:], 0) {
		return 0, ErrUnknownFormat
	}
	switch {
	case string(head[:4]) == "OggS":
		return probeOgg(r, size)
	case string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		return probeWAV(r, size)
	case isBMFFType(head[4:8]):
		return probeMP4(r, size)
	}
	return 0, ErrUnknownFormat
}

// probeVideoSize returns the display size (tkhd width/height, 16.16 fixed
// point) of the first video track of an ISO BMFF file; tracks whose handler
// is not "vide" are skipped, and without a handler the first track with a
// non-zero size is used. Pure (reads r).
func probeVideoSize(r io.ReaderAt, size int64) (w, h int, err error) {
	var head [8]byte
	if size < 8 || !readFull(r, head[:], 0) || !isBMFFType(head[4:8]) {
		return 0, 0, ErrUnknownFormat
	}
	budget := probeMaxBoxes
	moov, ok := findBox(r, 0, size, "moov", &budget)
	if !ok {
		return 0, 0, ErrUnknownFormat
	}
	for off := moov.body; off < moov.end && budget > 0; {
		bx, ok := readBox(r, off, moov.end)
		budget--
		if !ok {
			break
		}
		off = bx.end
		if bx.typ != "trak" {
			continue
		}
		tw, th, video, known := trackSize(r, bx, &budget)
		if tw > 0 && th > 0 && (video || !known) {
			return tw, th, nil
		}
	}
	return 0, 0, ErrUnknownFormat
}

// isAnimatedWebP reports a WebP whose VP8X header has the animation flag.
// head is the start of the file (at least 21 bytes). Pure.
func isAnimatedWebP(head []byte) bool {
	return len(head) >= 21 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP" &&
		string(head[12:16]) == "VP8X" && head[20]&0x02 != 0
}

func readFull(r io.ReaderAt, p []byte, off int64) bool {
	if off < 0 {
		return false
	}
	n, err := r.ReadAt(p, off)
	return n == len(p) && (err == nil || errors.Is(err, io.EOF))
}

// isBMFFType reports a plausible first box type of an ISO BMFF file.
func isBMFFType(t []byte) bool {
	switch string(t) {
	case "ftyp", "moov", "mdat", "free", "skip", "wide", "pnot":
		return true
	}
	return false
}

// box is one ISO BMFF box: its type, payload start and end.
type box struct {
	typ       string
	body, end int64
}

// readBox reads the box header at off; ok is false when it does not fit in
// [off, limit) or is malformed (size smaller than its header).
func readBox(r io.ReaderAt, off, limit int64) (box, bool) {
	var hdr [16]byte
	if off < 0 || limit-off < 8 || !readFull(r, hdr[:8], off) {
		return box{}, false
	}
	size := int64(binary.BigEndian.Uint32(hdr[:4]))
	bx := box{typ: string(hdr[4:8]), body: off + 8}
	switch size {
	case 0: // extends to the end
		size = limit - off
	case 1: // 64-bit size follows
		if limit-off < 16 || !readFull(r, hdr[8:16], off+8) {
			return box{}, false
		}
		large := binary.BigEndian.Uint64(hdr[8:16])
		if large > math.MaxInt64 {
			return box{}, false
		}
		size, bx.body = int64(large), off+16
	}
	if size < bx.body-off || size > limit-off {
		return box{}, false
	}
	bx.end = off + size
	return bx, true
}

// findBox returns the first box of type typ among the boxes in [off, limit).
func findBox(r io.ReaderAt, off, limit int64, typ string, budget *int) (box, bool) {
	for off < limit && *budget > 0 {
		bx, ok := readBox(r, off, limit)
		*budget--
		if !ok {
			return box{}, false
		}
		if bx.typ == typ {
			return bx, true
		}
		off = bx.end
	}
	return box{}, false
}

func probeMP4(r io.ReaderAt, size int64) (time.Duration, error) {
	budget := probeMaxBoxes
	moov, ok := findBox(r, 0, size, "moov", &budget)
	if !ok {
		return 0, ErrUnknownFormat
	}
	mvhd, ok := findBox(r, moov.body, moov.end, "mvhd", &budget)
	if !ok {
		return 0, ErrUnknownFormat
	}
	var p [32]byte
	if mvhd.end-mvhd.body < 4 || !readFull(r, p[:4], mvhd.body) {
		return 0, ErrUnknownFormat
	}
	var scale, dur uint64
	switch p[0] {
	case 0: // flags, creation, modification, timescale, duration (32-bit)
		if mvhd.end-mvhd.body < 20 || !readFull(r, p[:20], mvhd.body) {
			return 0, ErrUnknownFormat
		}
		scale, dur = uint64(binary.BigEndian.Uint32(p[12:16])), uint64(binary.BigEndian.Uint32(p[16:20]))
		if dur == math.MaxUint32 {
			return 0, ErrUnknownFormat
		}
	case 1: // creation and modification are 64-bit, duration too
		if mvhd.end-mvhd.body < 32 || !readFull(r, p[:32], mvhd.body) {
			return 0, ErrUnknownFormat
		}
		scale, dur = uint64(binary.BigEndian.Uint32(p[20:24])), binary.BigEndian.Uint64(p[24:32])
		if dur == math.MaxUint64 {
			return 0, ErrUnknownFormat
		}
	default:
		return 0, ErrUnknownFormat
	}
	return ratioDuration(dur, scale)
}

// trackSize reads a trak box: its tkhd size and whether its handler is
// "vide" (known reports that a handler was found).
func trackSize(r io.ReaderAt, trak box, budget *int) (w, h int, video, known bool) {
	for off := trak.body; off < trak.end && *budget > 0; {
		bx, ok := readBox(r, off, trak.end)
		*budget--
		if !ok {
			break
		}
		off = bx.end
		switch bx.typ {
		case "tkhd":
			w, h = tkhdSize(r, bx)
		case "mdia":
			if hdlr, ok := findBox(r, bx.body, bx.end, "hdlr", budget); ok {
				var p [12]byte
				if hdlr.end-hdlr.body >= 12 && readFull(r, p[:], hdlr.body) {
					known, video = true, string(p[8:12]) == "vide"
				}
			}
		}
	}
	return w, h, video, known
}

func tkhdSize(r io.ReaderAt, tkhd box) (int, int) {
	var v [1]byte
	if !readFull(r, v[:], tkhd.body) {
		return 0, 0
	}
	off := int64(76) // version 0: 32-bit times and duration
	if v[0] == 1 {
		off = 88
	} else if v[0] != 0 {
		return 0, 0
	}
	var p [8]byte
	if tkhd.end-tkhd.body < off+8 || !readFull(r, p[:], tkhd.body+off) {
		return 0, 0
	}
	return int(binary.BigEndian.Uint32(p[:4]) >> 16), int(binary.BigEndian.Uint32(p[4:]) >> 16)
}

func probeWAV(r io.ReaderAt, size int64) (time.Duration, error) {
	var byteRate, data uint64
	off := int64(12)
	for range probeMaxBoxes {
		var hdr [8]byte
		if size-off < 8 || !readFull(r, hdr[:], off) {
			break
		}
		n := int64(binary.LittleEndian.Uint32(hdr[4:]))
		body := off + 8
		switch string(hdr[:4]) {
		case "fmt ":
			var f [12]byte
			if n < 16 || !readFull(r, f[:], body) {
				return 0, ErrUnknownFormat
			}
			byteRate = uint64(binary.LittleEndian.Uint32(f[8:12]))
		case "data":
			// Streams often leave the size at 0 or 0xFFFFFFFF: use the file.
			data = uint64(min(n, size-body))
			if n == 0 || n == math.MaxUint32 {
				data = uint64(size - body)
			}
			if byteRate == 0 {
				return 0, ErrUnknownFormat
			}
			return ratioDuration(data, byteRate)
		}
		off = body + n + n&1
	}
	return 0, ErrUnknownFormat
}

// Ogg page header layout (RFC 3533).
const (
	oggHeaderLen = 27
	oggNoGranule = math.MaxUint64
)

func probeOgg(r io.ReaderAt, size int64) (time.Duration, error) {
	var first [oggHeaderLen + 255 + 19]byte
	n, _ := r.ReadAt(first[:min(int64(len(first)), size)], 0)
	pg, ok := parseOggPage(first[:n], false)
	if !ok || len(pg.body) < 8 {
		return 0, ErrUnknownFormat
	}
	var rate, preSkip uint64
	switch {
	case bytes.HasPrefix(pg.body, []byte("OpusHead")) && len(pg.body) >= 19:
		rate, preSkip = 48000, uint64(binary.LittleEndian.Uint16(pg.body[10:12]))
	case bytes.HasPrefix(pg.body, []byte("\x01vorbis")) && len(pg.body) >= 16:
		rate = uint64(binary.LittleEndian.Uint32(pg.body[12:16]))
	default:
		return 0, ErrUnknownFormat
	}
	tail := min(size, probeTailBytes)
	buf := make([]byte, tail)
	if !readFull(r, buf, size-tail) {
		return 0, ErrUnknownFormat
	}
	for i, tries := len(buf)-oggHeaderLen, 0; i >= 0 && tries < maxOggCandidates; i-- {
		i = bytes.LastIndex(buf[:i+4], []byte("OggS"))
		if i < 0 {
			break
		}
		tries++
		last, ok := parseOggPage(buf[i:], true)
		if !ok || last.serial != pg.serial || last.granule == oggNoGranule || last.granule == 0 {
			continue
		}
		if last.granule < preSkip {
			return 0, ErrUnknownFormat
		}
		return ratioDuration(last.granule-preSkip, rate)
	}
	return 0, ErrUnknownFormat
}

type oggPage struct {
	granule uint64
	serial  uint32
	body    []byte // first packet bytes available in the buffer
}

// parseOggPage parses the page at the start of p. With checkCRC the whole
// page must be in p and its CRC must match.
func parseOggPage(p []byte, checkCRC bool) (oggPage, bool) {
	if len(p) < oggHeaderLen || string(p[:4]) != "OggS" || p[4] != 0 {
		return oggPage{}, false
	}
	segs := int(p[26])
	if len(p) < oggHeaderLen+segs {
		return oggPage{}, false
	}
	bodyLen := 0
	for _, s := range p[oggHeaderLen : oggHeaderLen+segs] {
		bodyLen += int(s)
	}
	start := oggHeaderLen + segs
	pg := oggPage{granule: binary.LittleEndian.Uint64(p[6:14]), serial: binary.LittleEndian.Uint32(p[14:18])}
	if checkCRC {
		if len(p) < start+bodyLen {
			return oggPage{}, false
		}
		want := binary.LittleEndian.Uint32(p[22:26])
		if oggCRC(p[:start+bodyLen]) != want {
			return oggPage{}, false
		}
	}
	pg.body = p[start:min(len(p), start+bodyLen)]
	return pg, true
}

var oggCRCTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// oggCRC is the Ogg page checksum of page with its CRC field taken as zero.
func oggCRC(page []byte) uint32 {
	var c uint32
	for i, b := range page {
		if i >= 22 && i < 26 {
			b = 0
		}
		c = c<<8 ^ oggCRCTable[byte(c>>24)^b]
	}
	return c
}

// ratioDuration is n/rate seconds without overflow; ErrUnknownFormat for a
// zero rate or an implausible length.
func ratioDuration(n, rate uint64) (time.Duration, error) {
	if rate == 0 || n/rate >= maxProbeSecs {
		return 0, ErrUnknownFormat
	}
	secs, rem := n/rate, n%rate
	return time.Duration(secs)*time.Second + time.Duration(rem*uint64(time.Second)/rate), nil
}
