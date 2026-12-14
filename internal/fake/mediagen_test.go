package fake

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func decodePNG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png: %v", err)
	}
	return img
}

func TestGenPNG(t *testing.T) {
	for _, c := range []struct{ w, h, ww, wh int }{{640, 360, 640, 360}, {360, 640, 360, 640}, {1, 1, 1, 1}, {0, -5, 1, 1}, {9000, 2, maxGenSide, 2}} {
		img := decodePNG(t, genPNG(c.w, c.h, 3, 1, false))
		if b := img.Bounds(); b.Dx() != c.ww || b.Dy() != c.wh {
			t.Errorf("%dx%d -> %v", c.w, c.h, b)
		}
	}
	if !bytes.Equal(genPNG(50, 40, 9, 2, false), genPNG(50, 40, 9, 2, false)) {
		t.Error("not deterministic")
	}
	if bytes.Equal(genPNG(50, 40, 9, 2, false), genPNG(50, 40, 10, 2, false)) {
		t.Error("seed ignored")
	}
	st := decodePNG(t, genPNG(64, 64, 1, 1, true))
	if _, _, _, a := st.At(0, 0).RGBA(); a != 0 {
		t.Error("sticker corner not transparent")
	}
	if _, _, _, a := st.At(32, 32).RGBA(); a == 0 {
		t.Error("sticker centre transparent")
	}
}

func TestThumbSize(t *testing.T) {
	for _, c := range []struct{ w, h, tw, th int }{{640, 360, 96, 54}, {360, 640, 54, 96}, {8, 8, 8, 8}, {96, 96, 96, 96}, {5000, 10, 96, 1}, {10, 5000, 1, 96}} {
		if tw, th := thumbSize(c.w, c.h); tw != c.tw || th != c.th {
			t.Errorf("%dx%d -> %dx%d", c.w, c.h, tw, th)
		}
	}
}

func TestGenWAV(t *testing.T) {
	for _, d := range []time.Duration{0, 7 * time.Second, 192 * time.Second, -time.Second} {
		data := genWAV(d)
		got, err := wavDuration(data)
		if err != nil || got != max(d, 0) {
			t.Errorf("%v -> %v %v", d, got, err)
		}
	}
	if _, err := wavDuration([]byte("RIFF")); err == nil {
		t.Error("short")
	}
	bad := append([]byte(nil), genWAV(time.Second)...)
	copy(bad[28:32], []byte{0, 0, 0, 0})
	if _, err := wavDuration(bad); err == nil {
		t.Error("zero byte rate")
	}
}

func TestGenPDF(t *testing.T) {
	data := genPDF(`Report (final) \ ünïcode`)
	s := string(data)
	if !strings.HasPrefix(s, "%PDF-1.4\n") || !strings.HasSuffix(s, "%%EOF\n") || !strings.Contains(s, `Report \(final\) \\ ?n?code`) {
		t.Fatalf("pdf %q", s)
	}
	// the xref offsets point at the objects
	i := strings.Index(s, "xref\n")
	lines := strings.Split(s[i:], "\n")
	for n := 1; n <= 5; n++ {
		off, err := strconv.Atoi(lines[2+n][:10])
		if err != nil || !strings.HasPrefix(s[off:], strconv.Itoa(n)+" 0 obj") {
			t.Errorf("object %d offset %d", n, off)
		}
	}
}

func TestWriteAssets(t *testing.T) {
	if err := writeAssets("", nil); err != nil {
		t.Fatal(err)
	}
	if err := writeAssets("", map[string][]byte{"a": nil}); err == nil {
		t.Error("empty dir accepted")
	}
	dir := filepath.Join(t.TempDir(), "media")
	if err := writeAssets(dir, map[string][]byte{"a.png": []byte("A"), "b.wav": []byte("B")}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", fi.Mode())
	}
	if fi, _ := os.Stat(filepath.Join(dir, "a.png")); fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode())
	}
	for _, bad := range []string{"", ".", "..", "sub/x", "../x"} {
		if err := writeAssets(dir, map[string][]byte{bad: nil}); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	// a symlink at a target is replaced, not followed
	outside := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(outside, []byte("keep"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "c.png"))
	if err := writeAssets(dir, map[string][]byte{"c.png": []byte("C")}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(outside); string(data) != "keep" {
		t.Fatal("symlink followed")
	}
	if fi, _ := os.Lstat(filepath.Join(dir, "c.png")); fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("symlink kept")
	}
	// a symlinked media dir is refused
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(dir, link)
	if err := writeAssets(link, map[string][]byte{"a": nil}); err == nil {
		t.Error("symlinked dir accepted")
	}
	// the dir path is a file
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o600)
	if err := writeAssets(file, map[string][]byte{"a": nil}); err == nil {
		t.Error("file as dir accepted")
	}
	if err := writeAssets(filepath.Join(file, "x"), map[string][]byte{"a": nil}); err == nil {
		t.Error("dir under a file accepted")
	}
	// read-only dir: the temp file cannot be created
	if os.Getuid() != 0 {
		ro := t.TempDir()
		os.Chmod(ro, 0o500)
		t.Cleanup(func() { os.Chmod(ro, 0o700) })
		if err := writeFileAtomic(ro, "x", nil, 0o600); err == nil {
			t.Error("read-only dir accepted")
		}
	}
	// rename onto a directory fails and leaves no temp file
	os.Mkdir(filepath.Join(dir, "d"), 0o700)
	os.WriteFile(filepath.Join(dir, "d", "x"), nil, 0o600)
	if err := writeFileAtomic(dir, "d", []byte("x"), 0o600); err == nil {
		t.Error("rename onto a directory")
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".asset-") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

func TestSampleWebM(t *testing.T) {
	if len(sampleWebM) == 0 || len(sampleWebM) > 64<<10 || !bytes.HasPrefix(sampleWebM, []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		t.Fatalf("sample.webm: %d bytes", len(sampleWebM))
	}
}

// TestMediaFilesGenerated checks every media file of the milestone
// scenarios against its fixture.
func TestMediaFilesGenerated(t *testing.T) {
	for _, sc := range []string{"m3", "m4", "m5", "m6"} {
		dir := filepath.Join(t.TempDir(), "media")
		b := newTB(t, Options{Scenario: sc, Seed: 1, MediaDir: dir})
		if fi, err := os.Stat(dir); sc == "m6" {
			if err == nil {
				t.Error("m6 has no media: no dir expected")
			}
		} else if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s dir %v %v", sc, fi, err)
		}
		var all []model.Message
		b.mu.Lock()
		for _, msgs := range b.msgs {
			all = append(all, msgs...)
		}
		all = append(all, b.x.statuses...)
		srcs := map[msgKey]string{}
		for k, v := range b.x.mediaSrc {
			srcs[k] = v
		}
		b.mu.Unlock()
		n := 0
		for _, m := range all {
			if m.LinkPreview != nil && m.LinkPreview.ThumbPath != "" {
				decodePNG(t, readFile(t, m.LinkPreview.ThumbPath))
			}
			md := m.Media
			if md == nil {
				continue
			}
			n++
			path := md.LocalPath
			if path == "" {
				path = srcs[msgKey{m.ChatID, m.ID}]
			}
			if md.ThumbPath != "" {
				decodePNG(t, readFile(t, md.ThumbPath))
			}
			if md.State == model.MediaExpired {
				continue
			}
			data := readFile(t, path)
			if int64(len(data)) != md.Size {
				t.Errorf("%s size %d, fixture %d", m.ID, len(data), md.Size)
			}
			if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
				t.Errorf("%s mode %v", m.ID, fi.Mode())
			}
			switch md.Mime {
			case "image/png":
				if bd := decodePNG(t, data).Bounds(); bd.Dx() != md.Width || bd.Dy() != md.Height {
					t.Errorf("%s png %v, fixture %dx%d", m.ID, bd, md.Width, md.Height)
				}
			case "audio/wav":
				if d, err := wavDuration(data); err != nil || d != md.Duration {
					t.Errorf("%s wav %v %v, fixture %v", m.ID, d, err, md.Duration)
				}
			case "application/pdf":
				if !bytes.HasPrefix(data, []byte("%PDF-")) {
					t.Errorf("%s not a PDF", m.ID)
				}
			case "video/webm":
				if !bytes.Equal(data, sampleWebM) {
					t.Errorf("%s video differs", m.ID)
				}
			case "image/webp":
				if !bytes.Equal(data, stickerAnimWebP) || string(data[8:12]) != "WEBP" {
					t.Errorf("%s webp differs", m.ID)
				}
			default:
				t.Errorf("%s mime %q", m.ID, md.Mime)
			}
		}
		if sc == "m4" && n != 17 || sc == "m5" && n != 18 {
			t.Errorf("%s: %d media messages", sc, n)
		}
	}
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestScenarioDeterministic(t *testing.T) {
	for _, name := range []string{"m3", "m4", "m5", "m6", "m6-call"} {
		a, err := buildScenario(name, 5, fixedNow, "/media")
		if err != nil {
			t.Fatal(err)
		}
		c, _ := buildScenario(name, 5, fixedNow, "/media")
		if !reflect.DeepEqual(a, c) {
			t.Errorf("%s: two builds differ", name)
		}
		if name == "m4" {
			d, _ := buildScenario(name, 6, fixedNow, "/media")
			if bytes.Equal(a.x.assets["m4-image.png"], d.x.assets["m4-image.png"]) {
				t.Error("seed does not change the images")
			}
		}
	}
	// byte-identical files from two backends
	d1, d2 := t.TempDir(), t.TempDir()
	newTB(t, Options{Scenario: "m4", Seed: 2, MediaDir: d1})
	newTB(t, Options{Scenario: "m4", Seed: 2, MediaDir: d2})
	ents, _ := os.ReadDir(d1)
	if len(ents) < 20 {
		t.Fatalf("%d files", len(ents))
	}
	for _, e := range ents {
		if !bytes.Equal(readFile(t, filepath.Join(d1, e.Name())), readFile(t, filepath.Join(d2, e.Name()))) {
			t.Errorf("%s differs", e.Name())
		}
	}
}
