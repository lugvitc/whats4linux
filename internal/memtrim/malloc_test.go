package memtrim

import (
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

func TestStatsAndTrim(t *testing.T) {
	info, ok := Stats()
	if ok != MallinfoSupported {
		t.Fatalf("Stats ok = %v with MallinfoSupported = %v", ok, MallinfoSupported)
	}
	if MallinfoSupported && !Glibc {
		t.Fatal("mallinfo2 supported off glibc")
	}
	if !Glibc {
		if info != (MallocInfo{}) || Trim() || SetMmapThreshold(1<<20) {
			t.Fatal("malloc calls do something off glibc")
		}
		return
	}
	Trim() // released or not, it must not crash
	if !ok {
		if info != (MallocInfo{}) {
			t.Fatalf("Stats without mallinfo2 = %+v, want zero", info)
		}
		return
	}
	if info.Arena <= 0 || info.InUse <= 0 || info.InUse > info.Arena {
		t.Fatalf("implausible mallinfo2: %+v", info)
	}
}

func TestSetMmapThreshold(t *testing.T) {
	if !Glibc {
		t.Skip("glibc only")
	}
	for _, n := range []int{-1, maxMmapThreshold + 1, 1 << 40} {
		if SetMmapThreshold(n) {
			t.Errorf("SetMmapThreshold(%d) accepted", n)
		}
	}
	// glibc's default, pinned (turns the dynamic threshold off; harmless
	// for the rest of the test binary).
	if !SetMmapThreshold(128 << 10) {
		t.Fatal("SetMmapThreshold(128 KiB) refused")
	}
	if want := 4 << 20 * (strconv.IntSize / 8); maxMmapThreshold != want {
		t.Fatalf("maxMmapThreshold = %d, want %d for %d-bit", maxMmapThreshold, want, strconv.IntSize)
	}
	if !SetMmapThreshold(maxMmapThreshold) {
		t.Fatalf("SetMmapThreshold(%d) refused", maxMmapThreshold)
	}
	if !SetMmapThreshold(128 << 10) {
		t.Fatal("SetMmapThreshold(128 KiB) refused")
	}
}

const smapsSample = `55d0c0a00000-55d0c0a21000 r--p 00000000 103:06 1234567                    /usr/bin/w4l test
Size:                132 kB
Rss:                 128 kB
Private_Dirty:         0 kB
VmFlags: rd mr mw me sd
55d0c1000000-55d0c2000000 rw-p 00000000 00:00 0                          [heap]
Size:              16384 kB
Rss:               12000 kB
Private_Dirty:     11000 kB
VmFlags: rd wr mr mw me ac sd
7f0000000000-7f0004000000 rw-p 00000000 00:00 0
Size:              65536 kB
Rss:                4000 kB
Private_Dirty:      3000 kB
7f0004000000-7f0005000000 rw-p 00000000 00:00 0                          [anon:go heap]
Rss:                 100 kB
Private_Dirty:       100 kB
7ffd00000000-7ffd00021000 rw-p 00000000 00:00 0                          [stack]
Rss:                  64 kB
Private_Dirty:        64 kB
Rss:  bogus kB
Rss:  -5 kB
THPeligible:    0
`

func TestParseSmaps(t *testing.T) {
	s, err := parseSmaps(strings.NewReader(smapsSample))
	if err != nil {
		t.Fatal(err)
	}
	want := Smaps{Heap: 12000 << 10, Anon: 4100 << 10, File: 128 << 10, Other: 64 << 10,
		Dirty: (11000 + 3000 + 100 + 64) << 10, Mapped: 5}
	if s != want {
		t.Fatalf("parseSmaps = %+v\nwant %+v", s, want)
	}
}

func TestParseSmapsEdges(t *testing.T) {
	// Field lines before any header are ignored; an empty listing is zero.
	s, err := parseSmaps(strings.NewReader("Rss: 10 kB\nPrivate_Dirty: 4 kB\n"))
	if err != nil || s != (Smaps{}) {
		t.Fatalf("orphan fields: %+v, %v", s, err)
	}
	if s, err := parseSmaps(strings.NewReader("")); err != nil || s != (Smaps{}) {
		t.Fatalf("empty: %+v, %v", s, err)
	}
	// Header look-alikes that are not headers.
	for _, line := range []string{
		"VmFlags: rd wr mr mw me ac sd",
		"aaaa-bbbb rw-p 0 00:00 notanumber",
		"aaaa-bbbb rwxpq 0 00:00 0",
		"aaaa-bbbb: rw-p 0 00:00 0",
		"a b c d",
	} {
		if _, ok := mappingKind(line); ok {
			t.Errorf("mappingKind(%q) is a header", line)
		}
	}
	// A read error is returned.
	if _, err := parseSmaps(iotest.ErrReader(iotest.ErrTimeout)); err == nil {
		t.Fatal("read error swallowed")
	}
	// A line longer than the scanner's limit is an error, not a hang.
	if _, err := parseSmaps(strings.NewReader(strings.Repeat("x", 2<<20))); err == nil {
		t.Fatal("over-long line accepted")
	}
}

func TestReadSmaps(t *testing.T) {
	s, err := ReadSmaps()
	if err != nil {
		t.Skipf("no /proc/self/smaps: %v", err)
	}
	if s.Mapped == 0 || s.File == 0 || s.Anon+s.Heap == 0 {
		t.Fatalf("implausible smaps of this process: %+v", s)
	}
}
