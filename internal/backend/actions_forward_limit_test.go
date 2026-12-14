package backend

import (
	"context"
	"crypto/aes"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
)

// lowerForwardLimit caps the downloads forwards start at n bytes for the
// test.
func lowerForwardLimit(t *testing.T, n int64) {
	t.Helper()
	old := forwardDownloadLimit
	forwardDownloadLimit = n
	t.Cleanup(func() { forwardDownloadLimit = old })
}

// setFileLength stores md of message id with FileLength n.
func setFileLength(t *testing.T, b *Backend, id string, md store.Media, n int64) {
	t.Helper()
	md.FileLength = n
	if err := b.st().SaveMedia(actDM, id, md); err != nil {
		t.Fatal(err)
	}
}

// lastMediaState is the state of the last EventMediaProgress of id among
// evs (-1 = none).
func lastMediaState(evs []model.Event, id string) model.MediaState {
	state := model.MediaState(-1)
	for _, ev := range evs {
		if ev.Type == model.EventMediaProgress && len(ev.MessageIDs) == 1 && ev.MessageIDs[0] == id && ev.Media != nil {
			state = ev.Media.State
		}
	}
	return state
}

// Non-image media of unknown size (FileLength 0) is not downloaded for a
// forward; a verified cached copy is still forwarded, and images (small,
// capped by the forward limit) are downloaded.
func TestForwardOldMediaUnknownSize(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	plain := []byte("%PDF unknown size")
	io := fakeMediaIO(g, plain, nil, nil)
	md := oldDoc(t, b, plain)
	setFileLength(t, b, "doc", md, 0)
	_, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB})
	if !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("err %v", err)
	}
	if d, u := io.counts(); d != 0 || u != 0 || len(sends.all()) != 0 {
		t.Fatalf("downloads %d uploads %d sends %d", d, u, len(sends.all()))
	}

	// Cached and verified: forwarded without a download.
	if _, err := b.FetchMedia(context.Background(), actDM, "doc"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 1 || u != 1 {
		t.Fatalf("cached: downloads %d uploads %d", d, u)
	}

	// An image of unknown size is downloaded (within the forward limit).
	pic := []byte("image of unknown size")
	io = fakeMediaIO(g, pic, nil, nil)
	img := seedFwdMedia(t, b, "img", model.KindImage, mtypes.MediaTypeImage, t0.Add(-time.Hour), t0.Add(-30*24*time.Hour), pic)
	setFileLength(t, b, "img", img, 0)
	if _, err := b.ForwardMessage(context.Background(), actDM, "img", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 1 || u != 1 {
		t.Fatalf("image: downloads %d uploads %d", d, u)
	}
}

// A download a forward starts stops at the forward limit even when the
// row understates the size: ErrTooLarge, nothing uploaded, and the bubble
// is left downloadable (MediaRemote, not failed); viewing it downloads
// with the full limit.
func TestForwardOldMediaDownloadCapped(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	lowerForwardLimit(t, 8)
	plain := []byte("twenty bytes of data")
	io := fakeMediaIO(g, plain, nil, nil)
	md := oldDoc(t, b, plain)
	setFileLength(t, b, "doc", md, 1)
	drain(b)
	_, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB})
	if !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("err %v", err)
	}
	if d, u := io.counts(); d != 1 || u != 0 || len(sends.all()) != 0 {
		t.Fatalf("downloads %d uploads %d sends %d", d, u, len(sends.all()))
	}
	if s := lastMediaState(drain(b), "doc"); s != model.MediaRemote {
		t.Fatalf("bubble state %v", s)
	}
	ms, k := b.mediaFor(), mediaKey{actDM, "doc"}
	ms.mu.Lock()
	failed := ms.failed[k]
	ms.mu.Unlock()
	if failed {
		t.Fatal("marked failed")
	}
	got, err := b.FetchMedia(context.Background(), actDM, "doc")
	if err != nil || got.State != model.MediaReady || got.Size != int64(len(plain)) {
		t.Fatalf("fetch %+v %v", got, err)
	}
}

// blockDownloads makes g's downloads wait for release, then return data.
func blockDownloads(g *groupFakeWA, data []byte) (release chan struct{}) {
	release = make(chan struct{})
	g.fakeWA.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		<-release
		return data, nil
	}
	return release
}

// waitWaiters waits until the download of k has n waiters and returns it.
func waitWaiters(t *testing.T, ms *mediaState, k mediaKey, n int) *download {
	t.Helper()
	var d *download
	waitFor(t, func() bool {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		d = ms.inflight[k]
		return d != nil && d.waiters == n
	})
	return d
}

// A forward joining the bubble's download does not lower its limit (the
// size is checked after, by the upload); a bubble joining a forward's
// download raises it. Both share one fetch and succeed.
func TestForwardDownloadLimitShared(t *testing.T) {
	plain := []byte("twenty bytes of data")
	for _, forwardFirst := range []bool{false, true} {
		b, g, _, _ := newActionFake(t)
		lowerForwardLimit(t, 8)
		io := fakeMediaIO(g, plain, nil, nil) // uploads
		oldDoc(t, b, plain)
		release := blockDownloads(g, plain)
		ms, k := b.mediaFor(), mediaKey{actDM, "doc"}
		fwdErr, fetchErr := make(chan error, 1), make(chan error, 1)
		forward := func() {
			_, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB})
			fwdErr <- err
		}
		fetch := func() {
			md, err := b.FetchMedia(context.Background(), actDM, "doc")
			if err == nil && md.State != model.MediaReady {
				err = errors.New("not ready")
			}
			fetchErr <- err
		}
		first, second := fetch, forward
		if forwardFirst {
			first, second = forward, fetch
		}
		go first()
		d := waitWaiters(t, ms, k, 1)
		go second()
		waitWaiters(t, ms, k, 2)
		if got := d.limit.Load(); got != maxMediaBytes {
			t.Fatalf("forward first %v: limit %d", forwardFirst, got)
		}
		close(release)
		if err := <-fwdErr; err != nil {
			t.Fatalf("forward first %v: forward %v", forwardFirst, err)
		}
		if err := <-fetchErr; err != nil {
			t.Fatalf("forward first %v: fetch %v", forwardFirst, err)
		}
		if _, u := io.counts(); u != 1 {
			t.Fatalf("forward first %v: uploads %d", forwardFirst, u)
		}
	}
}

// A waiter that joined a capped download which then failed for its cap
// (before the raise took effect) fetches again with its own limit; a
// waiter with that cap gets the failure.
func TestJoinDownloadRetriesCappedFailure(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	plain := []byte("twenty bytes of data")
	fakeMediaIO(g, plain, nil, nil)
	oldDoc(t, b, plain)
	row, err := b.st().Media(actDM, "doc")
	if err != nil {
		t.Fatal(err)
	}
	ms, k := b.mediaFor(), mediaKey{actDM, "doc"}
	d := &download{done: make(chan struct{}), cancel: func() {}, waiters: 1}
	d.limit.Store(8)
	ms.mu.Lock()
	ms.inflight[k] = d
	ms.mu.Unlock()
	type result struct {
		md  model.Media
		err error
	}
	full, capped := make(chan result, 1), make(chan result, 1)
	go func() {
		md, err := b.joinDownload(context.Background(), ms, k, row, "", 8)
		capped <- result{md, err}
	}()
	waitWaiters(t, ms, k, 2)
	go func() {
		md, err := b.joinDownload(context.Background(), ms, k, row, "", maxMediaBytes)
		full <- result{md, err}
	}()
	waitWaiters(t, ms, k, 3)
	b.finishDownload(ms, k, d, model.Media{}, &tooLargeError{limit: 8})
	if r := <-capped; !errors.Is(r.err, model.ErrTooLarge) || !errors.Is(r.err, errMediaTooLarge) {
		t.Fatalf("capped waiter %v", r.err)
	}
	if r := <-full; r.err != nil || r.md.State != model.MediaReady {
		t.Fatalf("full waiter %+v %v", r.md, r.err)
	}
}

// The too-large error names its limit and matches errMediaTooLarge; a
// failure at the full limit is still a failed download.
func TestTooLargeError(t *testing.T) {
	err := error(&tooLargeError{limit: 8})
	if !errors.Is(err, errMediaTooLarge) || err.Error() == "" {
		t.Fatal(err)
	}
	if errors.Is(err, model.ErrTooLarge) {
		t.Fatal("matches the model error before finishDownload")
	}
	b, _, _, _ := newActionFake(t)
	ms, k := b.mediaFor(), mediaKey{actDM, "big"}
	d := &download{done: make(chan struct{}), cancel: func() {}}
	b.finishDownload(ms, k, d, model.Media{}, &tooLargeError{limit: maxMediaBytes})
	ms.mu.Lock()
	failed := ms.failed[k]
	ms.mu.Unlock()
	if !failed || errors.Is(d.err, model.ErrTooLarge) {
		t.Fatalf("failed %v err %v", failed, d.err)
	}
}

// The forward download cap counts encrypted bytes: plaintext of up to
// maxUploadBytes plus its CBC padding (1..16 bytes) and the 10-byte MAC
// fits under it, so media that a send accepts is never cut short by the
// download; one byte more than the largest such file is too large.
func TestForwardDownloadLimitCoversEncryption(t *testing.T) {
	enc := func(n int64) int64 { return (n/aes.BlockSize+1)*aes.BlockSize + 10 }
	write := func(end int64) error {
		t.Helper()
		f, err := os.CreateTemp(t.TempDir(), ".part-*")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		p := &progressFile{f: f, limit: forwardDownloadLimit, now: time.Now}
		if _, err := p.Seek(end-1, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		_, err = p.Write([]byte{1})
		return err
	}
	for _, n := range []int64{maxUploadBytes - aes.BlockSize - 1, maxUploadBytes - 1, maxUploadBytes} {
		if err := write(enc(n)); err != nil {
			t.Fatalf("plaintext %d (encrypted %d): %v", n, enc(n), err)
		}
	}
	if err := write(enc(maxUploadBytes) + 1); !errors.Is(err, errMediaTooLarge) {
		t.Fatalf("past the encrypted maximum: %v", err)
	}
}
