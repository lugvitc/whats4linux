package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
)

func TestClassifyDownloadErr(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want model.MediaState
	}{
		{nil, model.MediaReady},
		{context.Canceled, model.MediaRemote},
		{whatsmeow.ErrMediaDownloadFailedWith403, model.MediaExpired},
		{whatsmeow.ErrMediaDownloadFailedWith404, model.MediaExpired},
		{whatsmeow.ErrMediaDownloadFailedWith410, model.MediaExpired},
		{errors.Join(errors.New("x"), whatsmeow.ErrMediaDownloadFailedWith410), model.MediaExpired},
		{whatsmeow.ErrNoURLPresent, model.MediaExpired},
		{errNoMediaRef, model.MediaExpired},
		{whatsmeow.ErrInvalidMediaHMAC, model.MediaFailed},
		{context.DeadlineExceeded, model.MediaFailed},
		{errMediaTooLarge, model.MediaFailed},
		{errors.New("connection reset"), model.MediaFailed},
	} {
		if got := classifyDownloadErr(tc.err); got != tc.want {
			t.Errorf("classifyDownloadErr(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestProgressFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), ".part-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	clock := time.Unix(0, 0)
	var got []int
	p := &progressFile{f: f, limit: 100, total: 50, now: func() time.Time { return clock }, report: func(pct int) { got = append(got, pct) }}
	write := func(n int) {
		t.Helper()
		if _, err := p.Write(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
	}
	write(0)  // 0 % is shown as 1
	write(10) // 20 %: too soon
	clock = clock.Add(progressMinInterval)
	write(10) // 40 %
	clock = clock.Add(time.Second)
	write(30) // 100 % → 99
	clock = clock.Add(time.Second)
	write(0) // unchanged percentage: nothing
	if want := []int{1, 40, 99}; !equalInts(got, want) {
		t.Fatalf("reports %v, want %v", got, want)
	}
	// A retry seeks back: counting restarts there.
	if n, err := p.Seek(0, io.SeekStart); err != nil || n != 0 || p.pos != 0 {
		t.Fatal(n, err)
	}
	buf := make([]byte, 5)
	if n, err := p.Read(buf); n != 5 || err != nil || p.pos != 5 {
		t.Fatal(n, err, p.pos)
	}
	if _, err := p.Seek(-1, io.SeekStart); err == nil || p.pos != 5 {
		t.Fatal("bad seek moved the position")
	}
	if n, err := p.ReadAt(buf, 1); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	// Each limit check on its own: the first error sticks
	// (TestProgressFileCapSticky), so it is cleared after each.
	if _, err := p.WriteAt(buf, 96); !errors.Is(err, errMediaTooLarge) {
		t.Fatal("WriteAt past the limit:", err)
	}
	p.capped = nil
	if _, err := p.WriteAt(buf, -1); !errors.Is(err, errMediaTooLarge) {
		t.Fatal("negative WriteAt:", err)
	}
	p.capped = nil
	if n, err := p.WriteAt(buf, 95); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	if err := p.Truncate(101); !errors.Is(err, errMediaTooLarge) {
		t.Fatal("Truncate past the limit:", err)
	}
	p.capped = nil
	if err := p.Truncate(50); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Stat(); err != nil || st.Size() != 50 {
		t.Fatal(st, err)
	}
	if _, err := p.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write(make([]byte, 51)); !errors.Is(err, errMediaTooLarge) {
		t.Fatal("Write past the limit:", err)
	}
	// Unknown total or no reporter: never reports.
	q := &progressFile{f: f, limit: 1000, now: time.Now}
	if _, err := q.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	q.total = 10
	q.maybeReport()
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFetchMediaCachedImage(t *testing.T) {
	b, fc := newMediaBackend(t)
	png := testPNG(t, 4, 3)
	seedMedia(t, b, "img", model.KindImage, store.Media{Mimetype: "image/png", Width: 4, Height: 3})
	path, err := b.st().SaveImage("img", png, "image/png", 4, 3)
	if err != nil {
		t.Fatal(err)
	}
	md, err := b.FetchMedia(context.Background(), mchat, "img")
	if err != nil {
		t.Fatal(err)
	}
	if md.State != model.MediaReady || md.LocalPath != path || md.Size != int64(len(png)) || md.Mime != "image/png" || md.Width != 4 {
		t.Fatalf("media %+v", md)
	}
	if fc.downloads.Load() != 0 || len(ofType(drain(b), model.EventMediaProgress)) != 0 {
		t.Fatal("cached image downloaded or announced")
	}
}

func TestFetchMediaCachedFile(t *testing.T) {
	b, fc := newMediaBackend(t)
	seedMedia(t, b, "doc", model.KindDocument, store.Media{Mimetype: "application/pdf", FileName: "r.pdf", FileSHA256: sha32(9), FileLength: 999})
	path, _ := b.mediaCachePath(sha32(9), "application/pdf", "r.pdf")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-3 * time.Hour)
	_ = os.Chtimes(path, old, old)
	md, err := b.FetchMedia(context.Background(), mchat, "doc")
	if err != nil {
		t.Fatal(err)
	}
	if md.State != model.MediaReady || md.LocalPath != path || md.Size != 8 || md.FileName != "r.pdf" {
		t.Fatalf("media %+v", md)
	}
	if info, _ := os.Stat(path); !info.ModTime().After(old.Add(time.Hour)) {
		t.Fatal("cached file not touched")
	}
	if fc.downloads.Load() != 0 {
		t.Fatal("cached file downloaded")
	}
	// A directory at the media path is not a cached file.
	seedMedia(t, b, "dir", model.KindDocument, store.Media{FileSHA256: sha32(8)})
	dirPath, _ := b.mediaCachePath(sha32(8), "", "")
	if err := os.Mkdir(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMedia(context.Background(), mchat, "dir"); err == nil {
		t.Fatal("directory at the media path accepted")
	}
}

func TestFetchMediaDownloadsVideo(t *testing.T) {
	b, fc := newMediaBackend(t)
	data := bytes.Repeat([]byte("v"), 1000)
	fc.chunk = 100
	fc.script("/vid", data)
	seedMedia(t, b, "vid", model.KindVideo, store.Media{Mimetype: "video/mp4", FileSHA256: sha32(1), FileLength: 1000, Seconds: 12, Width: 640, Height: 360, GifPlayback: true})
	md, err := b.FetchMedia(context.Background(), mchat, "vid")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := b.mediaCachePath(sha32(1), "video/mp4", "")
	if md.State != model.MediaReady || md.LocalPath != want || md.Size != 1000 || md.Duration != 12*time.Second || !md.GIF || md.Width != 640 {
		t.Fatalf("media %+v", md)
	}
	info, err := os.Stat(want)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file %v %v", info, err)
	}
	if got, _ := os.ReadFile(want); !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}
	if p := partFiles(t, b); len(p) != 0 {
		t.Fatalf("temp files left: %v", p)
	}
	evs := ofType(drain(b), model.EventMediaProgress)
	var progress []int
	for _, ev := range evs {
		if ev.ChatID != mchat || len(ev.MessageIDs) != 1 || ev.MessageIDs[0] != "vid" || ev.Media == nil {
			t.Fatalf("bad event %+v", ev)
		}
		if ev.Media.State == model.MediaDownloading {
			progress = append(progress, ev.Media.Progress)
		}
	}
	if want := []int{0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 99}; !equalInts(progress, want) {
		t.Fatalf("progress %v, want %v", progress, want)
	}
	if last := evs[len(evs)-1].Media; last.State != model.MediaReady || last.LocalPath != want {
		t.Fatalf("last event %+v", last)
	}
	// Second fetch: cached, no network.
	if md2, err := b.FetchMedia(context.Background(), mchat, "vid"); err != nil || md2.LocalPath != want || fc.downloads.Load() != 1 {
		t.Fatal(md2, err, fc.downloads.Load())
	}
}

func TestFetchMediaImageToImageCache(t *testing.T) {
	b, fc := newMediaBackend(t)
	png := testPNG(t, 2, 2)
	fc.script("/img", png)
	fc.script("/stk", png)
	seedMedia(t, b, "img", model.KindImage, store.Media{FileSHA256: sha32(2), Width: 2, Height: 2}) // no mime: JPEG assumed
	seedMedia(t, b, "stk", model.KindSticker, store.Media{Mimetype: "image/webp", FileSHA256: sha32(3)})
	md, err := b.FetchMedia(context.Background(), mchat, "img")
	if err != nil {
		t.Fatal(err)
	}
	img, err := b.st().Image("img")
	if err != nil || md.LocalPath != img.Path || md.Mime != "image/jpeg" || md.State != model.MediaReady {
		t.Fatalf("media %+v image %+v %v", md, img, err)
	}
	if p, _ := b.mediaCachePath(sha32(2), "image/jpeg", ""); exists(p) {
		t.Fatal("image also kept in the media dir")
	}
	if md, err := b.FetchMedia(context.Background(), mchat, "stk"); err != nil || md.Mime != "image/webp" {
		t.Fatal(md, err)
	}
	// An image too large for the image cache stays in the media dir.
	old := maxImageReadBytes
	maxImageReadBytes = int64(len(png) - 1)
	t.Cleanup(func() { maxImageReadBytes = old })
	seedMedia(t, b, "big", model.KindImage, store.Media{Mimetype: "image/png", FileSHA256: sha32(4)})
	fc.script("/big", png)
	bigPath, _ := b.mediaCachePath(sha32(4), "image/png", "")
	if md, err := b.FetchMedia(context.Background(), mchat, "big"); err != nil || md.State != model.MediaReady || md.LocalPath != bigPath {
		t.Fatal(md, err)
	}
	maxImageReadBytes = old
	// The image cache failing: the download still lands in the media dir.
	if err := os.RemoveAll(filepath.Join(b.paths.cache, "images")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.paths.cache, "images"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	seedMedia(t, b, "img2", model.KindImage, store.Media{Mimetype: "image/png", FileSHA256: sha32(5)})
	fc.script("/img2", png)
	img2Path, _ := b.mediaCachePath(sha32(5), "image/png", "")
	if md, err := b.FetchMedia(context.Background(), mchat, "img2"); err != nil || md.LocalPath != img2Path {
		t.Fatal(md, err)
	}
	// An empty image download is not read back either.
	seedMedia(t, b, "empty", model.KindImage, store.Media{Mimetype: "image/png", FileSHA256: sha32(6)})
	fc.script("/empty", []byte{})
	if _, ok := b.saveDownloadedImage(mediaKey{mchat, "empty"}, filepath.Join(t.TempDir(), "missing"), "image/png", store.Media{}); ok {
		t.Fatal("missing temp read back")
	}
}

func TestFetchMediaFallbackBytes(t *testing.T) {
	fk := newFakeWA().pair()
	fk.setConnected(true)
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		return []byte("hello audio"), nil
	}
	b := newMediaBackendWith(t, fk)
	seedMedia(t, b, "aud", model.KindAudio, store.Media{Mimetype: "audio/ogg; codecs=opus", FileSHA256: sha32(5), FileLength: 11, Seconds: 3, PTT: true})
	md, err := b.FetchMedia(context.Background(), mchat, "aud")
	if err != nil {
		t.Fatal(err)
	}
	if md.State != model.MediaReady || !md.Voice || md.Duration != 3*time.Second || filepath.Ext(md.LocalPath) != ".ogg" {
		t.Fatalf("media %+v", md)
	}
	evs := ofType(drain(b), model.EventMediaProgress)
	if len(evs) != 2 || evs[0].Media.State != model.MediaDownloading || evs[1].Media.State != model.MediaReady {
		t.Fatalf("events %+v", evs)
	}
	if fk.count("Download") != 1 {
		t.Fatal("fallback not used")
	}
	// A failing byte download is MediaFailed.
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) { return nil, errors.New("boom") }
	seedMedia(t, b, "aud2", model.KindAudio, store.Media{FileSHA256: sha32(6)})
	if _, err := b.FetchMedia(context.Background(), mchat, "aud2"); err == nil || errors.Is(err, model.ErrExpired) {
		t.Fatal(err)
	}
}

func TestFetchMediaDedup(t *testing.T) {
	b, fc := newMediaBackend(t)
	gate := fc.setGate()
	fc.script("/v", []byte("shared"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	var wg sync.WaitGroup
	results := make(chan error, 3)
	for range 3 {
		wg.Go(func() {
			md, err := b.FetchMedia(context.Background(), mchat, "v")
			if err == nil && md.State != model.MediaReady {
				err = errors.New("not ready")
			}
			results <- err
		})
	}
	<-fc.entered
	waitFor(t, func() bool { return waiters(b, "v") == 3 })
	close(gate)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if fc.downloads.Load() != 1 {
		t.Fatalf("%d network fetches", fc.downloads.Load())
	}
}

func TestFetchMediaCancelLastWaiter(t *testing.T) {
	b, fc := newMediaBackend(t)
	gate := fc.setGate()
	fc.script("/v", []byte("data"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	errs := make(chan error, 2)
	go func() { _, err := b.FetchMedia(ctx1, mchat, "v"); errs <- err }()
	<-fc.entered
	go func() { _, err := b.FetchMedia(ctx2, mchat, "v"); errs <- err }()
	waitFor(t, func() bool { return waiters(b, "v") == 2 })
	cancel1()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if dctx := fc.lastCtx.Load(); (*dctx).Err() != nil || waiters(b, "v") != 1 {
		t.Fatal("download cancelled while a waiter remains")
	}
	cancel2()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fc.active.Load() == 0 })
	waitTasks(b)
	if p := partFiles(t, b); len(p) != 0 {
		t.Fatalf("temp files left: %v", p)
	}
	evs := ofType(drain(b), model.EventMediaProgress)
	if last := evs[len(evs)-1].Media; last.State != model.MediaRemote {
		t.Fatalf("last event %+v", last)
	}
	// A new request starts a new download.
	close(gate)
	if md, err := b.FetchMedia(context.Background(), mchat, "v"); err != nil || md.State != model.MediaReady {
		t.Fatal(md, err)
	}
	if fc.downloads.Load() != 2 {
		t.Fatal("no fresh download")
	}
}

func TestFetchMediaCancelledDownloadDoesNotClobberNewer(t *testing.T) {
	b, fc := newMediaBackend(t)
	fc.script("/v", []byte("data"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	ms := b.mediaFor()
	k := mediaKey{mchat, "v"}
	old := &download{done: make(chan struct{}), cancel: func() {}}
	newer := &download{done: make(chan struct{}), cancel: func() {}}
	ms.inflight[k] = newer
	drain(b)
	b.finishDownload(ms, k, old, model.Media{}, context.Canceled)
	if len(ofType(drain(b), model.EventMediaProgress)) != 0 || ms.inflight[k] != newer {
		t.Fatal("an old cancelled download announced Remote over a newer one")
	}
}

func TestFetchMediaExpired(t *testing.T) {
	b, fc := newMediaBackend(t)
	for i, e := range []error{whatsmeow.ErrMediaDownloadFailedWith404, whatsmeow.ErrMediaDownloadFailedWith410, whatsmeow.ErrMediaDownloadFailedWith403} {
		id := string(rune('a' + i))
		fc.fail("/"+id, e)
		seedMedia(t, b, id, model.KindVideo, store.Media{FileSHA256: sha32(byte(i + 1))})
		_, err := b.FetchMedia(context.Background(), mchat, id)
		if !errors.Is(err, model.ErrExpired) || !errors.Is(err, e) {
			t.Fatalf("%v: %v", e, err)
		}
		evs := ofType(drain(b), model.EventMediaProgress)
		if last := evs[len(evs)-1].Media; last.State != model.MediaExpired {
			t.Fatalf("last event %+v", last)
		}
		n := fc.downloads.Load()
		if _, err := b.FetchMedia(context.Background(), mchat, id); !errors.Is(err, model.ErrExpired) || fc.downloads.Load() != n {
			t.Fatal("expired media fetched again", err)
		}
	}
	// No download reference: expired at once, without network.
	seedMedia(t, b, "noref", model.KindDocument, store.Media{DirectPath: "-"})
	n := fc.downloads.Load()
	if _, err := b.FetchMedia(context.Background(), mchat, "noref"); !errors.Is(err, model.ErrExpired) || fc.downloads.Load() != n {
		t.Fatal(err)
	}
	// The download itself refuses a row without reference.
	ms := b.mediaFor()
	if _, err := b.fetchToCache(context.Background(), ms, mediaKey{mchat, "x"}, &download{}, store.Media{}, ""); !errors.Is(err, errNoMediaRef) {
		t.Fatal(err)
	}
}

func TestFetchMediaFailedThenRetry(t *testing.T) {
	b, fc := newMediaBackend(t)
	fc.script("/v", []byte("ok"))
	fc.fail("/v", errors.New("connection reset"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	_, err := b.FetchMedia(context.Background(), mchat, "v")
	if err == nil || errors.Is(err, model.ErrExpired) {
		t.Fatal(err)
	}
	evs := ofType(drain(b), model.EventMediaProgress)
	if last := evs[len(evs)-1].Media; last.State != model.MediaFailed {
		t.Fatalf("last %+v", last)
	}
	msgs := []model.Message{{ID: "v", ChatID: mchat, Kind: model.KindVideo}}
	enrichMedia(b, mchat, msgs)
	if msgs[0].Media.State != model.MediaFailed {
		t.Fatalf("enriched %+v", msgs[0].Media)
	}
	fc.fail("/v", nil)
	if md, err := b.FetchMedia(context.Background(), mchat, "v"); err != nil || md.State != model.MediaReady {
		t.Fatal(md, err)
	}
	ms := b.mediaFor()
	if ms.failed[mediaKey{mchat, "v"}] {
		t.Fatal("failure not cleared by the retry")
	}
}

func TestFetchMediaLogoutMidDownload(t *testing.T) {
	b, fc := newMediaBackend(t)
	fc.setGate()
	fc.script("/v", []byte("data"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	old := b.mediaFor()
	b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
	errs := make(chan error, 1)
	go func() { _, err := b.FetchMedia(context.Background(), mchat, "v"); errs <- err }()
	<-fc.entered
	if err := b.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err == nil {
		t.Fatal("download survived the logout")
	}
	if fc.active.Load() != 0 {
		t.Fatal("download still running after Logout")
	}
	if exists(b.paths.media) {
		if p := partFiles(t, b); len(p) != 0 {
			t.Fatalf("temp files left: %v", p)
		}
	}
	ms := b.mediaFor()
	if ms == old || len(ms.inflight) != 0 || len(ms.failed) != 0 {
		t.Fatal("media state survived the logout")
	}
}

func TestFetchMediaErrors(t *testing.T) {
	b, fc := newMediaBackend(t)
	ctx := context.Background()
	seedMessage(t, b, model.Message{ID: "text", ChatID: mchat, SenderID: "5@s.whatsapp.net", At: t0, Text: "hi"})
	seedMedia(t, b, "del", model.KindImage, store.Media{})
	if err := b.st().SaveMessage(model.Message{ID: "del", ChatID: mchat, SenderID: "5@s.whatsapp.net", At: t0, Kind: model.KindImage, Deleted: true}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		id   string
		want error
	}{
		{"unknown", ctx, "nope", model.ErrNotFound},
		{"no row", ctx, "text", model.ErrNotFound},
		{"deleted", ctx, "del", model.ErrNotFound},
		{"cancelled ctx", cancelled, "text", context.Canceled},
	} {
		if _, err := b.FetchMedia(tc.ctx, mchat, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("FetchMedia %s: %v", tc.name, err)
		}
		if _, err := b.MediaThumbnail(tc.ctx, mchat, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("MediaThumbnail %s: %v", tc.name, err)
		}
		if _, err := b.MediaFileName(tc.ctx, mchat, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("MediaFileName %s: %v", tc.name, err)
		}
		if err := b.SaveMediaAs(tc.ctx, mchat, tc.id, filepath.Join(t.TempDir(), "x")); !errors.Is(err, tc.want) {
			t.Errorf("SaveMediaAs %s: %v", tc.name, err)
		}
	}
	// Not logged in: Failed, retry allowed.
	fc.dev.ID = nil
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	if _, err := b.FetchMedia(ctx, mchat, "v"); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	// A broken store.
	breakStore(t, b)
	if _, err := b.FetchMedia(ctx, mchat, "v"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatal(err)
	}
	// Closed backend.
	_ = b.Close()
	if _, err := b.FetchMedia(ctx, mchat, "v"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := b.MediaThumbnail(ctx, mchat, "v"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := b.MediaFileName(ctx, mchat, "v"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := b.SaveMediaAs(ctx, mchat, "v", "/tmp/x"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	// No store at all.
	nb := backendWithClient(nil)
	if _, _, err := nb.mediaRow(mchat, "v"); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
}

func TestFetchMediaClosingBeforeStart(t *testing.T) {
	b, fc := newMediaBackend(t)
	fc.script("/v", []byte("data"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	row, _ := b.st().Media(mchat, "v")
	markClosing(b)
	ms := b.mediaFor()
	if _, err := b.joinDownload(context.Background(), ms, mediaKey{mchat, "v"}, row, "", maxMediaBytes); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	b.taskMu.Lock()
	b.closing = false
	b.taskMu.Unlock()
	// runDownload on an ended session ends the download too.
	d := &download{done: make(chan struct{}), cancel: func() {}}
	b.cur().end()
	b.runDownload(context.Background(), ms, mediaKey{mchat, "w"}, d, row, "")
	<-d.done
	if !errors.Is(d.err, errSessionEnded) {
		t.Fatal(d.err)
	}
}

func TestFetchMediaConcurrencyCap(t *testing.T) {
	b, fc := newMediaBackend(t)
	gate := fc.setGate()
	ids := []string{"a", "b", "c", "d"}
	for i, id := range ids {
		fc.script("/"+id, []byte(id))
		seedMedia(t, b, id, model.KindVideo, store.Media{FileSHA256: sha32(byte(i + 1))})
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			if _, err := b.FetchMedia(context.Background(), mchat, id); err != nil {
				t.Error(err)
			}
		})
	}
	for range maxMediaDownloads {
		<-fc.entered
	}
	waitFor(t, func() bool {
		return waiters(b, "a") == 1 && waiters(b, "b") == 1 && waiters(b, "c") == 1 && waiters(b, "d") == 1
	})
	time.Sleep(30 * time.Millisecond)
	if n := fc.active.Load(); n != maxMediaDownloads {
		t.Fatalf("%d downloads at once, cap %d", n, maxMediaDownloads)
	}
	close(gate)
	wg.Wait()
	if fc.downloads.Load() != 4 {
		t.Fatal("fourth download never ran")
	}
}

func TestFetchMediaTooLarge(t *testing.T) {
	b, fc := newMediaBackend(t)
	old := maxMediaBytes
	maxMediaBytes = 50
	t.Cleanup(func() { maxMediaBytes = old })
	fc.chunk = 20
	fc.script("/v", make([]byte, 100))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	if _, err := b.FetchMedia(context.Background(), mchat, "v"); !errors.Is(err, errMediaTooLarge) {
		t.Fatal(err)
	}
	if p := partFiles(t, b); len(p) != 0 {
		t.Fatalf("temp files left: %v", p)
	}
}

func TestFetchMediaUnknownType(t *testing.T) {
	b, _ := newMediaBackend(t)
	seedMedia(t, b, "v", model.KindVideo, store.Media{Type: 200, FileSHA256: sha32(1)})
	if _, err := b.FetchMedia(context.Background(), mchat, "v"); !errors.Is(err, whatsmeow.ErrUnknownMediaType) {
		t.Fatal(err)
	}
}

func TestFetchMediaDiskErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	b, fc := newMediaBackend(t)
	fc.script("/v", []byte("data"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	// The media path is a file: no directory can be made there.
	if err := os.WriteFile(b.paths.media, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMedia(context.Background(), mchat, "v"); err == nil {
		t.Fatal("media dir error swallowed")
	}
	_ = os.Remove(b.paths.media)
	// A read-only media dir: no temp file.
	if err := os.Mkdir(b.paths.media, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(b.paths.media, 0o700) })
	if _, err := b.FetchMedia(context.Background(), mchat, "v"); err == nil {
		t.Fatal("temp file error swallowed")
	}
	_ = os.Chmod(b.paths.media, 0o700)
	// A directory at the destination: the rename fails, the temp goes.
	dest, _ := b.mediaCachePath(sha32(1), "", "")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMedia(context.Background(), mchat, "v"); err == nil {
		t.Fatal("rename error swallowed")
	}
	if p := partFiles(t, b); len(p) != 0 {
		t.Fatalf("temp files left: %v", p)
	}
}

func TestReadyMediaProbes(t *testing.T) {
	b, _ := newMediaBackend(t)
	dir := t.TempDir()
	vid := filepath.Join(dir, "v.mp4")
	if err := os.WriteFile(vid, mp4File("isom", mvhdV0(1000, 4500), trak(tkhd(0, 320, 240), bmffBox("mdia", hdlr("vide")))), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(vid)
	ms := b.mediaFor()
	md := b.readyMedia(ms, model.Media{Mime: "video/mp4"}, int(mediaTypeOf(model.KindVideo)), vid, info)
	if md.Duration != 4500*time.Millisecond || md.Width != 320 || md.Height != 240 || md.State != model.MediaReady {
		t.Fatalf("probed %+v", md)
	}
	if ms.probes.len() != 1 {
		t.Fatal("probe not cached")
	}
	// Known values are kept and no probe runs.
	md = b.readyMedia(ms, model.Media{Duration: time.Second, Width: 1, Height: 1}, int(mediaTypeOf(model.KindVideo)), vid, info)
	if md.Duration != time.Second || md.Width != 1 {
		t.Fatalf("overrode known values %+v", md)
	}
	// A cached probe is reused even after the file is gone.
	_ = os.Remove(vid)
	if md := b.readyMedia(ms, model.Media{}, int(mediaTypeOf(model.KindVideo)), vid, info); md.Duration != 4500*time.Millisecond {
		t.Fatalf("cache miss %+v", md)
	}
	// Unreadable file: unknown, cached as such.
	gone := filepath.Join(dir, "gone.ogg")
	if md := b.readyMedia(ms, model.Media{}, int(mediaTypeOf(model.KindAudio)), gone, info); md.Duration != 0 {
		t.Fatalf("missing file probed %+v", md)
	}
	// Documents are never probed.
	if md := b.readyMedia(ms, model.Media{}, int(mediaTypeOf(model.KindDocument)), gone, info); md.Duration != 0 || ms.probes.len() != 2 {
		t.Fatalf("document probed %+v", md)
	}
}

func TestProbeCacheLRU(t *testing.T) {
	c := newProbeCache(2)
	k := func(p string) probeKey { return probeKey{path: p} }
	c.put(k("a"), probeInfo{duration: 1})
	c.put(k("b"), probeInfo{duration: 2})
	if _, ok := c.get(k("a")); !ok { // a is now the most recent
		t.Fatal("a missing")
	}
	c.put(k("c"), probeInfo{duration: 3})
	if _, ok := c.get(k("b")); ok {
		t.Fatal("least recent entry kept")
	}
	c.put(k("a"), probeInfo{duration: 9})
	if pi, ok := c.get(k("a")); !ok || pi.duration != 9 || c.len() != 2 {
		t.Fatal("update failed", pi)
	}
	if newProbeCache(0).max != 1 {
		t.Fatal("zero capacity")
	}
}

func TestMediaStatePerSession(t *testing.T) {
	b, _ := newMediaBackend(t)
	ms := b.mediaFor()
	if ms != b.mediaFor() || ms.sem == nil || cap(ms.sem) != maxMediaDownloads {
		t.Fatal("state not kept per session")
	}
	ms.failed[mediaKey{"a", "b"}] = true
	b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
	if err := b.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	fresh := b.mediaFor()
	if fresh == ms || len(fresh.failed) != 0 || fresh != b.mediaFor() {
		t.Fatal("logout did not start a fresh media state")
	}
}

func TestJoinDownloadCreatorWindow(t *testing.T) {
	b, fc := newMediaBackend(t)
	fc.script("/v", []byte("data"))
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1)})
	// B joins and leaves after the creator registered the download but
	// before the creator started it and began waiting.
	var bErr error
	joinCreatedHook = func(mediaKey) {
		joinCreatedHook = nil
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, bErr = b.FetchMedia(ctx, mchat, "v")
		}()
		waitFor(t, func() bool { return waiters(b, "v") == 2 })
		cancel()
		<-done
		if waiters(b, "v") != 1 {
			t.Errorf("creator not counted: %d waiters", waiters(b, "v"))
		}
	}
	t.Cleanup(func() { joinCreatedHook = nil })
	md, err := b.FetchMedia(context.Background(), mchat, "v")
	if err != nil || md.State != model.MediaReady {
		t.Fatalf("creator lost its download: %+v %v", md, err)
	}
	if !errors.Is(bErr, context.Canceled) || fc.downloads.Load() != 1 {
		t.Fatal(bErr, fc.downloads.Load())
	}
}

// hostsClient mimics whatsmeow's DownloadMediaWithPathToFile host loop:
// each of two hosts copies the data into file with Write from wherever the
// file is (no seek back between hosts), and an error other than the
// terminal ones (HMAC, 403/404/410, cancel) moves on to the next host;
// after a full copy the file must hold exactly the data (the HMAC check)
// or the download fails with ErrInvalidMediaHMAC. between runs once,
// after the first host failed.
type hostsClient struct {
	*fakeWA
	data      []byte
	chunk     int
	between   func()
	downloads atomic.Int32
}

func (h *hostsClient) DownloadMediaWithPathToFile(ctx context.Context, _ string, _, _, _ []byte,
	_ whatsmeow.MediaType, _ string, _ bool, file whatsmeow.File) error {
	h.downloads.Add(1)
	const hosts = 2
	var err error
	for i := range hosts {
		err = h.copyAndValidate(file)
		if err == nil || errors.Is(err, whatsmeow.ErrInvalidMediaHMAC) || errors.Is(err, context.Canceled) {
			return err
		}
		if i == hosts-1 {
			return fmt.Errorf("failed to download media from last host: %w", err)
		}
		if h.between != nil {
			between := h.between
			h.between = nil
			between()
		}
	}
	return err
}

func (h *hostsClient) copyAndValidate(file whatsmeow.File) error {
	for off := 0; off < len(h.data); off += h.chunk {
		if _, err := file.Write(h.data[off:min(off+h.chunk, len(h.data))]); err != nil {
			return err
		}
	}
	st, err := file.Stat()
	if err != nil {
		return err
	}
	got := make([]byte, st.Size())
	if _, err := file.ReadAt(got, 0); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if !bytes.Equal(got, h.data) {
		return whatsmeow.ErrInvalidMediaHMAC
	}
	return file.Truncate(int64(len(h.data)))
}

var _ fileDownloader = (*hostsClient)(nil)

// A capped download (a forward's) whose first host stops at the cap stays
// capped on the next host even when a joiner (the bubble) raised the
// shared limit in between: whatsmeow does not seek back between hosts, so
// the next host would append after the partial copy and fail the HMAC
// check (MediaFailed, bubble stuck). It ends too large instead, the media
// is left Remote, and the joiner fetches it again with the full limit.
func TestJoinDownloadCapStickyAcrossHosts(t *testing.T) {
	fk := newFakeWA().pair()
	fk.setConnected(true)
	data := []byte("twenty bytes of data")
	hc := &hostsClient{fakeWA: fk, data: data, chunk: 4}
	b := newMediaBackendWith(t, hc)
	seedMedia(t, b, "v", model.KindVideo, store.Media{FileSHA256: sha32(1), FileLength: int64(len(data))})
	row, err := b.st().Media(mchat, "v")
	if err != nil {
		t.Fatal(err)
	}
	ms, k := b.mediaFor(), mediaKey{mchat, "v"}
	between, resume := make(chan struct{}), make(chan struct{})
	hc.between = func() {
		close(between)
		<-resume
	}
	type result struct {
		md  model.Media
		err error
	}
	capped, full := make(chan result, 1), make(chan result, 1)
	go func() {
		md, err := b.joinDownload(context.Background(), ms, k, row, "", 8)
		capped <- result{md, err}
	}()
	<-between
	go func() {
		md, err := b.FetchMedia(context.Background(), mchat, "v")
		full <- result{md, err}
	}()
	d := waitWaiters(t, ms, k, 2)
	if got := d.limit.Load(); got != maxMediaBytes {
		t.Fatalf("joiner did not raise the limit: %d", got)
	}
	close(resume)
	if r := <-capped; !errors.Is(r.err, model.ErrTooLarge) || errors.Is(r.err, whatsmeow.ErrInvalidMediaHMAC) {
		t.Fatalf("capped waiter %v", r.err)
	}
	r := <-full
	if r.err != nil || r.md.State != model.MediaReady || r.md.Size != int64(len(data)) {
		t.Fatalf("joiner %+v %v", r.md, r.err)
	}
	if n := hc.downloads.Load(); n != 2 {
		t.Fatalf("%d downloads, want 2 (capped, then a clean retry)", n)
	}
	for _, ev := range ofType(drain(b), model.EventMediaProgress) {
		if ev.Media != nil && ev.Media.State == model.MediaFailed {
			t.Fatalf("published MediaFailed: %+v", ev.Media)
		}
	}
	ms.mu.Lock()
	failed := ms.failed[k]
	ms.mu.Unlock()
	if failed {
		t.Fatal("marked failed")
	}
	if got, err := os.ReadFile(r.md.LocalPath); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("content %q %v", got, err)
	}
}

// The first too-large error of a progressFile sticks: raising the shared
// limit afterwards does not let a later Write, WriteAt or Truncate through.
func TestProgressFileCapSticky(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), ".part-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var shared atomic.Int64
	shared.Store(8)
	p := &progressFile{f: f, shared: &shared, now: time.Now}
	if _, err := p.Write(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	_, first := p.Write([]byte{1})
	var tl *tooLargeError
	if !errors.As(first, &tl) || tl.limit != 8 {
		t.Fatalf("first %v", first)
	}
	shared.Store(1000)
	check := func(what string, err error) {
		t.Helper()
		if got := (*tooLargeError)(nil); !errors.As(err, &got) || got.limit != 8 {
			t.Fatalf("%s after the cap: %v", what, err)
		}
	}
	_, err = p.Write([]byte{1})
	check("Write", err)
	_, err = p.WriteAt([]byte{1}, 0)
	check("WriteAt", err)
	check("Truncate", p.Truncate(0))
	if _, err := p.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	_, err = p.Write([]byte{1})
	check("Write after a seek", err)
	if st, err := p.Stat(); err != nil || st.Size() != 8 {
		t.Fatalf("file changed after the cap: %v %v", st, err)
	}
}
