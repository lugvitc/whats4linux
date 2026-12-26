package backend

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// fakeFileClient is the shared fake client plus DownloadMediaWithPathToFile
// (the fileDownloader seam): it writes the scripted bytes of a direct path
// in chunks, calling hook between chunks; gate, when set, blocks every
// download after its first chunk until gate is closed (or ctx ends).
type fakeFileClient struct {
	*fakeWA

	mu      sync.Mutex
	files   map[string][]byte // direct path → plaintext
	refs    map[string]askedMedia
	errs    map[string]error // direct path → error (after the first chunk)
	chunk   int
	hook    func(path string, written int)
	gate    chan struct{}
	entered chan string // receives the direct path of each started download

	downloads atomic.Int32 // started downloads
	active    atomic.Int32 // downloads running now
	lastCtx   atomic.Pointer[context.Context]
}

// askedMedia is what a download was asked for with.
type askedMedia struct{ enc, sum, key []byte }

func (f *fakeFileClient) DownloadMediaWithPathToFile(ctx context.Context, directPath string, enc, sum, key []byte,
	_ whatsmeow.MediaType, _ string, _ bool, file whatsmeow.File) error {
	f.record("DownloadMediaWithPathToFile")
	f.downloads.Add(1)
	f.active.Add(1)
	defer f.active.Add(-1)
	f.lastCtx.Store(&ctx)
	f.mu.Lock()
	if f.refs == nil {
		f.refs = map[string]askedMedia{}
	}
	f.refs[directPath] = askedMedia{enc, sum, key}
	data, ok := f.files[directPath]
	ferr := f.errs[directPath]
	chunk, hook, gate, entered := f.chunk, f.hook, f.gate, f.entered
	f.mu.Unlock()
	if entered != nil {
		entered <- directPath
	}
	if !ok && ferr == nil {
		return whatsmeow.ErrMediaDownloadFailedWith404
	}
	if chunk <= 0 {
		chunk = len(data) + 1
	}
	for off := 0; off < len(data) || off == 0; off += chunk {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(off+chunk, len(data))
		if _, err := file.Write(data[off:end]); err != nil {
			return err
		}
		if hook != nil {
			hook(directPath, end)
		}
		if off == 0 && gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if ferr != nil {
			return ferr
		}
		if end == len(data) {
			break
		}
	}
	// whatsmeow decrypts in place with WriteAt and truncates.
	if len(data) > 0 {
		if _, err := file.WriteAt(data[:1], 0); err != nil {
			return err
		}
	}
	return file.Truncate(int64(len(data)))
}

var _ fileDownloader = (*fakeFileClient)(nil)

// newMediaBackend is a paired, connected backend whose client downloads to
// files (fakeFileClient), with a clock that advances 300 ms per reading.
func newMediaBackend(t *testing.T) (*Backend, *fakeFileClient) {
	t.Helper()
	fk := newFakeWA().pair()
	fk.setConnected(true)
	fc := &fakeFileClient{fakeWA: fk, files: map[string][]byte{}, errs: map[string]error{}}
	return newMediaBackendWith(t, fc), fc
}

func newMediaBackendWith(t *testing.T, c waClient) *Backend {
	t.Helper()
	dir := t.TempDir()
	b, err := newBackendWithClient(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop}, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	var tick atomic.Int64
	start := time.Now()
	b.now = func() time.Time { return start.Add(time.Duration(tick.Add(1)) * 300 * time.Millisecond) }
	return b
}

func (f *fakeFileClient) script(path string, data []byte) {
	f.mu.Lock()
	f.files[path] = data
	f.mu.Unlock()
}

func (f *fakeFileClient) fail(path string, err error) {
	f.mu.Lock()
	f.errs[path] = err
	f.mu.Unlock()
}

func (f *fakeFileClient) setGate() chan struct{} {
	g := make(chan struct{})
	f.mu.Lock()
	f.gate, f.entered = g, make(chan string, 16)
	f.mu.Unlock()
	return g
}

const mchat = "100@s.whatsapp.net"

// sha32 is a 32-byte hash made of b.
func sha32(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

// seedMedia stores a message of kind with media row m (DirectPath and
// MediaKey default to "/<id>" and {1}; pass DirectPath "-" for none).
func seedMedia(t *testing.T, b *Backend, id string, kind model.MessageKind, m store.Media) {
	t.Helper()
	seedMessage(t, b, model.Message{ID: id, ChatID: mchat, SenderID: "5@s.whatsapp.net", At: t0, Kind: kind, FileName: m.FileName})
	switch m.DirectPath {
	case "":
		m.DirectPath = "/" + id
	case "-":
		m.DirectPath = ""
	}
	if m.MediaKey == nil {
		m.MediaKey = []byte{1}
	}
	if m.Type == 0 {
		m.Type = int(mediaTypeOf(kind))
	}
	if err := b.st().SaveMedia(mchat, id, m); err != nil {
		t.Fatal(err)
	}
}

func seedMessage(t *testing.T, b *Backend, m model.Message) {
	t.Helper()
	if err := b.st().SaveMessage(m); err != nil {
		t.Fatal(err)
	}
}

func mediaTypeOf(k model.MessageKind) mtypes.MediaType {
	switch k {
	case model.KindImage:
		return mtypes.MediaTypeImage
	case model.KindVideo:
		return mtypes.MediaTypeVideo
	case model.KindAudio:
		return mtypes.MediaTypeAudio
	case model.KindSticker:
		return mtypes.MediaTypeSticker
	}
	return mtypes.MediaTypeDocument
}

// mediaEvents waits until n EventMediaProgress events arrived (or 5 s).
func mediaEvents(t *testing.T, b *Backend, n int) []model.Event {
	t.Helper()
	var out []model.Event
	deadline := time.After(5 * time.Second)
	for len(out) < n {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventMediaProgress {
				out = append(out, ev)
			}
		case <-deadline:
			t.Fatalf("got %d media events, want %d: %+v", len(out), n, out)
		}
	}
	return out
}

// waiters returns the waiter count of k's in-flight download (-1: none).
func waiters(b *Backend, id string) int {
	ms := b.mediaFor()
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if d := ms.inflight[mediaKey{mchat, id}]; d != nil {
		return d.waiters
	}
	return -1
}

// partFiles lists the temp files left in the media directory.
func partFiles(t *testing.T, b *Backend) []string {
	t.Helper()
	entries, err := os.ReadDir(b.paths.media)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".part-") {
			out = append(out, e.Name())
		}
	}
	return out
}
