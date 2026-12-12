package backend

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMediaFileExt(t *testing.T) {
	for _, tc := range []struct{ mime, name, want string }{
		{"application/pdf", "report.PDF", ".pdf"},
		{"application/octet-stream", "archive.tar.gz", ".gz"},
		{"application/pdf", "noext", ".pdf"},
		{"application/pdf", "trailing.", ".pdf"},
		{"application/pdf", "toolong.abcdefghi", ".pdf"},
		{"application/pdf", "bad.p-f", ".pdf"},
		{"application/pdf", "uni.pdé", ".pdf"},
		{"video/mp4", "", ".mp4"},
		{"audio/ogg; codecs=opus", "", ".ogg"},
		{" Audio/WAV ", "", ".wav"},
		{"video/webm", "", ".webm"},
		{"image/webp", "", ".webp"},
		{"image/png", "", ".png"},
		{"weird/type", "", ".bin"},
		{"", "", ".bin"},
		{"", "x.12345678", ".bin"}, // unknown types are not kept
		{"application/zip", "x.12345678", ".zip"},
		{"application/octet-stream", "setup.EXE", ".bin"},
		{"application/x-desktop", "evil.desktop", ".bin"},
		{"text/x-shellscript", "run.sh", ".bin"},
		{"", "a.AppImage", ".bin"},
		{"", "x.bat", ".bin"}, {"", "x.cmd", ".bin"}, {"", "x.com", ".bin"}, {"", "x.scr", ".bin"},
		{"", "x.jar", ".bin"}, {"", "x.run", ".bin"}, {"", "x.py", ".bin"}, {"", "x.pl", ".bin"},
		{"application/pdf", "fine.pdf", ".pdf"},
		// Handler-run types beyond the obvious executables.
		{"", "x.jnlp", ".bin"}, {"", "x.js", ".bin"}, {"", "x.jse", ".bin"}, {"", "x.vbe", ".bin"},
		{"", "x.wsf", ".bin"}, {"", "x.wsh", ".bin"}, {"", "x.hta", ".bin"}, {"", "x.reg", ".bin"},
		{"", "x.msp", ".bin"}, {"", "x.cpl", ".bin"}, {"", "x.scf", ".bin"}, {"", "x.url", ".bin"},
		{"", "x.inf", ".bin"}, {"", "x.kdelnk", ".bin"}, {"", "x.command", ".bin"}, {"", "x.tool", ".bin"},
		{"", "x.deb", ".bin"}, {"", "x.rpm", ".bin"}, {"", "x.apk", ".bin"}, {"", "x.snap", ".bin"},
		{"", "x.pyw", ".bin"}, {"", "x.pyz", ".bin"}, {"", "x.php", ".bin"}, {"", "x.tcl", ".bin"},
		{"", "x.lua", ".bin"}, {"", "x.flatpakref", ".bin"}, {"", "x.svg", ".bin"}, {"", "x.html", ".bin"},
		{"", "x.docm", ".bin"}, {"", "x.msi", ".bin"}, {"", "x.ps1", ".bin"}, {"", "x.vbs", ".bin"},
		// A risky name falls back to the declared type's extension.
		{"application/pdf", "x.jnlp", ".pdf"}, {"text/plain", "run.sh", ".txt"},
		{"application/x-java-jnlp-file", "x.jnlp", ".bin"},
		// Inert types keep their own extension (case folded).
		{"", "a.DOCX", ".docx"}, {"", "a.xlsx", ".xlsx"}, {"", "a.odt", ".odt"}, {"", "a.csv", ".csv"},
		{"", "a.md", ".md"}, {"", "a.epub", ".epub"}, {"", "a.7z", ".7z"}, {"", "a.rar", ".rar"},
		{"", "a.zst", ".zst"}, {"", "a.heic", ".heic"}, {"", "a.flac", ".flac"}, {"", "a.mkv", ".mkv"},
	} {
		if got := mediaFileExt(tc.mime, tc.name); got != tc.want {
			t.Errorf("mediaFileExt(%q, %q) = %q, want %q", tc.mime, tc.name, got, tc.want)
		}
	}
}

func TestMediaCachePath(t *testing.T) {
	b := &Backend{paths: paths{media: "/c/media", thumbs: "/c/thumbs"}}
	for _, n := range []int{0, 31, 33} {
		if p, ok := b.mediaCachePath(bytes.Repeat([]byte{1}, n), "video/mp4", ""); ok || p != "" {
			t.Fatalf("%d-byte hash: %q %v", n, p, ok)
		}
	}
	p, ok := b.mediaCachePath(bytes.Repeat([]byte{0xab}, 32), "application/pdf", "doc.DOCX")
	if !ok || p != "/c/media/"+strings.Repeat("ab", 32)+".docx" {
		t.Fatalf("32-byte hash: %q %v", p, ok)
	}
	if p, ok := (&Backend{}).mediaCachePath(bytes.Repeat([]byte{1}, 32), "", ""); ok || p != "" {
		t.Fatalf("no media dir: %q %v", p, ok)
	}
	// Without a usable hash the path is keyed by the message.
	k := b.mediaPathFor("c@s", "id", nil, "video/mp4", "")
	if filepath.Dir(k) != "/c/media" || !strings.HasPrefix(filepath.Base(k), "k-") || !strings.HasSuffix(k, ".mp4") {
		t.Fatalf("keyed path %q", k)
	}
	if k == b.mediaPathFor("c@s", "id2", nil, "video/mp4", "") || k != b.mediaKeyedPath("c@s", "id", "video/mp4", "") {
		t.Fatal("keyed paths not per message")
	}
	if got := b.mediaPathFor("c", "i", bytes.Repeat([]byte{0xab}, 32), "application/pdf", ""); got != "/c/media/"+strings.Repeat("ab", 32)+".pdf" {
		t.Fatalf("hashed path %q", got)
	}
}

func TestThumbCachePathStable(t *testing.T) {
	b := &Backend{paths: paths{thumbs: "/c/thumbs"}}
	a := b.thumbCachePath("chat@s.whatsapp.net", "ID1")
	if a != b.thumbCachePath("chat@s.whatsapp.net", "ID1") {
		t.Fatal("not stable")
	}
	if filepath.Dir(a) != "/c/thumbs" || filepath.Ext(a) != ".jpg" || len(filepath.Base(a)) != 64+4 {
		t.Fatalf("path %q", a)
	}
	// The separator keeps ("ab","c") and ("a","bc") apart.
	if b.thumbCachePath("ab", "c") == b.thumbCachePath("a", "bc") || a == b.thumbCachePath("chat@s.whatsapp.net", "ID2") {
		t.Fatal("collision")
	}
	if strings.Contains(filepath.Base(b.thumbCachePath("../x", "../../y")), "/") {
		t.Fatal("traversal in thumb name")
	}
}

func TestMediaFileNameSanitised(t *testing.T) {
	long := strings.Repeat("é", 200) + ".pdf" // 404 bytes
	for _, tc := range []struct{ id, mime, stored, want string }{
		{"ID1", "application/pdf", "report.pdf", "report.pdf"},
		{"ID1", "application/pdf", "../../etc/passwd", "passwd"},
		{"ID1", "application/pdf", "a/b", "b"},
		{"ID1", "application/pdf", `a\b`, "b"},
		{"ID1", "application/pdf", "\x00name", "_name"},
		{"ID1", "application/pdf", "na\x07me\n.pdf", "na_me_.pdf"},
		{"ID1", "application/pdf", ".hidden", "hidden"},
		{"ID1", "application/pdf", "...", "ID1.pdf"},
		{"ID1", "application/pdf", "  ", "ID1.pdf"},
		{"ID1", "application/pdf", "dir/", "ID1.pdf"},
		{"ID1", "application/pdf", "a:b*c?.txt", "a_b_c_.txt"},
		{"ID1", "application/pdf", "bad\xffutf8.pdf", "bad_utf8.pdf"},
		{"ID1", "application/pdf", "invoice\u202Efdp.exe", "invoice_fdp.exe"},
		{"ID1", "application/pdf", "a\u202Ab\u202Bc\u202Cd\u202De", "a_b_c_d_e"},
		{"ID1", "application/pdf", "\u2066x\u2067y\u2068z\u2069.txt", "_x_y_z_.txt"},
		{"ID1", "application/pdf", "l\u200Er\u200Fm.pdf", "l_r_m.pdf"},
		{"ID1", "application/pdf", "line\u2028para\u2029.pdf", "line_para_.pdf"},
		{"ID1", "application/pdf", "soft\u00ADhyphen\uFEFF.pdf", "soft_hyphen_.pdf"},
		{"ID1", "video/mp4", "", "ID1.mp4"},
		{"ID1", "", "", "ID1.bin"},
		{"3EB0/../x", "image/jpeg", "", "3EB0_.._x.jpg"},
		{"..", "image/jpeg", "", "media.jpg"},
		{"", "audio/ogg; codecs=opus", "", "media.ogg"},
	} {
		if got := mediaDownloadName(tc.id, tc.mime, tc.stored); got != tc.want {
			t.Errorf("mediaDownloadName(%q, %q, %q) = %q, want %q", tc.id, tc.mime, tc.stored, got, tc.want)
		}
	}
	got := mediaDownloadName("ID", "application/pdf", long)
	if len(got) > 255 || !strings.HasSuffix(got, ".pdf") || !utf8.ValidString(got) {
		t.Fatalf("long name %d bytes %q", len(got), got)
	}
	// An extension longer than 16 bytes is not kept specially.
	weird := strings.Repeat("a", 250) + "." + strings.Repeat("b", 30)
	if got := mediaDownloadName("ID", "", weird); len(got) != 255 || !utf8.ValidString(got) {
		t.Fatalf("long ext %d", len(got))
	}
	longID := strings.Repeat("x", 300)
	if got := mediaDownloadName(longID, "video/mp4", ""); len(got) != 255 || !strings.HasSuffix(got, ".mp4") {
		t.Fatalf("long id %d %q", len(got), got[len(got)-8:])
	}
	for _, s := range []string{long, "../../etc/passwd", "\x00", ".x"} {
		n := mediaDownloadName("i/d", "", s)
		if strings.ContainsAny(n, "/\\\x00") || strings.HasPrefix(n, ".") || n == "" {
			t.Fatalf("unsafe %q", n)
		}
	}
}

func TestMediaDownloadNameKeepsUserExtension(t *testing.T) {
	// The cache never uses an executable extension, but the save name does.
	if got := mediaDownloadName("ID", "application/x-msdownload", "setup.exe"); got != "setup.exe" {
		t.Fatal(got)
	}
	b := &Backend{paths: paths{media: "/c/media"}}
	if p, _ := b.mediaCachePath(sha32(1), "application/x-msdownload", "setup.exe"); filepath.Ext(p) != ".bin" {
		t.Fatal(p)
	}
}

// Every extension a mime type maps to is inert or ".bin", so a cached
// file never carries a handler-run extension.
func TestMimeExtAlwaysInert(t *testing.T) {
	for _, m := range []string{
		"", "weird/type", "application/pdf", "application/zip", "text/plain", "image/png", "image/gif",
		"image/webp", "image/jpeg", "image/x-icon", "image/svg+xml", "audio/ogg", "audio/mpeg", "audio/mp4",
		"audio/aac", "audio/wav", "audio/webm", "audio/opus", "audio/flac", "audio/amr", "video/mp4",
		"video/3gpp", "video/webm", "video/quicktime", "video/x-matroska", "application/x-msdownload",
		"application/x-desktop", "application/x-shellscript", "application/java-archive",
		"application/x-java-jnlp-file", "application/vnd.android.package-archive", "text/html",
	} {
		if ext := mimeExt(m); ext != ".bin" && !inertDocExts[ext] {
			t.Errorf("mimeExt(%q) = %q, not inert", m, ext)
		}
	}
}
