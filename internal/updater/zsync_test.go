package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makeIndex writes the .zsync file of data like zsyncmake.
func makeIndex(data []byte, blockSize, seq, weakLen, strongLen int) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "zsync: 0.6.3\nFilename: x\nBlocksize: %d\nLength: %d\nHash-Lengths: %d,%d,%d\nURL: http://elsewhere.invalid/x\nSHA-1: 0\n\n",
		blockSize, len(data), seq, weakLen, strongLen)
	for from := 0; from < len(data); from += blockSize {
		block := make([]byte, blockSize)
		copy(block, data[from:])
		w := rollingOf(block).sum()
		b.Write([]byte{byte(w >> 24), byte(w >> 16), byte(w >> 8), byte(w)}[4-weakLen:])
		b.Write(strongSum(block)[:strongLen])
	}
	return b.Bytes()
}

func noise(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// rebuild does what an update does and returns the new file and how many
// bytes had to be downloaded.
func rebuild(t *testing.T, x *blockIndex, seed, data []byte) ([]byte, int64) {
	t.Helper()
	at, err := x.matchSeed(t.Context(), bytes.NewReader(seed), int64(len(seed)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "new"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := x.copyKnown(f, bytes.NewReader(seed), at); err != nil {
		t.Fatal(err)
	}
	parts := x.missing(at)
	for _, p := range parts {
		if _, err := f.WriteAt(data[p.from:p.to], p.from); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return got, spanBytes(parts)
}

func TestRebuildFromOldVersion(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	old := noise(r, 3<<20+777)
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	for _, c := range []struct {
		name      string
		seed, new []byte
		max       int64 // bytes to download
	}{
		{"same file", old, old, 0},
		{"some bytes inserted near the start", old, join(old[:1000], noise(r, 300), old[1000:]), 8192},
		{"a part exchanged", old, join(old[:1<<20], noise(r, 200<<10), old[1<<20+150<<10:]), 210 << 10},
		{"a part removed", old, join(old[:1<<20], old[2<<20:]), 8192},
		{"parts swapped", old, join(old[2<<20:], old[:2<<20]), 8192},
		{"new data at the end", old, join(old, noise(r, 5000)), 10 << 10},
		{"shorter", old, old[:100_001], 4096},
		{"all new", old, noise(r, 1<<20), 1 << 20},
		{"no old file", nil, old, int64(len(old))},
		{"old file smaller than a block", old[:100], old, int64(len(old))},
		{"equal blocks", bytes.Repeat([]byte{7}, 50_000), bytes.Repeat([]byte{7}, 500_000), 4096},
		{"zeros up to the last byte", make([]byte, 4096*3), make([]byte, 4096*9+1), 0},
		{"one byte", []byte{9}, []byte{9}, 0},
	} {
		for _, h := range [][3]int{{1, 4, 8}, {2, 2, 4}, {2, 3, 3}, {1, 4, 16}} {
			x, err := parseIndex(bytes.NewReader(makeIndex(c.new, 4096, h[0], h[1], h[2])))
			if err != nil {
				t.Fatal(err)
			}
			got, need := rebuild(t, x, c.seed, c.new)
			if !bytes.Equal(got, c.new) {
				t.Errorf("%s %v: wrong file", c.name, h)
			}
			if need > c.max+2*mergeGap*int64(h[0]-1) {
				t.Errorf("%s %v: %d bytes to download, want at most %d", c.name, h, need, c.max)
			}
		}
	}
}

// The old file is read in chunks: blocks across their borders count too.
func TestRebuildAcrossChunks(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	old := noise(r, 2*seedChunk+12345)
	for _, shift := range []int{0, 1, 2047, 2048, 4095} {
		data := append(noise(r, shift), old...)
		x, err := parseIndex(bytes.NewReader(makeIndex(data, 2048, 1, 4, 8)))
		if err != nil {
			t.Fatal(err)
		}
		if got, need := rebuild(t, x, old, data); !bytes.Equal(got, data) || need > 4096 {
			t.Errorf("shift %d: right=%v, %d bytes to download", shift, bytes.Equal(got, data), need)
		}
	}
}

func TestRebuildRandomEdits(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 150 {
		old := noise(r, r.IntN(200_000))
		data := bytes.Clone(old)
		for range r.IntN(6) {
			at := r.IntN(len(data) + 1)
			cut := r.IntN(min(5000, len(data)-at) + 1)
			data = bytes.Join([][]byte{data[:at], noise(r, r.IntN(3000)), data[at+cut:]}, nil)
		}
		if len(data) == 0 {
			continue
		}
		x, err := parseIndex(bytes.NewReader(makeIndex(data, 512<<r.IntN(4), 1+i%2, 2+r.IntN(3), 4+r.IntN(8))))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := rebuild(t, x, old, data); !bytes.Equal(got, data) {
			t.Fatalf("case %d: wrong file", i)
		}
	}
}

// The real tool agrees with us (it is installed where the AppImage is built).
func TestIndexOfZsyncmake(t *testing.T) {
	tool, err := exec.LookPath("zsyncmake")
	if err != nil {
		t.Skip("no zsyncmake")
	}
	r := rand.New(rand.NewPCG(7, 8))
	old := noise(r, 1<<20)
	data := bytes.Join([][]byte{old[:300_000], noise(r, 10_000), old[310_500:]}, nil)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tool, "-u", "http://x/x", "-o", "x.zsync", "x")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "x.zsync"))
	if err != nil {
		t.Fatal(err)
	}
	x, err := parseIndex(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got, need := rebuild(t, x, old, data); !bytes.Equal(got, data) || need > 30_000 {
		t.Fatalf("right=%v, %d bytes to download", bytes.Equal(got, data), need)
	}
}

func TestMergedParts(t *testing.T) {
	x := &blockIndex{blockSize: 64 << 10, length: 10*64<<10 - 5, weak: make([]uint32, 10)}
	at := []int64{-1, 0, 0, -1, 0, 0, 0, -1, -1, -1}
	// Two known blocks (128 KB) between missing ones are fetched too, three are not.
	got := x.missing(at)
	if len(got) != 2 || got[0] != (span{0, 4 * 64 << 10}) || got[1] != (span{7 * 64 << 10, 10*64<<10 - 5}) {
		t.Fatalf("%v", got)
	}
	if n := spanBytes(got); n != 7*64<<10-5 {
		t.Fatalf("%d bytes", n)
	}
}

func TestDamagedIndex(t *testing.T) {
	good := string(makeIndex(bytes.Repeat([]byte("whats4linux"), 1000), 2048, 1, 4, 8))
	if _, err := parseIndex(strings.NewReader(good)); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]string{
		"empty":            "",
		"web page":         "<!DOCTYPE html>\n<html>\n\n",
		"no version":       strings.Replace(good, "zsync:", "other:", 1),
		"no blank line":    "zsync: 0.6.3\nBlocksize: 2048\n",
		"endless header":   "zsync: 0.6.3\n" + strings.Repeat("A: b\n", 4000) + "\n",
		"block size":       strings.Replace(good, "Blocksize: 2048", "Blocksize: 2000", 1),
		"tiny blocks":      strings.Replace(good, "Blocksize: 2048", "Blocksize: 1", 1),
		"huge blocks":      strings.Replace(good, "Blocksize: 2048", "Blocksize: 1073741824", 1),
		"no block size":    strings.Replace(good, "Blocksize: 2048\n", "", 1),
		"negative length":  strings.Replace(good, "Length: 11000", "Length: -1", 1),
		"length zero":      strings.Replace(good, "Length: 11000", "Length: 0", 1),
		"huge length":      strings.Replace(good, "Length: 11000", "Length: 99999999999999", 1),
		"longer file":      strings.Replace(good, "Length: 11000", "Length: 999999", 1),
		"two hash lengths": strings.Replace(good, "1,4,8", "1,4", 1),
		"hash lengths":     strings.Replace(good, "1,4,8", "1,x,8", 1),
		"no checksum":      strings.Replace(good, "1,4,8", "1,4,0", 1),
		"long checksum":    strings.Replace(good, "1,4,8", "1,5,8", 1),
		"cut off":          good[:len(good)-1],
		"too long":         good + "x",
	} {
		if _, err := parseIndex(strings.NewReader(s)); !errors.Is(err, errBadIndex) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzParseIndex(f *testing.F) {
	f.Add(makeIndex([]byte("hello"), 512, 1, 4, 8))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if x, err := parseIndex(bytes.NewReader(raw)); err == nil {
			_, _ = x.matchSeed(t.Context(), bytes.NewReader(raw), int64(len(raw)))
		}
	})
}

type brokenFile struct{ error }

func (b brokenFile) ReadAt([]byte, int64) (int, error) { return 0, b.error }

func TestSeedErrors(t *testing.T) {
	x, err := parseIndex(bytes.NewReader(makeIndex([]byte("hello"), 512, 1, 4, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.matchSeed(t.Context(), brokenFile{os.ErrPermission}, 1000); !errors.Is(err, os.ErrPermission) {
		t.Errorf("unreadable: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := x.matchSeed(ctx, strings.NewReader("hello"), 5); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	// Shorter than it was a moment ago.
	if at, err := x.matchSeed(t.Context(), strings.NewReader(""), 5000); err != nil || at[0] != -1 {
		t.Errorf("shrunk: %v %v", at, err)
	}
	f, err := os.Open(os.DevNull) // not writable
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := x.copyKnown(f, strings.NewReader("hello"), []int64{0}); err == nil {
		t.Error("wrote to a read-only file")
	}
}
