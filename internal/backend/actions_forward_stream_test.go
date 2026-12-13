package backend

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
)

// streamGroupFake adds UploadReader (readerUploader) to the group fake:
// it records the temp file it was given (and whether it existed while
// uploading) and the plaintext read.
type streamGroupFake struct {
	*groupFakeWA
	mu        sync.Mutex
	plain     [][]byte
	temps     []string
	tempLived bool
	err       error // fails UploadReader
}

func (s *streamGroupFake) UploadReader(_ context.Context, plaintext io.Reader, temp io.ReadWriteSeeker, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	s.record("UploadReader")
	data, err := io.ReadAll(plaintext)
	if err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := temp.(*os.File); ok {
		s.temps = append(s.temps, f.Name())
		_, err := os.Stat(f.Name())
		s.tempLived = err == nil
	}
	if s.err != nil {
		return whatsmeow.UploadResponse{}, s.err
	}
	s.plain = append(s.plain, data)
	sum := sha256.Sum256(data)
	return whatsmeow.UploadResponse{URL: "https://mmg/new", DirectPath: "/v/new", MediaKey: []byte("newkey"),
		FileEncSHA256: []byte("newenc"), FileSHA256: sum[:], FileLength: uint64(len(data))}, nil
}

var _ readerUploader = (*streamGroupFake)(nil)

// oldDoc seeds an old document "doc" (key 30 days old) with plaintext plain.
func oldDoc(t *testing.T, b *Backend, plain []byte) store.Media {
	t.Helper()
	return seedFwdMedia(t, b, "doc", model.KindDocument, mtypes.MediaTypeDocument, t0.Add(-time.Hour), t0.Add(-30*24*time.Hour), plain)
}

// Media declared larger than the send limit is refused before anything is
// downloaded or uploaded.
func TestForwardOldMediaTooLarge(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	io := fakeMediaIO(g, []byte("x"), nil, nil)
	md := oldDoc(t, b, []byte("x"))
	md.FileLength = maxUploadBytes + 1
	if err := b.st().SaveMedia(actDM, "doc", md); err != nil {
		t.Fatal(err)
	}
	_, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB})
	if !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("err %v", err)
	}
	if d, u := io.counts(); d != 0 || u != 0 || len(sends.all()) != 0 {
		t.Fatalf("downloads %d uploads %d sends %d", d, u, len(sends.all()))
	}
	// Exactly at the limit is allowed (the download fails here: not found).
	md.FileLength = maxUploadBytes
	if err := b.st().SaveMedia(actDM, "doc", md); err != nil {
		t.Fatal(err)
	}
	fakeMediaIO(g, nil, whatsmeow.ErrMediaDownloadFailedWith404, nil)
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); errors.Is(err, model.ErrTooLarge) || !errors.Is(err, model.ErrExpired) {
		t.Fatalf("at limit: %v", err)
	}
}

// The download goes into the media cache: a second forward (and the
// bubble) find it there, nothing is downloaded twice.
func TestForwardOldMediaLeavesCacheHit(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	plain := []byte("%PDF downloaded once")
	io := fakeMediaIO(g, plain, nil, nil)
	oldDoc(t, b, plain)
	for range 2 {
		if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
			t.Fatal(err)
		}
	}
	if d, u := io.counts(); d != 1 || u != 2 {
		t.Fatalf("downloads %d uploads %d", d, u)
	}
	md, err := b.FetchMedia(context.Background(), actDM, "doc")
	if err != nil || md.State != model.MediaReady {
		t.Fatalf("fetch %+v %v", md, err)
	}
	if d, _ := io.counts(); d != 1 {
		t.Fatalf("fetch downloaded again: %d", d)
	}
}

// Concurrent forwards of one old message share one download.
func TestForwardOldMediaSharedDownload(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	plain := []byte("shared")
	fakeMediaIO(g, plain, nil, nil) // uploads
	oldDoc(t, b, plain)
	release := make(chan struct{})
	var mu sync.Mutex
	downloads := 0
	g.fakeWA.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		mu.Lock()
		downloads++
		mu.Unlock()
		<-release
		return plain, nil
	}
	ms, k := b.mediaFor(), mediaKey{actDM, "doc"}
	errs := make(chan error, 2)
	for _, to := range []string{fwdB, fwdC} {
		go func() {
			_, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{to})
			errs <- err
		}()
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		ms.mu.Lock()
		d := ms.inflight[k]
		waiting := d != nil && d.waiters == 2
		ms.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("forwards did not join one download")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if downloads != 1 {
		t.Fatalf("downloads %d", downloads)
	}
}

// A client that streams uploads gets the cached file and a temp file in
// the media directory, removed afterwards; Upload (bytes) is not used.
func TestForwardOldMediaStreamsUpload(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	plain := []byte("%PDF streamed")
	fakeMediaIO(g, plain, nil, nil)
	s := &streamGroupFake{groupFakeWA: g}
	setClient(b, s)
	oldDoc(t, b, plain)
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if s.count("Upload") != 0 || s.count("UploadReader") != 1 || len(s.plain) != 1 || string(s.plain[0]) != string(plain) {
		t.Fatalf("Upload %d UploadReader %d plain %q", s.count("Upload"), s.count("UploadReader"), s.plain)
	}
	if len(s.temps) != 1 || filepath.Dir(s.temps[0]) != b.paths.media || !s.tempLived {
		t.Fatalf("temps %v lived %v", s.temps, s.tempLived)
	}
	if _, err := os.Stat(s.temps[0]); !os.IsNotExist(err) {
		t.Fatalf("temp file left: %v", err)
	}
	if sends.last(t).msg.GetDocumentMessage().GetDirectPath() != "/v/new" {
		t.Fatal("not re-uploaded")
	}
	// A failing streamed upload removes its temp file too.
	s.err = errors.New("upload refused")
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err == nil || !strings.Contains(err.Error(), "upload refused") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(s.temps[1]); !os.IsNotExist(err) {
		t.Fatalf("temp file left after failure: %v", err)
	}
}

// Without a 32-byte plaintext hash a cached file is never trusted: the
// media is downloaded.
func TestForwardOldMediaWithoutHashDownloads(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	plain := []byte("no hash")
	io := fakeMediaIO(g, plain, nil, nil)
	md := oldDoc(t, b, plain)
	md.FileSHA256 = nil
	if err := b.st().SaveMedia(actDM, "doc", md); err != nil {
		t.Fatal(err)
	}
	path := b.cachedMediaFile(actDM, "doc", md, "")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("unverified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 1 || u != 1 || string(io.uploads[0]) != string(plain) {
		t.Fatalf("downloads %d uploads %d %q", d, u, io.uploads)
	}
}

// Bytes that do not hash to the row's plaintext hash are not sent.
func TestForwardOldMediaHashMismatch(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	io := fakeMediaIO(g, []byte("other bytes"), nil, nil)
	oldDoc(t, b, []byte("the real bytes"))
	_, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("err %v", err)
	}
	if _, u := io.counts(); u != 1 || len(sends.all()) != 0 {
		t.Fatalf("uploads %d sends %d", u, len(sends.all()))
	}
}

// A row with a URL but no direct path, or media found expired earlier
// this session, is ErrExpired without a download.
func TestForwardOldMediaNoReference(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	io := fakeMediaIO(g, []byte("x"), nil, nil)
	md := oldDoc(t, b, []byte("x"))
	md.DirectPath = ""
	if err := b.st().SaveMedia(actDM, "doc", md); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); !errors.Is(err, model.ErrExpired) {
		t.Fatalf("url only: %v", err)
	}
	md.DirectPath = "/v/old"
	if err := b.st().SaveMedia(actDM, "doc", md); err != nil {
		t.Fatal(err)
	}
	ms := b.mediaFor()
	ms.mu.Lock()
	ms.expired[mediaKey{actDM, "doc"}] = true
	ms.mu.Unlock()
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); !errors.Is(err, model.ErrExpired) {
		t.Fatalf("expired this session: %v", err)
	}
	if d, u := io.counts(); d != 0 || u != 0 {
		t.Fatalf("downloads %d uploads %d", d, u)
	}
}

func TestMediaExpired(t *testing.T) {
	for _, err := range []error{whatsmeow.ErrMediaDownloadFailedWith403, whatsmeow.ErrMediaDownloadFailedWith404,
		whatsmeow.ErrMediaDownloadFailedWith410, whatsmeow.ErrNoURLPresent, errNoMediaRef, model.ErrExpired} {
		if !mediaExpired(err) {
			t.Errorf("%v: not expired", err)
		}
	}
	for _, err := range []error{nil, errors.New("x"), whatsmeow.ErrNotConnected, context.Canceled} {
		if mediaExpired(err) {
			t.Errorf("%v: expired", err)
		}
	}
}

// verifiedCacheFile accepts only a regular, non-empty file of at most
// maxUploadBytes whose content has the given hash.
func TestVerifiedCacheFile(t *testing.T) {
	dir := t.TempDir()
	data := []byte("content")
	sum := sha256.Sum256(data)
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good", data)
	if !verifiedCacheFile(good, sum[:]) {
		t.Fatal("good file refused")
	}
	if verifiedCacheFile(good, sum[:16]) || verifiedCacheFile(good, nil) {
		t.Fatal("short hash accepted")
	}
	if verifiedCacheFile(write("bad", []byte("other")), sum[:]) {
		t.Fatal("wrong content accepted")
	}
	if verifiedCacheFile(write("empty", nil), sum[:]) {
		t.Fatal("empty file accepted")
	}
	if verifiedCacheFile(filepath.Join(dir, "missing"), sum[:]) || verifiedCacheFile(dir, sum[:]) {
		t.Fatal("missing file or directory accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if verifiedCacheFile(link, sum[:]) {
		t.Fatal("symlink accepted")
	}
	big := filepath.Join(dir, "big")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxUploadBytes + 1); err != nil { // sparse
		t.Fatal(err)
	}
	_ = f.Close()
	if verifiedCacheFile(big, sum[:]) {
		t.Fatal("oversized file accepted")
	}
	unreadable := write("unreadable", data)
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(unreadable); err == nil {
		t.Skip("running with permissions that read mode-0 files")
	}
	if verifiedCacheFile(unreadable, sum[:]) {
		t.Fatal("unreadable file accepted")
	}
}

// uploadCachedFile refuses what cannot be sent: oversized (ErrTooLarge),
// empty, a directory, a symlink or a missing file.
func TestUploadCachedFileRefuses(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	io := fakeMediaIO(g, nil, nil, nil)
	dir := t.TempDir()
	big := filepath.Join(dir, "big")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxUploadBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := b.uploadCachedFile(context.Background(), g, big, whatsmeow.MediaDocument); !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("big: %v", err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{empty, dir, link, filepath.Join(dir, "missing")} {
		if _, err := b.uploadCachedFile(context.Background(), g, p, whatsmeow.MediaDocument); err == nil || errors.Is(err, model.ErrTooLarge) {
			t.Fatalf("%s: %v", filepath.Base(p), err)
		}
	}
	if _, u := io.counts(); u != 0 {
		t.Fatalf("uploads %d", u)
	}
	// A streaming client whose temp file cannot be created fails cleanly.
	ok := filepath.Join(dir, "ok")
	if err := os.WriteFile(ok, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.paths.media = filepath.Join(ok, "not-a-dir")
	s := &streamGroupFake{groupFakeWA: g}
	if _, err := b.uploadCachedFile(context.Background(), s, ok, whatsmeow.MediaDocument); err == nil || s.count("UploadReader") != 0 {
		t.Fatalf("no temp dir: %v", err)
	}
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	b.paths.media = ro
	if f, err := os.CreateTemp(ro, "probe"); err == nil { // privileged: can write anyway
		_ = f.Close()
	} else if _, err := b.uploadCachedFile(context.Background(), s, ok, whatsmeow.MediaDocument); err == nil || s.count("UploadReader") != 0 {
		t.Fatalf("read-only temp dir: %v", err)
	}
	// An upload that reports another length than the file's fails.
	b.paths.media = dir
	g.fakeWA.upload = func(context.Context, []byte, whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		return whatsmeow.UploadResponse{FileLength: 99}, nil
	}
	if _, err := b.uploadCachedFile(context.Background(), g, ok, whatsmeow.MediaDocument); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("length: %v", err)
	}
}
