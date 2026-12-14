package memtrim

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
)

// Smaps sums the resident set of a process's mappings by kind, in bytes.
type Smaps struct {
	Heap   int64 // the brk heap ([heap])
	Anon   int64 // other anonymous private mappings (Go heap, glibc arenas, big mmapped blocks)
	File   int64 // file-backed mappings (libraries, the binary, mapped files)
	Other  int64 // stacks, vdso and other named pseudo-mappings
	Dirty  int64 // private dirty pages over all mappings
	Mapped int   // number of mappings
}

// ReadSmaps reads /proc/self/smaps.
func ReadSmaps() (Smaps, error) {
	f, err := os.Open("/proc/self/smaps")
	if err != nil {
		return Smaps{}, err
	}
	defer f.Close()
	return parseSmaps(f)
}

type smapsKind int

const (
	kindNone smapsKind = iota
	kindHeap
	kindAnon
	kindFile
	kindOther
)

// parseSmaps sums the Rss and Private_Dirty fields of an smaps listing.
func parseSmaps(r io.Reader) (Smaps, error) {
	var s Smaps
	kind := kindNone
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if k, ok := mappingKind(line); ok {
			kind = k
			s.Mapped++
			continue
		}
		if kind == kindNone {
			continue
		}
		if v, ok := field(line, "Rss:"); ok {
			switch kind {
			case kindHeap:
				s.Heap += v
			case kindAnon:
				s.Anon += v
			case kindFile:
				s.File += v
			default:
				s.Other += v
			}
		} else if v, ok := field(line, "Private_Dirty:"); ok {
			s.Dirty += v
		}
	}
	return s, sc.Err()
}

// mappingKind classifies an smaps header line
// ("start-end perms offset dev inode [path]"); ok is false for field lines.
func mappingKind(line string) (smapsKind, bool) {
	f := strings.Fields(line)
	if len(f) < 5 || !strings.Contains(f[0], "-") || strings.HasSuffix(f[0], ":") || len(f[1]) != 4 {
		return kindNone, false
	}
	if _, err := strconv.ParseUint(f[4], 10, 64); err != nil {
		return kindNone, false
	}
	path := ""
	if len(f) > 5 {
		path = strings.Join(f[5:], " ")
	}
	switch {
	case path == "[heap]":
		return kindHeap, true
	case path == "" || strings.HasPrefix(path, "[anon:"):
		return kindAnon, true
	case strings.HasPrefix(path, "["):
		return kindOther, true
	default:
		return kindFile, true
	}
}

// field parses "Name:   123 kB" into bytes.
func field(line, name string) (int64, bool) {
	rest, ok := strings.CutPrefix(line, name)
	if !ok {
		return 0, false
	}
	rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB"))
	kb, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || kb < 0 {
		return 0, false
	}
	return kb << 10, true
}
