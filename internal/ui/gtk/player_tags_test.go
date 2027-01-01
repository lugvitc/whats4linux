package gtkui

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// id3Tag is an ID3v2 tag with n bytes of content.
func id3Tag(n int, footer bool) []byte {
	b := []byte{'I', 'D', '3', 4, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	head := bytes.Clone(b)
	b = append(b, make([]byte, n)...)
	if footer {
		b[5] = 0x10
		b = append(append(b, '3', 'D', 'I'), head[3:]...)
	}
	return b
}

func id3v1Tag() []byte { return append([]byte("TAG"), make([]byte, 125)...) }

// apeTag is an APEv2 tag with n bytes of items.
func apeTag(n int, header bool) []byte {
	part := func(flags uint32) []byte {
		b := binary.LittleEndian.AppendUint32([]byte("APETAGEX"), 2000)
		b = binary.LittleEndian.AppendUint32(b, uint32(n+32))
		b = binary.LittleEndian.AppendUint32(b, 1)
		return append(binary.LittleEndian.AppendUint32(b, flags), make([]byte, 8)...)
	}
	b := append(make([]byte, n), part(0)...)
	if header {
		b = append(append(part(1<<31|1<<29), make([]byte, n)...), part(1<<31)...)
	}
	return b
}

// silentMP3 is n frames of 1152 samples of silence.
func silentMP3(n int) []byte {
	return bytes.Repeat(append([]byte{0xff, 0xfb, 0x90, 0xc4}, make([]byte, 413)...), n)
}

func TestMediaTags(t *testing.T) {
	sound := bytes.Repeat([]byte("sound"), 60)
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	for name, tc := range map[string]struct {
		data   []byte
		tagged bool
	}{
		"none":              {sound, false},
		"ID3v2":             {join(id3Tag(300, false), sound), true},
		"empty ID3v2":       {join(id3Tag(0, false), sound), true},
		"ID3v2, footer":     {join(id3Tag(300, true), sound), true},
		"two ID3v2":         {join(id3Tag(20000, false), id3Tag(5, false), sound), true},
		"ID3v1":             {join(sound, id3v1Tag()), true},
		"both ID3":          {join(id3Tag(9, false), sound, id3v1Tag()), true},
		"APE":               {join(sound, apeTag(40, true)), true},
		"APE, no header":    {join(sound, apeTag(40, false)), true},
		"APE in front":      {join(apeTag(40, true), sound), true},
		"all":               {join(id3Tag(9, false), sound, apeTag(40, true), id3v1Tag()), true},
		"ID3 in the middle": {join(sound, id3Tag(9, false), sound), false},
	} {
		path := filepath.Join(t.TempDir(), "a.mp3")
		if err := os.WriteFile(path, tc.data, 0o600); err != nil {
			t.Fatal(err)
		}
		start, end, tagged := mediaTags(path)
		if tagged != tc.tagged {
			t.Errorf("%s: tagged %v", name, tagged)
		} else if tagged && !bytes.Equal(tc.data[start:end], sound) {
			t.Errorf("%s: %d to %d of %d bytes", name, start, end, len(tc.data))
		}
	}
	// What is nothing but tags, or says it is longer than the file, is opened as
	// it is.
	long := id3Tag(1000, false)
	huge := apeTag(0, false)
	binary.LittleEndian.PutUint32(huge[12:], 1<<32-1)
	for name, data := range map[string][]byte{
		"empty": nil, "short": []byte("ID"), "only ID3v2": id3Tag(3, false), "only ID3v1": id3v1Tag(), "only APE": apeTag(3, true),
		"cut ID3v2": long[:500], "huge APE": append([]byte("sound"), huge...),
	} {
		path := filepath.Join(t.TempDir(), "a.mp3")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if start, end, tagged := mediaTags(path); tagged {
			t.Errorf("%s: %d to %d of %d bytes", name, start, end, len(data))
		}
	}
	for _, path := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing"), ""} {
		if _, _, tagged := mediaTags(path); tagged {
			t.Errorf("%q has tags", path)
		}
	}
}

func FuzzMediaTags(f *testing.F) {
	f.Add(id3Tag(3, true))
	f.Add(append([]byte("x"), apeTag(3, true)...))
	f.Add(append([]byte("x"), id3v1Tag()...))
	f.Fuzz(func(t *testing.T, data []byte) {
		if start, end := mediaTagsOf(bytes.NewReader(data), int64(len(data))); start < 0 || end < 0 || end > int64(len(data)) {
			t.Fatalf("%d to %d of %d", start, end, len(data))
		}
	})
}
