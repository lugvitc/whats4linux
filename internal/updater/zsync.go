package updater

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/md4" //nolint:staticcheck // the zsync format uses MD4; SHA-256 decides at the end
)

// A .zsync file lists the checksums of a file's blocks. Comparing them with
// the AppImage that is running now tells which blocks are missing, so an
// update only downloads those. The format is the one AppImage tools use
// (zsyncmake writes it in scripts/build-appimage.sh).

const (
	maxIndexBytes  = 16 << 20
	maxIndexHeader = 8 << 10
	minBlockSize   = 512
	maxBlockSize   = 1 << 20

	// Gaps up to this size between two missing parts are downloaded with
	// them: a further request costs more than these bytes.
	mergeGap = 128 << 10
)

var errBadIndex = errors.New("updater: damaged .zsync file")

// blockIndex is a parsed .zsync file.
type blockIndex struct {
	blockSize int
	length    int64
	seq       int // blocks in a row that must match (1 or 2)
	weakLen   int // bytes kept of the rolling checksum (1-4)
	strongLen int // bytes kept of the MD4 (3-16)
	weak      []uint32
	strong    []byte // strongLen bytes per block
}

func (x *blockIndex) blocks() int { return len(x.weak) }

func (x *blockIndex) strongOf(i int) []byte { return x.strong[i*x.strongLen : (i+1)*x.strongLen] }

// weakMask keeps the bits of a rolling checksum the index stores.
func (x *blockIndex) weakMask() uint32 { return uint32(1<<(8*uint(x.weakLen)) - 1) }

// parseIndex reads a .zsync file. Its URL is ignored on purpose: only the
// release's own asset address is ever downloaded.
func parseIndex(r io.Reader) (*blockIndex, error) {
	br := bufio.NewReader(io.LimitReader(r, maxIndexBytes))
	head := map[string]string{}
	for size := 0; ; {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("%w: header: %v", errBadIndex, err)
		}
		if size += len(line); size > maxIndexHeader {
			return nil, fmt.Errorf("%w: header too long", errBadIndex)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("%w: header line without a colon", errBadIndex)
		}
		head[k] = strings.TrimSpace(v)
	}
	if head["zsync"] == "" {
		return nil, fmt.Errorf("%w: not a zsync file", errBadIndex)
	}
	x := &blockIndex{}
	var err error
	if x.blockSize, err = strconv.Atoi(head["Blocksize"]); err != nil ||
		x.blockSize < minBlockSize || x.blockSize > maxBlockSize || x.blockSize&(x.blockSize-1) != 0 {
		return nil, fmt.Errorf("%w: block size %q", errBadIndex, head["Blocksize"])
	}
	if x.length, err = strconv.ParseInt(head["Length"], 10, 64); err != nil || x.length <= 0 || x.length > maxDownloadBytes {
		return nil, fmt.Errorf("%w: length %q", errBadIndex, head["Length"])
	}
	lens := strings.Split(head["Hash-Lengths"], ",")
	if len(lens) != 3 {
		return nil, fmt.Errorf("%w: hash lengths %q", errBadIndex, head["Hash-Lengths"])
	}
	for i, l := range []struct {
		to       *int
		min, max int
	}{{&x.seq, 1, 2}, {&x.weakLen, 1, 4}, {&x.strongLen, 3, 16}} {
		if *l.to, err = strconv.Atoi(strings.TrimSpace(lens[i])); err != nil || *l.to < l.min || *l.to > l.max {
			return nil, fmt.Errorf("%w: hash lengths %q", errBadIndex, head["Hash-Lengths"])
		}
	}

	n := int((x.length + int64(x.blockSize) - 1) / int64(x.blockSize))
	x.weak = make([]uint32, n)
	x.strong = make([]byte, 0, n*x.strongLen)
	rec := make([]byte, x.weakLen+x.strongLen)
	for i := range x.weak {
		if _, err := io.ReadFull(br, rec); err != nil {
			return nil, fmt.Errorf("%w: %d of %d blocks", errBadIndex, i, n)
		}
		var w [4]byte
		copy(w[4-x.weakLen:], rec)
		x.weak[i] = binary.BigEndian.Uint32(w[:])
		x.strong = append(x.strong, rec[x.weakLen:]...)
	}
	if _, err := br.ReadByte(); err != io.EOF {
		return nil, fmt.Errorf("%w: data after the last block", errBadIndex)
	}
	return x, nil
}

// rolling is zsync's rolling checksum: the two 16-bit halves of weak.
type rolling struct{ a, b uint16 }

func rollingOf(p []byte) rolling {
	var s rolling
	n := len(p)
	for i, c := range p {
		s.a += uint16(c)
		s.b += uint16(n-i) * uint16(c)
	}
	return s
}

// roll moves the window one byte: out leaves, in enters.
func (s *rolling) roll(out, in byte, blockSize uint16) {
	s.a += uint16(in) - uint16(out)
	s.b += s.a - blockSize*uint16(out)
}

func (s rolling) sum() uint32 { return uint32(s.a)<<16 | uint32(s.b) }

func strongSum(p []byte) []byte {
	h := md4.New()
	h.Write(p)
	return h.Sum(nil)
}

// seedChunk is how much of the seed is in memory at a time.
const seedChunk = 4 << 20

// matchSeed finds the blocks of x that the seed (size bytes) already holds.
// The result maps each block to its offset in the seed (-1 = must be
// downloaded).
func (x *blockIndex) matchSeed(ctx context.Context, seed io.ReaderAt, size int64) ([]int64, error) {
	at := make([]int64, x.blocks())
	for i := range at {
		at[i] = -1
	}
	bs := x.blockSize
	mask := x.weakMask()
	byWeak := make(map[uint32][]int32, x.blocks())
	filter := make([]uint64, 1<<18) // 16 M bits: most offsets end here
	bit := func(w uint32) (int, uint64) {
		h := w * 0x9E3779B1 >> 8
		return int(h >> 6), 1 << (h & 63)
	}
	for i, w := range x.weak {
		byWeak[w] = append(byWeak[w], int32(i))
		n, b := bit(w)
		filter[n] |= b
	}

	// The window looks at buf[pos:pos+bs]; the block after it is in buf too.
	buf := make([]byte, seedChunk+2*bs)
	for off := int64(0); off < size; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := seed.ReadAt(buf[:min(int64(len(buf)), size-off)], off)
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("updater: read the running AppImage: %w", err)
		}
		if n == 0 {
			break // the file became shorter
		}
		// zsync fills the last block up with zeros.
		clear(buf[n:])
		pos, last := 0, min(n-1, seedChunk)
		for s := rollingOf(buf[:bs]); pos <= last; {
			w := s.sum() & mask
			if f, b := bit(w); filter[f]&b != 0 && x.matchAt(at, byWeak[w], buf[pos:], off+int64(pos)) {
				if pos += bs; pos <= last {
					s = rollingOf(buf[pos : pos+bs])
				}
				continue
			}
			s.roll(buf[pos], buf[pos+bs], uint16(bs))
			pos++
		}
		off += int64(pos)
	}
	return at, nil
}

// matchAt records which of the blocks ids start at p, which is at off in the
// seed, and reports whether there are any.
func (x *blockIndex) matchAt(at []int64, ids []int32, p []byte, off int64) bool {
	if len(ids) == 0 {
		return false
	}
	bs, found := x.blockSize, false
	strong := strongSum(p[:bs])[:x.strongLen]
	for _, id := range ids {
		i := int(id)
		if !bytes.Equal(strong, x.strongOf(i)) {
			continue
		}
		// With short checksums (seq 2) a block counts only next to another match.
		if x.seq == 2 && (i == 0 || at[i-1] != off-int64(bs)) {
			next := p[bs : 2*bs]
			if i+1 == x.blocks() || rollingOf(next).sum()&x.weakMask() != x.weak[i+1] ||
				!bytes.Equal(strongSum(next)[:x.strongLen], x.strongOf(i+1)) {
				continue
			}
		}
		found = true
		if at[i] < 0 {
			at[i] = off
		}
	}
	return found
}

// span is a part of the new file, end exclusive.
type span struct{ from, to int64 }

// missing joins the blocks not found in the seed into download ranges.
func (x *blockIndex) missing(at []int64) []span {
	var out []span
	for i, a := range at {
		if a >= 0 {
			continue
		}
		from := int64(i) * int64(x.blockSize)
		to := min(from+int64(x.blockSize), x.length)
		if n := len(out); n > 0 && from-out[n-1].to <= mergeGap {
			out[n-1].to = to
			continue
		}
		out = append(out, span{from, to})
	}
	return out
}

func spanBytes(spans []span) (n int64) {
	for _, s := range spans {
		n += s.to - s.from
	}
	return n
}
