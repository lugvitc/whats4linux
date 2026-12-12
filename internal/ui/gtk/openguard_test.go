package gtkui

import (
	"encoding/binary"
	"strings"
	"testing"
)

// Pure tests of the open guard (openguard.go); race-safe.

// zipEntry is a zip local file header (method 0 = stored) whose first
// member is name holding data.
func zipEntry(name string, method uint16, data string) string {
	h := make([]byte, 30)
	copy(h, "PK\x03\x04")
	binary.LittleEndian.PutUint16(h[8:], method)
	binary.LittleEndian.PutUint32(h[18:], uint32(len(data)))
	binary.LittleEndian.PutUint32(h[22:], uint32(len(data)))
	binary.LittleEndian.PutUint16(h[26:], uint16(len(name)))
	return string(h) + name + data
}

// zipHead is a zip whose first member is name (deflated, no data).
func zipHead(name string) string { return zipEntry(name, 8, "") }

func ftyp(brand string) string { return "\x00\x00\x00\x18ftyp" + brand + "\x00\x00\x00\x00" }

func bmp(dib uint32) string {
	h := make([]byte, 18)
	copy(h, "BM")
	binary.LittleEndian.PutUint32(h[2:], 1000)
	binary.LittleEndian.PutUint32(h[10:], 14+dib)
	binary.LittleEndian.PutUint32(h[14:], dib)
	return string(h)
}

const (
	odtMime  = "application/vnd.oasis.opendocument.text"
	odsMime  = "application/vnd.oasis.opendocument.spreadsheet"
	odpMime  = "application/vnd.oasis.opendocument.presentation"
	epubMime = "application/epub+zip"
)

// goodHeads is a correct signature for every allowlisted extension.
var goodHeads = map[string]string{
	".pdf": "%PDF-1.7\n",
	".rtf": "{\\rtf1\\ansi",
	".doc": oleMagic, ".xls": oleMagic, ".ppt": oleMagic,
	".docx": zipHead("[Content_Types].xml"), ".xlsx": zipHead("xl/workbook.xml"), ".pptx": zipHead("_rels/.rels"),
	".odt": zipEntry("mimetype", 0, odtMime), ".ods": zipEntry("mimetype", 0, odsMime),
	".odp": zipEntry("mimetype", 0, odpMime), ".epub": zipEntry("mimetype", 0, epubMime),
	".zip": zipHead("photos/1.jpg"),
	".7z":  "7z\xbc\xaf\x27\x1c\x00\x04",
	".rar": "Rar!\x1a\x07\x00",
	".gz":  "\x1f\x8b\x08\x00", ".tgz": "\x1f\x8b\x08\x08",
	".xz":  "\xfd7zXZ\x00\x00",
	".bz2": "BZh91AY&SY",
	".zst": "\x28\xb5\x2f\xfd\x04",
	".tar": strings.Repeat("a", 100) + strings.Repeat("\x00", 157) + "ustar\x0000",
	".jpg": "\xff\xd8\xff\xe0\x00\x10JFIF", ".jpeg": "\xff\xd8\xff\xe1",
	".png":  "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR",
	".gif":  "GIF89a\x01\x00",
	".webp": "RIFF\x00\x00\x00\x00WEBPVP8 ",
	".bmp":  bmp(40),
	".tif":  "II*\x00\x08\x00", ".tiff": "MM\x00*\x00\x08",
	".heic": ftyp("heic"), ".heif": ftyp("mif1"), ".avif": ftyp("avif"),
	".mp4": ftyp("isom"), ".m4v": ftyp("M4V "), ".m4a": ftyp("M4A "), ".3gp": ftyp("3gp5"),
	".mov": "\x00\x00\x00\x08wide\x00\x00\x00\x00mdat",
	".mkv": "\x1a\x45\xdf\xa3\x9f", ".webm": "\x1a\x45\xdf\xa3\x01", ".weba": "\x1a\x45\xdf\xa3\x42",
	".ogg": "OggS\x00\x02", ".oga": "OggS\x00\x02", ".opus": "OggS\x00\x02",
	".flac": "fLaC\x00\x00\x00\x22",
	".wav":  "RIFF\x24\x00\x00\x00WAVEfmt ",
	".avi":  "RIFF\x00\x00\x00\x00AVI LIST",
	".amr":  "#!AMR\n\x3c",
	".mp3":  "\xff\xfb\x90\x64",
	".aac":  "\xff\xf1\x50\x80\x02\x1f\xfc",
	".txt":  "hello\n", ".md": "# Notes\n\n- one", ".log": "2026-12-12 12:00 ok\n", ".csv": "a,b\n1,2\n",
}

// families of extensions that share one format.
var sameFamily = [][]string{
	{".doc", ".xls", ".ppt"}, {".docx", ".xlsx", ".pptx"}, {".gz", ".tgz"}, {".jpg", ".jpeg"},
	{".tif", ".tiff"}, {".heic", ".heif", ".avif", ".mp4", ".m4v", ".m4a", ".3gp", ".mov"},
	{".mkv", ".webm", ".weba"}, {".ogg", ".oga", ".opus"}, {".txt", ".md", ".log", ".csv"},
}

func familyOf(ext string) int {
	for i, f := range sameFamily {
		for _, e := range f {
			if e == ext {
				return i
			}
		}
	}
	return -1 - len(ext) - int(ext[1]) // unique enough per extension
}

func zipBased(ext string) bool {
	switch ext {
	case ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".epub":
		return true
	}
	return false
}

func TestGoodHeadsCoverTheAllowlist(t *testing.T) {
	for ext := range safeOpenExts {
		if _, ok := goodHeads[ext]; !ok {
			t.Errorf("no signature test for %s", ext)
		}
	}
	for ext := range goodHeads {
		if !safeOpenExts[ext] {
			t.Errorf("%s tested but not allowlisted", ext)
		}
	}
}

func TestHeadMatchesItsOwnFamilyOnly(t *testing.T) {
	for ext, head := range goodHeads {
		if !headMatches(ext, []byte(head)) {
			t.Errorf("%s: its own signature %q refused", ext, head)
		}
		if !safeToOpen("file"+ext, "/c/abc"+ext, "", []byte(head)) {
			t.Errorf("%s: safeToOpen refused its own signature", ext)
		}
		for other, oh := range goodHeads {
			if other == ext || familyOf(other) == familyOf(ext) || ext == ".zip" && zipBased(other) {
				continue
			}
			if headMatches(ext, []byte(oh)) {
				t.Errorf("%s accepts %s content %q", ext, other, oh)
			}
		}
	}
	if headMatches(".exe", []byte("MZ")) || headMatches("", nil) {
		t.Error("non-allowlisted extension matched")
	}
}

// Hostile content under every allowlisted extension is saved, not opened:
// markup and PostScript (opened by content-sniffing handlers as the
// excluded format), programs, junk. Text types accept text only.
func TestHostileContentUnderEveryExtension(t *testing.T) {
	text := map[string]string{
		"html":       "<!DOCTYPE html><html><script>alert(1)</script>",
		"flat odf":   `<?xml version="1.0"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"><office:scripts/>`,
		"postscript": "%!PS-Adobe-3.0\n/x { } def",
		"svg":        `<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`,
		"plain":      "just some words",
		"mhtml":      "MIME-Version: 1.0\r\nContent-Type: multipart/related",
	}
	binaryJunk := map[string]string{
		"elf":       "\x7fELF\x02\x01\x01\x00",
		"pe":        "MZ\x90\x00\x03\x00",
		"mach-o":    "\xcf\xfa\xed\xfe\x07\x00",
		"class":     "\xca\xfe\xba\xbe\x00\x00",
		"script":    "#!/bin/sh\nrm -rf ~\n",
		"desktop":   "[Desktop Entry]\nExec=sh -c x\n",
		"kde":       "# x\n[KDE Desktop Entry]\nExec=x\n",
		"jar":       zipHead("META-INF/MANIFEST.MF"),
		"apk":       zipHead("AndroidManifest.xml"),
		"dex":       zipHead("classes.dex"),
		"junk":      "\x00\x01\x02\x03\x04\x05\x06\x07",
		"utf16 nul": "\xff\xfe\x00\x00\x01\x00",
		"utf16 bad": "\xff\xfe\x00\xd8\x41\x00", // a lone high surrogate
		"utf16 low": "\xfe\xff\xdc\x00\x00\x41",
		"amr-ish":   "#!AMRX\nrm -rf ~", // not exactly the AMR header
		"empty":     "",
	}
	for ext := range safeOpenExts {
		isText := familyOf(ext) == familyOf(".txt")
		for what, head := range text {
			got := safeToOpen("file"+ext, "/c/abc"+ext, "", []byte(head))
			if want := isText && what != "postscript"; got != want {
				t.Errorf("%s holding %s: safeToOpen = %v", ext, what, got)
			}
		}
		for what, head := range binaryJunk {
			if what == "empty" && isText {
				continue // an empty text file is harmless
			}
			if safeToOpen("file"+ext, "/c/abc"+ext, "", []byte(head)) {
				t.Errorf("%s holding %s opened", ext, what)
			}
		}
	}
}

func TestSignatureEdges(t *testing.T) {
	bad := []struct{ ext, head string }{
		// BMP: "BM" alone, a bad DIB size, non-zero reserved, offset inside the headers.
		{".bmp", "BM"}, {".bmp", "BMxxxxxxxxxxxxxxxxxx"}, {".bmp", bmp(41)},
		{".bmp", func() string { b := []byte(bmp(40)); b[6] = 1; return string(b) }()},
		{".bmp", func() string { b := []byte(bmp(40)); binary.LittleEndian.PutUint32(b[10:], 20); return string(b) }()},
		// MP3: sync bits only, reserved version, layer 0, bad bitrate or sample rate, bad ID3.
		{".mp3", "\xff\xe0"}, {".mp3", "\xff\xe0\x00\x00"}, {".mp3", "\xff\xe8\x90\x00"}, {".mp3", "\xff\xf9\x90\x00"},
		{".mp3", "\xff\xfb\x00\x00"}, {".mp3", "\xff\xfb\xf0\x00"}, {".mp3", "\xff\xfb\x9c\x00"},
		{".mp3", "ID3\x05\x00\x00\x00\x00\x00\x00"}, {".mp3", "ID3\x04\xff\x00\x00\x00\x00\x00"},
		{".mp3", "ID3\x04\x00\x00\x80\x00\x00\x00"}, {".mp3", "ID3"},
		// AAC: a layer that is not 0, a bad sample rate.
		{".aac", "\xff\xf3\x50\x80\x00\x00\x00"}, {".aac", "\xff\xf1\x3c\x80\x00\x00\x00"}, {".aac", "\xff\xf1"},
		// ISO media: a bad box size, an unprintable brand, a QuickTime atom outside .mov.
		{".mp4", "\x00\x00\x00\x08ftypisom\x00\x00\x00\x00"}, {".mp4", "\xff\x00\x00\x00ftypisom"},
		{".mp4", "\x00\x00\x00\x18ftyp\x00\x01\x02\x03"}, {".mp4", "\x00\x00\x00\x08wide\x00\x00\x00\x00"},
		{".mp4", "ftyp"}, {".mov", "\x00\x00\x00\x04moov\x00\x00\x00\x00"},
		// Containers: the right magic is not enough on a short or wrong head.
		{".png", "\x89PNG\r\n\x1a\n"}, {".gif", "GIF8"}, {".bz2", "BZh91AY"}, {".bz2", "BZh01AY&SY"},
		{".tar", strings.Repeat("\x00", 257) + "ustaX\x00"}, {".tar", "ustar"}, {".gz", "\x1f\x8b\x07"},
		{".rar", "Rar!\x1a\x07\x02"}, {".ogg", "OggS\x01"}, {".zip", "PK\x05\x06"}, {".zip", "PK\x05\x06" + strings.Repeat("\x00", 30)},
		{".wav", "RIFF\x00\x00\x00\x00AVI "}, {".webp", "RIFF"},
		// Packages: the wrong first member or mimetype.
		{".odt", zipEntry("mimetype", 0, odsMime)}, {".odt", zipEntry("mimetype", 8, odtMime)},
		{".odt", zipEntry("content.xml", 0, odtMime)}, {".epub", zipEntry("mimetype", 0, odtMime)},
		{".odt", zipEntry("mimetype", 0, odtMime)[:40]}, // stored data cut off
		{".docx", zipHead("photos/1.jpg")}, {".xlsx", zipHead("word/document.xml")}, {".docx", "PK\x03\x04"},
		{".docx", zipHead("[Content_Types].xml")[:31]},
	}
	for _, c := range bad {
		if headMatches(c.ext, []byte(c.head)) {
			t.Errorf("headMatches(%s, %q) = true", c.ext, c.head)
		}
	}
	good := []struct{ ext, head string }{
		{".bmp", bmp(12)}, {".bmp", bmp(124)},
		{".mp3", "ID3\x03\x00\x00\x00\x00\x00\x00"}, {".mp3", "\xff\xf3\x40\x00"}, // MPEG-2 layer III
		{".aac", "ID3\x04\x00\x00\x00\x00\x00\x00"}, {".aac", "\xff\xf9\x50\x80\x00\x00\x00"},
		{".mov", ftyp("qt  ")}, {".mov", "\x00\x00\x00\x01mdat\x00\x00\x00\x00"}, {".mov", "\x00\x00\x08\x00moov\x00\x00\x00\x6cmvhd"},
		{".tar", strings.Repeat("\x00", 257) + "ustar  \x00"}, {".zip", "PK\x05\x06" + strings.Repeat("\x00", 18)},
		{".rar", "Rar!\x1a\x07\x01\x00"}, {".bz2", "BZh9\x17rE8P\x90"}, {".amr", "#!AMR-WB\n"},
		{".docx", zipHead("word/document.xml")}, {".pptx", zipHead("docProps/app.xml")},
		{".txt", ""}, {".txt", "\xef\xbb\xbfwith a bom"}, {".csv", "caf\xc3"}, {".md", "tab\there\r\n\f"},
		{".txt", "\xff\xfeh\x00i\x00"}, {".txt", "\xfe\xff\x00h\x00i"}, {".txt", "\xff\xfe\x3d\xd8\x00\xde"}, // emoji pair
		{".txt", "\xff\xfeh\x00\x3d\xd8"}, // a pair cut at the end
		{".txt", "\xff\xfeh"},             // an odd trailing byte
	}
	for _, c := range good {
		if !headMatches(c.ext, []byte(c.head)) {
			t.Errorf("headMatches(%s, %q) = false", c.ext, c.head)
		}
	}
	// Text types refuse PostScript and other formats' text-like signatures.
	for _, h := range []string{"%!PS-Adobe-3.0", "%!", goodHeads[".pdf"], goodHeads[".rtf"], goodHeads[".bz2"], goodHeads[".amr"]} {
		for ext := range textExts {
			if headMatches(ext, []byte(h)) {
				t.Errorf("%s accepts %q", ext, h)
			}
		}
	}
	// Text controls other than tab, CR, LF and form feed are not text.
	for _, h := range []string{"a\x00b", "a\x1bb", "\x07", "bad \xff\xfe utf-8", "\xff\xfe\x07\x00"} {
		if headMatches(".txt", []byte(h)) {
			t.Errorf("text %q accepted", h)
		}
	}
}

func TestRiskyToOpen(t *testing.T) {
	type tc struct{ name, cache, mime, head string }
	pdf := goodHeads[".pdf"]
	// Handler-run types (each as the message name and as the cache name)
	// are never launched, whatever they contain.
	blockedExts := []string{
		".desktop", ".sh", ".bash", ".zsh", ".fish", ".exe", ".msi", ".bat", ".cmd", ".com", ".scr",
		".pif", ".jar", ".appimage", ".run", ".bin", ".elf", ".out", ".py", ".pl", ".rb", ".ps1",
		".vbs", ".lnk", ".so", ".jnlp", ".js", ".jse", ".vbe", ".wsf", ".wsh", ".hta", ".reg",
		".msp", ".cpl", ".scf", ".url", ".inf", ".kdelnk", ".command", ".tool", ".deb", ".rpm",
		".apk", ".snap", ".flatpak", ".flatpakref", ".flatpakrepo", ".pyw", ".pyz", ".php", ".tcl",
		".lua", ".svg", ".html", ".htm", ".xhtml", ".docm", ".xlsm", ".pptm", ".iso", ".dmg", ".ps",
		".eps", "",
	}
	var blocked []tc
	for _, ext := range blockedExts {
		blocked = append(blocked,
			tc{"file" + ext, "/c/abc.pdf", "", pdf},
			tc{"file.pdf", "/c/abc" + ext, "", pdf},
			tc{"FILE" + strings.ToUpper(ext), "/c/abc.pdf", "", pdf},
		)
	}
	blocked = append(blocked,
		// Declared types that are not inert.
		tc{"a.pdf", "/c/a.pdf", "application/x-executable", pdf},
		tc{"a.pdf", "/c/a.pdf", "application/x-shellscript; charset=utf-8", pdf},
		tc{"a.zip", "/c/a.zip", "application/java-archive", goodHeads[".zip"]},
		tc{"a.zip", "/c/a.zip", "application/vnd.android.package-archive", goodHeads[".zip"]},
		tc{"a.pdf", "/c/a.pdf", "application/x-desktop", pdf},
		tc{"a.pdf", "/c/a.pdf", "Image/SVG+xml", pdf},
		tc{"a.pdf", "/c/a.pdf", "application/postscript", pdf},
		tc{"a.txt", "/c/a.txt", "text/x-python", "print(1)"},
		tc{"a.txt", "/c/a.txt", "text/html", "hi"},
		tc{"a.pdf", "/c/a.pdf", "application/x-java-jnlp-file", pdf},
		// Mixed: an allowed name with a risky cache name and the reverse,
		// and names that only look allowed.
		tc{"report.pdf", "/c/abc.bin", "application/pdf", pdf},
		tc{"report.pdf", "/c/abc.jnlp", "", pdf},
		tc{"app.flatpakref", "/c/abc.bin", "", "[Flatpak Ref]\nName=x"},
		tc{"app.flatpakref", "/c/abc.txt", "text/plain", "[Flatpak Ref]\nName=x"},
		tc{"invoice‮fdp.exe", "/c/abc.pdf", "application/pdf", pdf},
		tc{"x.desktop.", "/c/a.pdf", "", pdf},
		tc{"dir/evil.sh", "/c/a.pdf", "", pdf},
		// The cache extension decides the expected format: a PDF in a
		// ".txt" cache file, text in a ".pdf" one.
		tc{"a.pdf", "/c/a.txt", "", pdf + "\x00\xff"},
		tc{"a.pdf", "/c/a.pdf", "application/pdf", "%!PS-Adobe-3.0"},
		tc{"a.docx", "/c/a.docx", "", "<html><body>"},
	)
	for _, c := range blocked {
		if safeToOpen(c.name, c.cache, c.mime, []byte(c.head)) {
			t.Errorf("safeToOpen(%q, %q, %q, %q) = true", c.name, c.cache, c.mime, c.head)
		}
	}
	allowed := []tc{
		{"report.pdf", "/c/a.pdf", "application/pdf", pdf},
		{"REPORT.PDF", "/c/a.pdf", "Application/PDF; x=y", pdf},
		{"a.pdf", "/c/a.pdf", "application/octet-stream", pdf},
		{"letter.docx", "/c/a.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", goodHeads[".docx"]},
		{"a.odt", "/c/a.odt", odtMime, goodHeads[".odt"]},
		{"book.epub", "/c/a.epub", epubMime, goodHeads[".epub"]},
		{"notes.txt", "/c/a.txt", "text/plain", "hello"},
		// Media sent without a name: the cache name and content decide.
		{"", "/c/abc.jpg", "image/jpeg", goodHeads[".jpg"]},
		{"", "/c/abc.ogg", "audio/ogg; codecs=opus", goodHeads[".ogg"]},
		{"", "/c/abc.mp4", "video/mp4", goodHeads[".mp4"]},
		{"voice.amr", "/c/abc.amr", "audio/amr", goodHeads[".amr"]},
	}
	for _, c := range allowed {
		if !safeToOpen(c.name, c.cache, c.mime, []byte(c.head)) {
			t.Errorf("safeToOpen(%q, %q, %q, %q) = false", c.name, c.cache, c.mime, c.head)
		}
	}
	if safeToOpen("", "/c/abc.bin", "", []byte(pdf)) {
		t.Error("nameless .bin opened")
	}
	// Short heads never index out of range.
	for ext := range safeOpenExts {
		for _, h := range []string{"", "P", "PK\x03\x04", zipHead("x")[:29], "RIFF", "#", "\xff", "BM", "ID3", "\x00\x00\x00"} {
			_ = headMatches(ext, []byte(h))
		}
	}
}

func TestProgramHeadAMRExact(t *testing.T) {
	for h, want := range map[string]bool{
		"#!AMR\n": false, "#!AMR-WB\n": false, "#!AMR": true, "#!AMRX\n": true, "#!AMR-WB": true,
		"#!/usr/bin/env python": true, "#": false, "": false,
	} {
		if got := programHead([]byte(h)); got != want {
			t.Errorf("programHead(%q) = %v, want %v", h, got, want)
		}
	}
}
