package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func TestSaveMediaAs(t *testing.T) {
	b, fc := newMediaBackend(t)
	ctx := context.Background()
	data := []byte("%PDF-1.7 hello")
	fc.script("/doc", data)
	seedMedia(t, b, "doc", model.KindDocument, store.Media{Mimetype: "application/pdf", FileName: "r.pdf", FileSHA256: sha32(1)})
	dir := t.TempDir()

	// Download needed first, then a 0644 copy.
	dest := filepath.Join(dir, "r.pdf")
	if err := b.SaveMediaAs(ctx, mchat, "doc", dest); err != nil {
		t.Fatal(err)
	}
	if fc.downloads.Load() != 1 {
		t.Fatal("not downloaded first")
	}
	info, err := os.Stat(dest)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatal(info, err)
	}
	if got, _ := os.ReadFile(dest); !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}
	// Overwriting a regular file the user confirmed.
	other := filepath.Join(dir, "other.pdf")
	if err := os.WriteFile(other, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveMediaAs(ctx, mchat, "doc", other+"/."); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(`"file/." accepted:`, err) // it would clean to the file itself
	}
	if err := b.SaveMediaAs(ctx, mchat, "doc", other); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(other); !bytes.Equal(got, data) {
		t.Fatal("not overwritten")
	}
	// Saving onto the cached file itself is a no-op.
	md, _ := b.FetchMedia(ctx, mchat, "doc")
	if err := b.SaveMediaAs(ctx, mchat, "doc", md.LocalPath); err != nil {
		t.Fatal(err)
	}
	// Bad destinations.
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.pdf")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	fileParent := filepath.Join(target, "x.pdf")
	for _, d := range []string{"", "rel/x.pdf", "x.pdf", filepath.Join(dir, "missing", "x.pdf"), sub, link, fileParent, dir + "/a\x00b"} {
		if err := b.SaveMediaAs(ctx, mchat, "doc", d); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("destination %q: %v", d, err)
		}
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Fatal("symlink target written")
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	// No temp files left in the destination directory.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".w4l-save-") {
			t.Fatalf("temp left: %s", e.Name())
		}
	}
	// A download failure is returned.
	seedMedia(t, b, "gone", model.KindDocument, store.Media{FileSHA256: sha32(2)})
	if err := b.SaveMediaAs(ctx, mchat, "gone", filepath.Join(dir, "g")); !errors.Is(err, model.ErrExpired) {
		t.Fatal(err)
	}
}

func TestCopyFileAtomicErrors(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, bytes.Repeat([]byte("x"), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyFileAtomic(context.Background(), filepath.Join(dir, "missing"), filepath.Join(dir, "d")); err == nil {
		t.Fatal("missing source")
	}
	if err := copyFileAtomic(context.Background(), src, filepath.Join(dir, "nodir", "d")); err == nil {
		t.Fatal("missing directory")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyFileAtomic(ctx, src, filepath.Join(dir, "d")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// Rename onto a non-empty directory fails; the temp file goes.
	full := filepath.Join(dir, "full")
	_ = os.Mkdir(full, 0o700)
	_ = os.WriteFile(filepath.Join(full, "x"), nil, 0o600)
	if err := copyFileAtomic(context.Background(), src, full); err == nil {
		t.Fatal("rename onto a directory")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".w4l-save-") {
			t.Fatalf("temp left: %s", e.Name())
		}
	}
	if _, err := checkSaveDest(filepath.Join(src, "x")); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("file as directory:", err)
	}
}

func TestMediaFileName(t *testing.T) {
	b, _ := newMediaBackend(t)
	ctx := context.Background()
	seedMedia(t, b, "doc", model.KindDocument, store.Media{Mimetype: "application/pdf", FileName: "../Report.pdf"})
	seedMedia(t, b, "img", model.KindImage, store.Media{})
	seedMedia(t, b, "stk", model.KindSticker, store.Media{})
	seedMedia(t, b, "vid", model.KindVideo, store.Media{Mimetype: "video/mp4"})
	for id, want := range map[string]string{"doc": "Report.pdf", "img": "img.jpg", "stk": "stk.webp", "vid": "vid.mp4"} {
		if got, err := b.MediaFileName(ctx, mchat, id); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", id, got, err, want)
		}
	}
}

func TestMediaThumbnail(t *testing.T) {
	b, _ := newMediaBackend(t)
	ctx := context.Background()
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3}
	seedMedia(t, b, "blob", model.KindVideo, store.Media{Thumbnail: jpeg})
	seedMedia(t, b, "marker", model.KindImage, store.Media{Thumbnail: []byte{0}})
	seedMedia(t, b, "none", model.KindAudio, store.Media{})
	seedMedia(t, b, "notyet", model.KindImage, store.Media{})
	seedMedia(t, b, "gen", model.KindImage, store.Media{Mimetype: "image/png"})
	seedMedia(t, b, "bad", model.KindImage, store.Media{Mimetype: "image/png"})

	// From the stored blob: written once, then served from the file.
	p, err := b.MediaThumbnail(ctx, mchat, "blob")
	if err != nil || p != b.thumbCachePath(mchat, "blob") {
		t.Fatal(p, err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, jpeg) {
		t.Fatal("blob not written")
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatal("thumbnail mode", info.Mode())
	}
	if err := os.WriteFile(p, []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p2, err := b.MediaThumbnail(ctx, mchat, "blob"); err != nil || p2 != p {
		t.Fatal(p2, err)
	}
	if got, _ := os.ReadFile(p); string(got) != "cached" {
		t.Fatal("cached file rewritten")
	}
	// Unavailable marker, nothing stored, image not downloaded.
	for _, id := range []string{"marker", "none", "notyet"} {
		if p, err := b.MediaThumbnail(ctx, mchat, id); err != nil || p != "" {
			t.Fatalf("%s: %q %v", id, p, err)
		}
	}
	// Generated from the cached image and stored on the row.
	if _, err := b.st().SaveImage("gen", testPNG(t, 640, 480), "image/png", 640, 480); err != nil {
		t.Fatal(err)
	}
	p, err = b.MediaThumbnail(ctx, mchat, "gen")
	if err != nil || p == "" {
		t.Fatal(p, err)
	}
	stored, _ := b.st().Thumbnail(mchat, "gen")
	if got, _ := os.ReadFile(p); len(stored) < 3 || !bytes.Equal(got, stored) || stored[0] != 0xff || stored[1] != 0xd8 {
		t.Fatal("generated thumbnail not stored as JPEG")
	}
	// An undecodable image: the marker is stored, nothing is retried.
	if _, err := b.st().SaveImage("bad", []byte("not a png"), "image/png", 1, 1); err != nil {
		t.Fatal(err)
	}
	if p, err := b.MediaThumbnail(ctx, mchat, "bad"); err != nil || p != "" {
		t.Fatal(p, err)
	}
	if stored, _ := b.st().Thumbnail(mchat, "bad"); !isUnavailableThumbnail(stored) {
		t.Fatalf("marker not stored: %v", stored)
	}
	// A cancelled context after the lookup: nothing written.
	seedMedia(t, b, "blob2", model.KindVideo, store.Media{Thumbnail: jpeg})
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.MediaThumbnail(cctx, mchat, "blob2"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMediaThumbnailWriteErrors(t *testing.T) {
	b, _ := newMediaBackend(t)
	seedMedia(t, b, "blob", model.KindVideo, store.Media{Thumbnail: []byte{1, 2}})
	// thumbs/ is a file: no directory, no thumbnail.
	if err := os.WriteFile(b.paths.thumbs, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.MediaThumbnail(context.Background(), mchat, "blob"); err == nil {
		t.Fatal("write error swallowed")
	}
	if err := os.Remove(b.paths.thumbs); err != nil {
		t.Fatal(err)
	}
	// A directory at the thumbnail path: the rename fails, the temp goes.
	p := b.thumbCachePath(mchat, "blob")
	if err := os.MkdirAll(filepath.Join(p, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := b.MediaThumbnail(context.Background(), mchat, "blob"); err == nil {
		t.Fatal("rename error swallowed")
	}
	entries, _ := os.ReadDir(b.paths.thumbs)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("temp left: %s", e.Name())
		}
	}
	if os.Geteuid() != 0 {
		ro := filepath.Join(t.TempDir(), "ro")
		_ = os.Mkdir(ro, 0o500)
		if err := writeFileAtomic(filepath.Join(ro, "f"), []byte{1}); err == nil {
			t.Fatal("read-only dir accepted")
		}
	}
	// A symlink at the thumbnail path is replaced, never followed.
	outside := filepath.Join(t.TempDir(), "outside")
	_ = os.WriteFile(outside, []byte("keep"), 0o600)
	link := filepath.Join(t.TempDir(), "link")
	_ = os.Symlink(outside, link)
	if err := writeFileAtomic(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "keep" {
		t.Fatal("symlink followed")
	}
}

func TestMediaThumbnailStoreError(t *testing.T) {
	b, _ := newMediaBackend(t)
	seedMedia(t, b, "gen", model.KindImage, store.Media{Mimetype: "image/png"})
	if _, err := b.st().SaveImage("gen", testPNG(t, 8, 8), "image/png", 8, 8); err != nil {
		t.Fatal(err)
	}
	row, _ := b.st().Media(mchat, "gen")
	breakStore(t, b)
	// Image lookup fails on the closed store: nothing generated.
	if got := b.generateMediaThumbnail(mchat, "gen", &row); got != nil {
		t.Fatal("generated without a store")
	}
}

func TestGenerateMediaThumbnailEdges(t *testing.T) {
	b, _ := newMediaBackend(t)
	row := store.Media{Type: int(mediaTypeOf(model.KindImage))}
	// The image is cached but its message is not stored: the generated
	// thumbnail is still returned (storing it is only logged).
	if _, err := b.st().SaveImage("orphan", testPNG(t, 8, 8), "image/png", 8, 8); err != nil {
		t.Fatal(err)
	}
	if got := b.generateMediaThumbnail(mchat, "orphan", &row); len(got) < 3 || got[0] != 0xff {
		t.Fatalf("orphan thumbnail %v", got)
	}
	// An image beyond the source cap is never read: marker, nothing returned.
	seedMedia(t, b, "huge", model.KindImage, store.Media{Mimetype: "image/png"})
	if _, err := b.st().SaveImage("huge", make([]byte, thumbnailMaxSourceBytes+1), "image/png", 1, 1); err != nil {
		t.Fatal(err)
	}
	if got := b.generateMediaThumbnail(mchat, "huge", &row); got != nil {
		t.Fatal("oversized source thumbnailed")
	}
	if stored, _ := b.st().Thumbnail(mchat, "huge"); !isUnavailableThumbnail(stored) {
		t.Fatal("marker not stored")
	}
	// Videos have nothing to generate from.
	if got := b.generateMediaThumbnail(mchat, "huge", &store.Media{Type: int(mediaTypeOf(model.KindVideo))}); got != nil {
		t.Fatal("video thumbnail generated")
	}
}

func TestCheckSaveDestPlainPaths(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f.pdf")
	_ = os.WriteFile(f, nil, 0o600)
	for _, p := range []string{f + "/.", f + "/", dir + "/", dir + "/.", dir + "/..", dir + "/../x.pdf", dir + "/a/../f.pdf", "/"} {
		if _, err := checkSaveDest(p); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{f, dir + "//f.pdf", dir + "/./new.pdf"} {
		if got, err := checkSaveDest(p); err != nil || got != filepath.Clean(p) {
			t.Errorf("%q: %q %v", p, got, err)
		}
	}
}

func TestForgedImageIndexEntryIgnored(t *testing.T) {
	b, fc := newMediaBackend(t)
	ctx := context.Background()
	real := testPNG(t, 2, 2)
	forged := testPNG(t, 3, 3)
	sum := sha256.Sum256(real)
	// Another chat's message with the same ID cached its (different) image.
	seedMedia(t, b, "dup", model.KindImage, store.Media{Mimetype: "image/png", FileSHA256: sum[:]})
	if _, err := b.st().SaveImage("dup", forged, "image/png", 3, 3); err != nil {
		t.Fatal(err)
	}
	// The enricher and the thumbnail generator do not take it.
	msgs := []model.Message{{ID: "dup", ChatID: mchat, Kind: model.KindImage}}
	enrichMedia(b, mchat, msgs)
	if msgs[0].Media == nil || msgs[0].Media.State != model.MediaRemote {
		t.Fatalf("forged image enriched as %+v", msgs[0].Media)
	}
	if p, err := b.MediaThumbnail(ctx, mchat, "dup"); err != nil || p != "" {
		t.Fatalf("thumbnail from a forged image: %q %v", p, err)
	}
	// FetchMedia downloads the real one instead of returning the forged file.
	fc.script("/dup", real)
	md, err := b.FetchMedia(ctx, mchat, "dup")
	if err != nil || fc.downloads.Load() != 1 {
		t.Fatal(md, err, fc.downloads.Load())
	}
	if got, _ := os.ReadFile(md.LocalPath); !bytes.Equal(got, real) {
		t.Fatal("forged image returned")
	}
	// Now the index holds the real image: accepted everywhere.
	enrichMedia(b, mchat, msgs)
	if msgs[0].Media.State != model.MediaReady {
		t.Fatalf("real image not ready: %+v", msgs[0].Media)
	}
	if !imageMatches(store.Image{SHA256: "anything"}, nil) {
		t.Fatal("unknown hash must accept")
	}
}
