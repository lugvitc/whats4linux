package gtkui

// Opening sound files with tags. Since GTK 4.24 its media backend reads files
// through a source of its own that gives the stream no ID. With GStreamer 1.28
// the element that takes an ID3 or APE tag off a file then has one ID for the
// stream and the player another, and decodebin3 ends the process ("assertion
// failed: (collection)"): any MP3 file from a music player. Such a file is
// opened as its bytes between the tags.

import (
	"bytes"
	"encoding/binary"
	"io"
	"log"
	"os"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// tagFreeStream is the file without its tags, nil when it has none or GTK can
// open it as it is.
func tagFreeStream(path string) gio.InputStreamer {
	if gtk.GetMajorVersion() == 4 && gtk.GetMinorVersion() < 23 { // 4.23: on the way to 4.24
		return nil
	}
	start, end, tagged := mediaTags(path)
	if !tagged {
		return nil
	}
	m, err := glib.NewMappedFile(path, false)
	if err != nil {
		log.Printf("media: a file with tags: %v", customSoundCause(err))
		return nil
	}
	all := m.Bytes()
	if uint64(end) > uint64(all.Size()) { // it got shorter meanwhile
		return nil
	}
	return gio.NewMemoryInputStreamFromBytes(glib.NewBytesFromBytes(all, uint(start), uint(end-start)))
}

// mediaTags gives the part of the file between the tags around it; tagged
// reports whether there are any, and something between them.
func mediaTags(path string) (start, end int64, tagged bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return 0, 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	start, end = mediaTagsOf(f, st.Size())
	return start, end, end-start < st.Size() && start < end
}

const (
	id3v1Size     = 128
	id3HeaderSize = 10
	apeFooterSize = 32 // and its header
)

func mediaTagsOf(f io.ReaderAt, size int64) (start, end int64) {
	end = size
	read := func(at, n int64) []byte { // nil: not within what is left
		b := make([]byte, n)
		if at < start || at+n > end {
			return nil
		}
		if _, err := f.ReadAt(b, at); err != nil && err != io.EOF {
			return nil
		}
		return b
	}
	// ape is the whole size of an APE tag with this header or footer, which counts
	// the items and the footer.
	ape := func(b []byte) int64 {
		if !bytes.HasPrefix(b, []byte("APETAGEX")) {
			return 0
		}
		n := int64(binary.LittleEndian.Uint32(b[12:]))
		if binary.LittleEndian.Uint32(b[20:])&(1<<31) != 0 { // it has a header
			n += apeFooterSize
		}
		return max(n, apeFooterSize)
	}
	for start < end { // tags can follow each other
		if b := read(start, id3HeaderSize); b != nil && bytes.HasPrefix(b, []byte("ID3")) {
			n := int64(id3HeaderSize)
			n += int64(b[6]&0x7f)<<21 | int64(b[7]&0x7f)<<14 | int64(b[8]&0x7f)<<7 | int64(b[9]&0x7f)
			if b[5]&0x10 != 0 { // a footer, too
				n += id3HeaderSize
			}
			start += n
			continue
		}
		if n := ape(read(start, apeFooterSize)); n > 0 {
			start += n
			continue
		}
		break
	}
	for start < end {
		if bytes.HasPrefix(read(end-id3v1Size, id3v1Size), []byte("TAG")) {
			end -= id3v1Size
			continue
		}
		if n := ape(read(end-apeFooterSize, apeFooterSize)); n > 0 {
			end -= n
			continue
		}
		break
	}
	return start, max(end, 0)
}
