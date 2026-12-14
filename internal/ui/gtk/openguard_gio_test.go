package gtkui

import (
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Tests of the GIO content-type check (gioInert) with the real GIO guess:
// they need the host's shared-mime-info and skip cleanly without it.
// Pure otherwise (race-safe).

// requireMimeDB skips the test when GIO cannot tell the types it relies on
// (no or an old shared-mime-info). CI must not skip silently: with
// W4L_REQUIRE_MIMEDB=1 (set it in CI, with shared-mime-info installed) a
// missing database fails the test instead.
func requireMimeDB(t *testing.T) {
	t.Helper()
	skip := t.Skipf
	if os.Getenv("W4L_REQUIRE_MIMEDB") == "1" {
		skip = t.Fatalf
	}
	for name, want := range map[string]string{
		"x.png": "image/png", "x.pdf": "application/pdf", "x.txt": "text/plain",
	} {
		if got := contentTypeGuess(name, nil); got != want {
			skip("no MIME database: %s guessed as %q", name, got)
			return
		}
	}
	if got := contentTypeGuess("x.md", []byte(svgPayload)); got != "image/svg+xml" {
		skip("the MIME database does not sniff SVG (%q)", got)
	}
}

const svgPayload = `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">` +
	`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`

func pngChunk(typ, data string) string {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(b, typ+data...)
	return string(binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE([]byte(typ+data))))
}

var pngIHDR = "\x89PNG\r\n\x1a\n" + pngChunk("IHDR", "\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")

// at puts s at offset off of a pad-filled head of n bytes.
func at(prefix string, off int, s string, n int, pad byte) string {
	b := []byte(prefix + strings.Repeat(string(pad), max(0, n-len(prefix))))
	copy(b[off:], s)
	return string(b)
}

// gioVerdict runs the check the launcher's guard runs on a cached file.
func gioVerdict(t *testing.T, name, content string) bool {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	head, err := readHead(p, openSniffBytes)
	if err != nil {
		t.Fatal(err)
	}
	return gioInert(filepath.Base(p), head)
}

// The reviewer's probes: each passes the signature check (or would under
// an extension that sniffs), yet GIO opens it as a scriptable or other
// type. Each must be refused.
func TestOpenGuardGIOProbesRefused(t *testing.T) {
	requireMimeDB(t)
	ogg := "OggS\x00\x02" + strings.Repeat("\x00", 20)
	probes := []struct{ name, content string }{
		{"abc.md", svgPayload}, // → image/svg+xml (a browser)
		{"abc.md", "<!DOCTYPE NETSCAPE-Bookmark-file-1>\n<HTML>"},     // → bookmarks
		{"abc.md", `<?xml version="1.0"?>` + "\n<!DOCTYPE nzb><nzb>"}, // → x-nzb
		{"abc.md", "<?php system($_GET['c']); ?>\n"},                  // → x-php
		{"abc.png", pngIHDR + pngChunk("tEXt", "Comment\x00"+svgPayload)},
		{"abc.ogg", ogg + svgPayload}, {"abc.opus", ogg + svgPayload}, {"abc.oga", ogg + svgPayload},
		{"abc.weba", "\x1a\x45\xdf\xa3\x42\x86\x81\x01" + svgPayload},
		{"abc.png", at(pngIHDR, 2089, "StarWriter", 3000, 0)}, // → vnd.stardivision.writer
		{"abc.md", at("# notes\n", 2089, "StarWriter", 3000, ' ')},
		{"abc.svg", svgPayload},            // the excluded type itself
		{"abc.html", "<html><script>"},     // ditto
		{"abc.bin", "\x7fELF\x02\x01\x01"}, // no inert type
		{"abc", "%PDF-1.7\n"},              // no glob: GIO sniffs, the name alone gives nothing
	}
	for _, p := range probes {
		if gioVerdict(t, p.name, p.content) {
			t.Errorf("%s holding %.40q: GIO check passed", p.name, p.content)
		}
	}
	// The same through the guard: saved to Downloads, not launched.
	e := newSaveEnv(t)
	for i, p := range probes[4:9] {
		local := filepath.Join(t.TempDir(), p.name)
		if err := os.WriteFile(local, []byte(p.content), 0o644); err != nil {
			t.Fatal(err)
		}
		e.toasts, e.svc.name = nil, "probe"+string(rune('a'+i))+filepath.Ext(p.name)
		var end []error
		md := &model.Media{State: model.MediaReady, LocalPath: local}
		checkAndLaunch(e.h, model.Chat{}, docMsg("p"+string(rune('a'+i)), md), *md, func(err error) { end = append(end, err) })
		e.until(t, func() bool { return len(end) > 0 })
		if len(e.launched) != 0 || !slices.Equal(e.toasts, []string{"Saved instead of opening " + e.svc.name}) {
			t.Fatalf("%s: launched %v toasts %v", p.name, e.launched, e.toasts)
		}
	}
}

// Legitimate files of every allowlisted family still pass (where the MIME
// database has no glob for .weba it is saved, not opened, and skipped).
func TestOpenGuardGIOLegitFiles(t *testing.T) {
	requireMimeDB(t)
	for ext, head := range goodHeads {
		if ext == ".weba" && contentTypeGuess("x.weba", nil) == "application/octet-stream" {
			continue
		}
		content := head
		if ext == ".png" {
			content = pngIHDR + pngChunk("IEND", "")
		}
		if !gioVerdict(t, "abc"+ext, content) {
			sniffed, glob := contentTypeGuess("abc"+ext, []byte(content)), contentTypeGuess("abc"+ext, nil)
			t.Errorf("%s refused: sniffed %q, glob %q", ext, sniffed, glob)
		}
	}
	// Unique-glob text types are not sniffed: SVG text in a .txt opens as
	// text.
	for _, ext := range []string{".txt", ".csv", ".log"} {
		if !gioVerdict(t, "abc"+ext, svgPayload) {
			t.Errorf("%s with markup refused", ext)
		}
	}
	// End to end: a real PDF launches.
	e := newSaveEnv(t)
	var end []error
	checkAndLaunch(e.h, model.Chat{}, readyDoc("ok", "report.pdf"), e.svc.fetch, func(err error) { end = append(end, err) })
	e.until(t, func() bool { return len(end) > 0 })
	if len(e.launched) != 1 {
		t.Fatalf("a PDF was not launched: toasts %v", e.toasts)
	}
}

func TestInertContentType(t *testing.T) {
	for mime, want := range map[string]bool{
		"application/pdf": true, "image/png": true, "IMAGE/JPEG": true, "audio/ogg": true, "video/mp4": true,
		"text/plain": true, "text/csv": true, "application/zip": true, "application/vnd.rar": true,
		"application/vnd.oasis.opendocument.text": true, "application/x-compressed-tar": true,
		"image/svg+xml": false, "image/svg+xml-compressed": false, "image/x-svg": false,
		"application/xhtml+xml": false, "text/html": false, "text/markdown": false, "application/xml": false,
		"text/xml": false, "audio/x-ms-asx": false, "video/x-ms-wvx+xml": false, "application/x-php": false,
		"application/x-mozilla-bookmarks": false, "application/x-nzb": false, "application/octet-stream": false,
		"application/vnd.stardivision.writer": false, "application/x-desktop": false, "": false,
		// Playlists point the player at other files or URLs; PostScript and
		// Windows metafiles are programs for their renderers. Refused
		// whatever the host's MIME database calls them.
		"audio/x-mpegurl": false, "audio/mpegurl": false, "application/vnd.apple.mpegurl": false,
		"application/x-mpegurl": false, "audio/x-scpls": false, "audio/scpls": false, "audio/x-ms-wax": false,
		"video/x-ms-wvx": false, "video/x-ms-wmx": false, "video/x-ms-asx": false, "audio/x-pn-realaudio": false,
		"audio/x-pn-realaudio-plugin": false, "application/vnd.ms-wpl": false, "audio/x-m3u": false, "audio/m3u": false,
		"image/x-eps": false, "image/eps": false, "image/x-gzeps": false, "image/x-bzeps": false,
		"image/x-wmf": false, "image/wmf": false, "image/x-emf": false, "image/emf": false,
		"application/postscript": false, "image/x-xcf": true, "Audio/X-MpegURL": false,
		"audio/x-mpegurl; charset=utf-8": false, "video/vnd.mpegurl": false, "video/x-mpegurl": false, "image/png; x=y": true,
	} {
		if got := inertContentType(mime); got != want {
			t.Errorf("inertContentType(%q) = %v, want %v", mime, got, want)
		}
	}
}

// With a fake guess: a sniffed type that is neither the glob's nor a
// subtype of it is refused even when inert; empty guesses are refused.
func TestOpenGuardGIOAgreement(t *testing.T) {
	prev := contentTypeGuess
	t.Cleanup(func() { contentTypeGuess = prev })
	cases := []struct {
		sniffed, glob string
		want          bool
	}{
		{"application/pdf", "application/pdf", true},
		{"image/png", "application/pdf", false}, // inert, but not what the name says
		{"image/svg+xml", "image/svg+xml", false},
		{"", "application/pdf", false},
		{"application/pdf", "", false},
		{"application/pdf", "application/octet-stream", false}, // the name gives no type
	}
	for _, c := range cases {
		contentTypeGuess = func(_ string, data []byte) string {
			if data == nil {
				return c.glob
			}
			return c.sniffed
		}
		if got := gioInert("x", []byte("x")); got != c.want {
			t.Errorf("sniffed %q glob %q: %v", c.sniffed, c.glob, got)
		}
	}
}
