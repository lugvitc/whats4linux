package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/lugvitc/whats4linux/internal/model"
)

// recMedia is a recording model.MediaService. FetchMedia blocks until the
// test releases it (or the ctx is cancelled) when gate is set.
type recMedia struct {
	mu        sync.Mutex
	fetches   []string
	thumbs    []string
	gate      chan struct{}
	fetchRes  map[string]model.Media
	fetchErr  map[string]error
	thumbRes  map[string]string
	thumbErr  map[string]error
	thumbGate chan struct{}
	cancelled int
}

func newRecMedia() *recMedia {
	return &recMedia{fetchRes: map[string]model.Media{}, fetchErr: map[string]error{}, thumbRes: map[string]string{}, thumbErr: map[string]error{}}
}

func (r *recMedia) FetchMedia(ctx context.Context, chatID, id string) (model.Media, error) {
	r.mu.Lock()
	r.fetches = append(r.fetches, chatID+"/"+id)
	gate := r.gate
	md, err := r.fetchRes[id], r.fetchErr[id]
	r.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			r.mu.Lock()
			r.cancelled++
			r.mu.Unlock()
			return model.Media{}, ctx.Err()
		}
	}
	return md, err
}

func (r *recMedia) MediaThumbnail(ctx context.Context, chatID, id string) (string, error) {
	r.mu.Lock()
	r.thumbs = append(r.thumbs, chatID+"/"+id)
	gate := r.thumbGate
	p, err := r.thumbRes[id], r.thumbErr[id]
	r.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return p, err
}

func (r *recMedia) SaveMediaAs(context.Context, string, string, string) error { return nil }
func (r *recMedia) MediaFileName(context.Context, string, string) (string, error) {
	return "", nil
}
func (r *recMedia) SendMedia(context.Context, string, model.Attachment, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}

func (r *recMedia) gateCh() chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gate
}

func (r *recMedia) setGate(ch chan struct{}) {
	r.mu.Lock()
	r.gate = ch
	r.mu.Unlock()
}

func (r *recMedia) counts() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.fetches), len(r.thumbs)
}

// mediaQueue stands in for the GTK main loop: posted functions run on the
// test goroutine.
type mediaQueue chan func()

func (q mediaQueue) post(f func()) { q <- f }

func (q mediaQueue) run(t *testing.T) {
	t.Helper()
	select {
	case f := <-q:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a posted callback")
	}
}

func (q mediaQueue) none(t *testing.T) {
	t.Helper()
	select {
	case <-q:
		t.Fatal("unexpected posted callback")
	case <-time.After(30 * time.Millisecond):
	}
}

// manualTimers replaces glibAfter.
type manualTimers struct{ fns []*func() }

func (m *manualTimers) after(_ time.Duration, f func()) func() {
	fp := &f
	m.fns = append(m.fns, fp)
	return func() { *fp = nil }
}

func (m *manualTimers) fire() {
	for _, fp := range m.fns {
		if *fp != nil {
			f := *fp
			*fp = nil
			f()
		}
	}
	m.fns = nil
}

// updates records UpdateMessage calls on a message store.
type updates struct {
	msgs  map[string]model.Message
	calls int
}

func (u *updates) update(chatID, id string, f func(model.Message) model.Message) bool {
	m, ok := u.msgs[chatID+"/"+id]
	if !ok {
		return false
	}
	u.calls++
	u.msgs[chatID+"/"+id] = f(m)
	return true
}

func newTestDownloads(svc model.MediaService) (*mediaDownloads, mediaQueue, *manualTimers, *updates, *[]string) {
	q := make(mediaQueue, 16)
	d := newMediaDownloads(svc, nil, q.post)
	tm := &manualTimers{}
	d.after = tm.after
	up := &updates{msgs: map[string]model.Message{}}
	d.update = up.update
	var toasts []string
	d.toast = func(s string) { toasts = append(toasts, s) }
	return d, q, tm, up, &toasts
}

func TestDownloadsDedupAndCancel(t *testing.T) {
	svc := newRecMedia()
	svc.setGate(make(chan struct{}))
	ready := model.Media{State: model.MediaReady, LocalPath: "/f.png", Mime: "image/png"}
	svc.fetchRes["m1"] = ready
	d, q, tm, up, toasts := newTestDownloads(svc)
	old := &model.Media{State: model.MediaRemote, Mime: "image/png"}
	up.msgs["c/m1"] = model.Message{ID: "m1", ChatID: "c", Media: old}

	// Start twice → one call.
	d.Start("c", "m1")
	d.Start("c", "m1")
	if !d.Downloading("c", "m1") || d.Settled() {
		t.Fatal("not in flight")
	}
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 1 })
	close(svc.gateCh())
	q.run(t)
	if n, _ := svc.counts(); n != 1 {
		t.Fatalf("%d fetches", n)
	}
	m := up.msgs["c/m1"]
	if m.Media == old || *m.Media != ready || !d.Settled() || d.Downloading("c", "m1") {
		t.Fatalf("result not applied: %+v", m.Media)
	}
	// The same result again (the event already applied it): same pointer.
	p := m.Media
	d.mu.Lock()
	d.posted++ // as if posted by a worker
	d.mu.Unlock()
	d.finish(mediaKey{"c", "m1"}, &download{}, ready, nil)
	if up.msgs["c/m1"].Media != p {
		t.Fatal("equal media replaced")
	}
	if len(*toasts) != 0 {
		t.Fatalf("toasts %v", *toasts)
	}

	// Cancel: the ctx is cancelled, nothing applied, no toast.
	svc.setGate(make(chan struct{}))
	d.Start("c", "m2")
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 2 })
	d.Cancel("c", "m2")
	d.Cancel("c", "missing")
	q.run(t)
	if svc.cancelled != 1 || !d.Settled() || len(*toasts) != 0 {
		t.Fatalf("cancel: %d cancelled, settled %v", svc.cancelled, d.Settled())
	}

	// Auto cancelled before 200 ms → no call; fired → one call.
	stop := d.Auto("c", "m3")
	stop()
	tm.fire()
	q.none(t)
	if n, _ := svc.counts(); n != 2 {
		t.Fatalf("cancelled auto fetched (%d)", n)
	}
	d.Auto("c", "m3")
	tm.fire()
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 3 })
	close(svc.gateCh())
	q.run(t)

	// CancelAll (logout) cancels everything in flight.
	svc.setGate(make(chan struct{}))
	d.Start("c", "m4")
	d.Start("c", "m5")
	d.Hold("c", "m4")
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 5 })
	d.CancelAll()
	q.run(t)
	q.run(t)
	if svc.cancelled != 3 || !d.Settled() {
		t.Fatalf("cancel all: %d", svc.cancelled)
	}
	// Logout forgets which bubbles held media (they belong to the old
	// account's rows).
	if d.Held("c", "m4") || len(d.holds) != 0 {
		t.Fatal("holds survive logout")
	}
}

func TestDownloadsErrors(t *testing.T) {
	svc := newRecMedia()
	d, q, _, up, toasts := newTestDownloads(svc)
	md := &model.Media{State: model.MediaFailed, Mime: "image/png"}
	up.msgs["c/f"] = model.Message{ID: "f", ChatID: "c", Media: md}
	up.msgs["c/x"] = model.Message{ID: "x", ChatID: "c", Media: &model.Media{State: model.MediaRemote}}
	up.msgs["c/gone"] = model.Message{ID: "gone", ChatID: "c", Media: &model.Media{State: model.MediaExpired}}
	up.msgs["c/nomedia"] = model.Message{ID: "nomedia", ChatID: "c"}
	svc.fetchErr["f"] = errors.New("network")
	svc.fetchErr["x"] = fmt.Errorf("wrapped: %w", model.ErrExpired)
	svc.fetchErr["gone"] = model.ErrExpired
	svc.fetchErr["nomedia"] = model.ErrExpired

	// A plain Start failure leaves the state to the progress events.
	d.Start("c", "f")
	q.run(t)
	if len(*toasts) != 0 || up.msgs["c/f"].Media != md {
		t.Fatalf("start failure: toasts %v", *toasts)
	}
	// An explicit retry toasts.
	d.Retry("c", "f")
	q.run(t)
	if !slices.Equal(*toasts, []string{"Couldn't download media"}) {
		t.Fatalf("retry toasts %v", *toasts)
	}
	// Retry joining a running Start upgrades it to toast.
	svc.setGate(make(chan struct{}))
	d.Start("c", "f")
	d.Retry("c", "f")
	close(svc.gateCh())
	q.run(t)
	if len(*toasts) != 2 {
		t.Fatalf("joined retry toasts %v", *toasts)
	}
	svc.setGate(nil)
	// Offline (model.ErrOffline, never by text) says so on retry.
	svc.fetchErr["f"] = fmt.Errorf("backend: not ready: %w", model.ErrOffline)
	d.Retry("c", "f")
	q.run(t)
	if (*toasts)[len(*toasts)-1] != "You're offline" {
		t.Fatalf("offline retry toasts %v", *toasts)
	}
	*toasts = (*toasts)[:2]
	svc.fetchErr["f"] = errors.New("network")

	// ErrExpired marks the media expired (copy-on-write) and toasts on
	// retry only.
	before := up.msgs["c/x"].Media
	d.Start("c", "x")
	q.run(t)
	after := up.msgs["c/x"].Media
	if after == before || after.State != model.MediaExpired || before.State != model.MediaRemote {
		t.Fatalf("expired: %+v", after)
	}
	d.Retry("c", "x")
	q.run(t)
	if (*toasts)[len(*toasts)-1] != "Media expired" {
		t.Fatalf("toasts %v", *toasts)
	}
	// Already expired and media-less messages are left alone.
	gone := up.msgs["c/gone"].Media
	d.Start("c", "gone")
	q.run(t)
	d.Start("c", "nomedia")
	q.run(t)
	if up.msgs["c/gone"].Media != gone || up.msgs["c/nomedia"].Media != nil {
		t.Fatal("expired/no-media changed")
	}
	// A message that is not loaded is simply skipped.
	d.Start("c", "unloaded")
	q.run(t)

	// Deadline errors are ignored like cancellations.
	svc.fetchErr["dl"] = context.DeadlineExceeded
	n := len(*toasts)
	d.Retry("c", "dl")
	q.run(t)
	if len(*toasts) != n {
		t.Fatal("deadline toasted")
	}
}

func TestDownloadsWithoutService(t *testing.T) {
	d := newMediaDownloads(nil, context.Background(), func(f func()) { f() })
	d.Start("c", "m")
	d.Retry("c", "m")
	d.Cancel("c", "m")
	d.CancelAll()
	d.Auto("c", "m")()
	got := "x"
	d.Thumbnail("c", "m", func(p string) { got = p })
	if got != "" || !d.Settled() || d.Downloading("c", "m") {
		t.Fatal("no-service coordinator did something")
	}
	// Empty IDs are refused.
	svc := newRecMedia()
	d2, _, _, _, _ := newTestDownloads(svc)
	d2.Start("", "m")
	d2.Start("c", "")
	if n, _ := svc.counts(); n != 0 || !d2.Settled() {
		t.Fatal("empty IDs fetched")
	}
	// A nil coordinator is inert.
	var nd *mediaDownloads
	nd.Start("c", "m")
	nd.Cancel("c", "m")
	nd.CancelAll()
	nd.Auto("c", "m")()
	nd.Thumbnail("c", "m", func(string) {})()
	if !nd.Settled() || nd.Downloading("c", "m") {
		t.Fatal("nil coordinator")
	}
}

func TestDownloadsThumbnail(t *testing.T) {
	svc := newRecMedia()
	svc.thumbRes["a"] = "/thumb-a.png"
	svc.thumbErr["err"] = errors.New("db")
	svc.thumbGate = make(chan struct{})
	d, q, _, _, _ := newTestDownloads(svc)

	var got []string
	d.Thumbnail("c", "a", func(p string) { got = append(got, "1:"+p) })
	cancel := d.Thumbnail("c", "a", func(p string) { got = append(got, "2:"+p) })
	d.Thumbnail("c", "a", func(p string) { got = append(got, "3:"+p) })
	cancel()
	cancel() // idempotent
	if d.Settled() {
		t.Fatal("settled while looking up")
	}
	close(svc.thumbGate)
	q.run(t)
	if !slices.Equal(got, []string{"1:/thumb-a.png", "3:/thumb-a.png"}) {
		t.Fatalf("callbacks %v", got)
	}
	if _, n := svc.counts(); n != 1 {
		t.Fatalf("%d lookups", n)
	}
	// Memoised: delivered at once, no new lookup.
	got = nil
	d.Thumbnail("c", "a", func(p string) { got = append(got, p) })
	if !slices.Equal(got, []string{"/thumb-a.png"}) {
		t.Fatalf("memo %v", got)
	}
	// Misses are memoised too ("" for none and for errors).
	svc.thumbGate = nil
	for _, id := range []string{"none", "err"} {
		d.Thumbnail("c", id, func(string) {})
		q.run(t)
		var p = "x"
		d.Thumbnail("c", id, func(s string) { p = s })
		if p != "" {
			t.Fatalf("%s memo %q", id, p)
		}
	}
	if _, n := svc.counts(); n != 3 {
		t.Fatalf("%d lookups", n)
	}
	// Cancellation is not memoised.
	svc.thumbErr["cx"] = context.Canceled
	d.Thumbnail("c", "cx", func(string) {})
	q.run(t)
	d.Thumbnail("c", "cx", func(string) {})
	q.run(t)
	if _, n := svc.counts(); n != 5 || !d.Settled() {
		t.Fatalf("cancellation memoised (%d lookups)", n)
	}
	// A panicking callback does not stop the others.
	svc.thumbRes["p"] = "/p.png"
	ok := false
	d.Thumbnail("c", "p", func(string) { panic("boom") })
	d.Thumbnail("c", "p", func(string) { ok = true })
	q.run(t)
	if !ok {
		t.Fatal("second callback skipped")
	}
}

func TestOnMediaProgress(t *testing.T) {
	up := &updates{msgs: map[string]model.Message{"c/m": {ID: "m", ChatID: "c", Media: &model.Media{State: model.MediaRemote}}}}
	md := &model.Media{State: model.MediaDownloading, Progress: 40}
	applyMediaProgress(model.Event{Type: model.EventMediaProgress, ChatID: "c", MessageIDs: []string{"m"}, Media: md}, up.update)
	if up.msgs["c/m"].Media != md || up.calls != 1 {
		t.Fatal("progress not applied with the event's pointer")
	}
	for _, ev := range []model.Event{
		{ChatID: "c", MessageIDs: []string{"m"}},
		{ChatID: "c", Media: md},
		{ChatID: "c", MessageIDs: []string{""}, Media: md},
		{MessageIDs: []string{"m"}, Media: md},
	} {
		applyMediaProgress(ev, up.update)
	}
	if up.calls != 1 {
		t.Fatalf("bad events applied (%d calls)", up.calls)
	}
	// A message that is not loaded: UpdateMessage reports false, no panic.
	applyMediaProgress(model.Event{ChatID: "c", MessageIDs: []string{"other"}, Media: md}, up.update)
	// A nil Host is inert.
	onMediaProgress(nil, model.Event{ChatID: "c", MessageIDs: []string{"m"}, Media: md})
	onMediaLogout(nil, model.Event{})
}

func TestMediaHooks(t *testing.T) {
	prevV, prevS := mediaViewer, mediaSaver
	t.Cleanup(func() { mediaViewer, mediaSaver = prevV, prevS })
	mediaViewer, mediaSaver = nil, nil
	if openMediaViewer(nil, model.Chat{}, model.Message{}) || saveMediaToDownloads(nil, model.Chat{}, model.Message{}) {
		t.Fatal("hooks ran while unset")
	}
	var seen []string
	setMediaViewer(func(_ *Host, c model.Chat, m model.Message) { seen = append(seen, "view:"+m.ID) })
	setMediaSaver(func(_ *Host, c model.Chat, m model.Message) { panic("saver bug") })
	if !openMediaViewer(nil, model.Chat{}, model.Message{ID: "1"}) || !saveMediaToDownloads(nil, model.Chat{}, model.Message{ID: "2"}) {
		t.Fatal("hooks not run")
	}
	if !slices.Equal(seen, []string{"view:1"}) {
		t.Fatal(seen)
	}
	for _, f := range []func(){
		func() { setMediaViewer(func(*Host, model.Chat, model.Message) {}) },
		func() { setMediaSaver(func(*Host, model.Chat, model.Message) {}) },
		func() { setMediaViewer(nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("no panic")
				}
			}()
			f()
		}()
	}
}

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}

// --- loader ---

type fakeDecoder struct {
	mu      sync.Mutex
	calls   []textureKey
	gate    chan struct{}
	started chan textureKey
	err     map[string]error
}

func (f *fakeDecoder) decode(k textureKey) (decodeResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, k)
	gate, started, err := f.gate, f.started, f.err[k.Path]
	f.mu.Unlock()
	if started != nil {
		started <- k
	}
	if gate != nil {
		<-gate
	}
	if err != nil {
		return decodeResult{}, err
	}
	px := make([]byte, k.W*k.H*4)
	return decodeResult{Img: decodedImage{W: k.W, H: k.H, Stride: k.W * 4, Pix: px}}, nil
}

func (f *fakeDecoder) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func fakeWrap(d decodeResult) cachedTexture {
	return cachedTexture{W: d.Img.W, H: d.Img.H, Cost: d.Img.Bytes()}
}

func TestLoaderDedupLIFOAndCache(t *testing.T) {
	q := make(mediaQueue, 128)
	dec := &fakeDecoder{gate: make(chan struct{}), started: make(chan textureKey, 128)}
	l := newMediaLoader(q.post, dec.decode, fakeWrap)
	l.workers = 1
	req := func(p string) imageRequest { return imageRequest{Path: p, W: 10, H: 10, Scale: 1} }

	var got []string
	cb := func(name string) func(cachedTexture, error) {
		return func(tx cachedTexture, err error) {
			if err != nil {
				got = append(got, name+":err")
				return
			}
			got = append(got, fmt.Sprintf("%s:%dx%d", name, tx.W, tx.H))
		}
	}
	l.Load(req("a"), cb("a1")) // runs at once (1 worker)
	if k := <-dec.started; k.Path != "a" {
		t.Fatalf("first job %v", k)
	}
	l.Load(req("b"), cb("b"))
	l.Load(req("c"), cb("c"))
	l.Load(req("a"), cb("a2")) // joins the running job
	l.Load(req("b"), cb("b2")) // moves b above c
	if l.Idle() {
		t.Fatal("idle with work")
	}
	dec.gate <- struct{}{} // a done
	q.run(t)
	if !slices.Equal(got, []string{"a1:10x10", "a2:10x10"}) {
		t.Fatalf("after a: %v", got)
	}
	if k := <-dec.started; k.Path != "b" { // LIFO: b was requested last
		t.Fatalf("second job %v", k)
	}
	dec.gate <- struct{}{}
	q.run(t)
	<-dec.started // c
	dec.gate <- struct{}{}
	q.run(t)
	if dec.n() != 3 || !l.Idle() {
		t.Fatalf("%d decodes, idle %v", dec.n(), l.Idle())
	}
	// Cached: delivered synchronously without a decode.
	got = nil
	l.Load(req("a"), cb("hit"))
	if !slices.Equal(got, []string{"hit:10x10"}) || dec.n() != 3 {
		t.Fatalf("cache hit %v", got)
	}
	if _, ok := l.Cached(req("b")); !ok {
		t.Fatal("b not cached")
	}
	if _, ok := l.Cached(imageRequest{Path: "b", W: 10, H: 10, Scale: 2}); ok {
		t.Fatal("other scale cached")
	}
}

func TestLoaderStaleResultDropped(t *testing.T) {
	q := make(mediaQueue, 128)
	dec := &fakeDecoder{gate: make(chan struct{}), started: make(chan textureKey, 128)}
	l := newMediaLoader(q.post, dec.decode, fakeWrap)
	l.workers = 1
	ran := 0
	// A running job whose ticket is cancelled: decoded, but neither
	// cached nor delivered.
	cancel := l.Load(imageRequest{Path: "run", W: 4, H: 4}, func(cachedTexture, error) { ran++ })
	<-dec.started
	cancel()
	cancel()
	// A queued job whose only ticket is cancelled is never decoded.
	cq := l.Load(imageRequest{Path: "queued", W: 4, H: 4}, func(cachedTexture, error) { ran++ })
	cq()
	dec.gate <- struct{}{}
	q.run(t)
	if ran != 0 {
		t.Fatal("cancelled callback ran")
	}
	if _, ok := l.Cached(imageRequest{Path: "run", W: 4, H: 4}); ok {
		t.Fatal("result nobody waits for was cached")
	}
	q.none(t)
	if dec.n() != 1 || !l.Idle() {
		t.Fatalf("queued job decoded (%d)", dec.n())
	}
	// Cancelling one of two waiters keeps the job.
	ran = 0
	c1 := l.Load(imageRequest{Path: "two", W: 4, H: 4}, func(cachedTexture, error) { ran++ })
	l.Load(imageRequest{Path: "two", W: 4, H: 4}, func(cachedTexture, error) { ran += 10 })
	c1()
	<-dec.started
	dec.gate <- struct{}{}
	q.run(t)
	if ran != 10 {
		t.Fatalf("ran %d", ran)
	}
}

func TestLoaderPendingCapAndErrors(t *testing.T) {
	q := make(mediaQueue, 256)
	dec := &fakeDecoder{gate: make(chan struct{}), started: make(chan textureKey, 256), err: map[string]error{"bad": ErrUnsupportedImage}}
	l := newMediaLoader(q.post, dec.decode, fakeWrap)
	l.workers, l.maxPending = 1, 3
	var got []string
	l.Load(imageRequest{Path: "busy", W: 1, H: 1}, func(cachedTexture, error) { got = append(got, "busy") })
	<-dec.started
	for _, p := range []string{"p1", "p2", "p3", "p4"} { // p1 is dropped
		l.Load(imageRequest{Path: p, W: 1, H: 1}, func(_ cachedTexture, err error) {
			if errors.Is(err, errLoadDropped) {
				p += ":dropped"
			}
			got = append(got, p)
		})
	}
	q.run(t) // the drop notice
	if !slices.Equal(got, []string{"p1:dropped"}) {
		t.Fatalf("drop %v", got)
	}
	got = nil
	for range 4 {
		dec.gate <- struct{}{}
		q.run(t)
		if len(got) < 4 {
			<-dec.started
		}
	}
	if !slices.Equal(got, []string{"busy", "p4", "p3", "p2"}) {
		t.Fatalf("order %v", got)
	}
	q.none(t)
	// Decode errors reach the callback and are not cached.
	var gotErr error
	l.Load(imageRequest{Path: "bad", W: 1, H: 1}, func(_ cachedTexture, err error) { gotErr = err })
	<-dec.started
	dec.gate <- struct{}{}
	q.run(t)
	if !errors.Is(gotErr, ErrUnsupportedImage) {
		t.Fatalf("error %v", gotErr)
	}
	if _, ok := l.Cached(imageRequest{Path: "bad", W: 1, H: 1}); ok {
		t.Fatal("error cached")
	}
	// A panicking callback is contained.
	l.Load(imageRequest{Path: "pp", W: 1, H: 1}, func(cachedTexture, error) { panic("boom") })
	<-dec.started
	dec.gate <- struct{}{}
	q.run(t)
}

func TestLoaderConcurrentWorkers(t *testing.T) {
	q := make(mediaQueue, 512)
	dec := &fakeDecoder{}
	l := newMediaLoader(q.post, dec.decode, fakeWrap)
	n := 0
	for i := range 40 {
		l.Load(imageRequest{Path: fmt.Sprint(i % 20), W: 2, H: 2}, func(cachedTexture, error) { n++ })
	}
	for n < 40 {
		q.run(t)
	}
	if !l.Idle() || dec.n() != 20 {
		t.Fatalf("decodes %d", dec.n())
	}
}

func TestDecodeRequest(t *testing.T) {
	// Animated when asked and possible; else the still first frame.
	k := textureKey{Path: "testdata/media/anim_lossless.webp", W: 48, H: 48, Fit: fitContain, Anim: true}
	r, err := decodeRequest(k)
	if err != nil || len(r.Frames) != 3 || r.Img.W != 48 {
		t.Fatalf("anim: %v %d", err, len(r.Frames))
	}
	k.Anim = false
	if r, err = decodeRequest(k); err != nil || r.Frames != nil {
		t.Fatalf("still: %v", err)
	}
	// An animation the limits refuse falls back to the first frame.
	prev := defaultAnimLimits
	defaultAnimLimits = animLimits{MaxFrames: 2, MaxBytes: 1 << 20}
	t.Cleanup(func() { defaultAnimLimits = prev })
	k.Anim = true
	if r, err = decodeRequest(k); err != nil || r.Frames != nil || r.Img.W != 48 {
		t.Fatalf("fallback: %v", err)
	}
	if _, err := decodeRequest(textureKey{Path: "testdata/media/missing", W: 1, H: 1}); err == nil {
		t.Fatal("missing file decoded")
	}
	if _, err := decodeRequest(textureKey{Path: "testdata/media/bomb.png", W: 1, H: 1}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb: %v", err)
	}
}

func TestDownloadsFetch(t *testing.T) {
	svc := newRecMedia()
	svc.setGate(make(chan struct{}))
	ready := model.Media{State: model.MediaReady, LocalPath: "/r.png"}
	svc.fetchRes["r"] = ready
	svc.fetchErr["bad"] = errors.New("io")
	d, q, _, up, _ := newTestDownloads(svc)
	clock := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return clock }
	up.msgs["c/r"] = model.Message{ID: "r", ChatID: "c", Media: &model.Media{State: model.MediaReady, LocalPath: "/r.png"}}

	var got []string
	rec := func(name string) func(model.Media, error) {
		return func(md model.Media, err error) { got = append(got, fmt.Sprintf("%s:%s:%v", name, md.LocalPath, err)) }
	}
	d.Fetch("c", "r", rec("a"))
	c2 := d.Fetch("c", "r", rec("b"))
	d.Fetch("c", "r", rec("c"))
	c2()
	c2()
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 1 })
	close(svc.gateCh())
	q.run(t)
	if !slices.Equal(got, []string{"a:/r.png:<nil>", "c:/r.png:<nil>"}) {
		t.Fatalf("callbacks %v", got)
	}
	// Fresh: answered at once without FetchMedia.
	got = nil
	d.Fetch("c", "r", rec("memo"))
	if !slices.Equal(got, []string{"memo:/r.png:<nil>"}) {
		t.Fatalf("memo %v", got)
	}
	if n, _ := svc.counts(); n != 1 {
		t.Fatal("memo fetched")
	}
	// Stale after a minute: asked again.
	clock = clock.Add(fetchedTTL)
	got = nil
	d.Fetch("c", "r", rec("stale"))
	q.run(t)
	if n, _ := svc.counts(); n != 2 || len(got) != 1 {
		t.Fatalf("stale: %d fetches, %v", n, got)
	}
	// Cancel forgets the fresh result; so does CancelAll.
	d.Cancel("c", "r")
	got = nil
	d.Fetch("c", "r", rec("after-cancel"))
	q.run(t)
	if n, _ := svc.counts(); n != 3 {
		t.Fatalf("cancel kept the memo (%d)", n)
	}
	d.CancelAll()
	d.Fetch("c", "r", rec("after-all"))
	q.run(t)
	if n, _ := svc.counts(); n != 4 {
		t.Fatalf("cancel all kept the memo (%d)", n)
	}
	// Errors reach the callback and are not memoised.
	got = nil
	d.Fetch("c", "bad", rec("bad"))
	q.run(t)
	d.Fetch("c", "bad", rec("bad2"))
	q.run(t)
	if len(got) != 2 || got[0] != "bad::io" {
		t.Fatalf("errors %v", got)
	}
	// A panicking callback does not stop the next one.
	ok := false
	svc.setGate(make(chan struct{}))
	d.Fetch("c", "p", func(model.Media, error) { panic("boom") })
	d.Fetch("c", "p", func(model.Media, error) { ok = true })
	close(svc.gateCh())
	q.run(t)
	if !ok || !d.Settled() {
		t.Fatal("second callback skipped")
	}
	// Without a service nothing runs.
	none := newMediaDownloads(nil, nil, q.post)
	ran := false
	none.Fetch("c", "r", func(model.Media, error) { ran = true })()
	if ran || none.Available() {
		t.Fatal("no-service fetch ran")
	}
}

func TestMediaHostHelpers(t *testing.T) {
	// Pure: no display needed; nil and service-less hosts are inert.
	if _, ok := mediaService(nil); ok {
		t.Fatal("nil host has media")
	}
	h := &Host{c: &Context{Backend: struct {
		model.Backend
		*recMedia
	}{nil, newRecMedia()}}}
	if _, ok := mediaService(h); !ok {
		t.Fatal("media service not found")
	}
	d := mediaDownloadsFor(h)
	if d != mediaDownloadsFor(h) || !d.Available() {
		t.Fatal("coordinator not kept per host")
	}
	l := mediaLoaderFor(h)
	if l != mediaLoaderFor(h) || hostPost(h) == nil || hostPost(nil) == nil {
		t.Fatal("loader not kept per host")
	}
	// The logout handler cancels the session's downloads.
	svc := newRecMedia()
	svc.setGate(make(chan struct{}))
	d.svc = svc
	q := make(mediaQueue, 4)
	d.post = q.post
	d.Start("c", "m")
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 1 })
	onMediaLogout(h, model.Event{Type: model.EventLoggedOut})
	q.run(t)
	if svc.cancelled != 1 {
		t.Fatal("logout did not cancel")
	}
	onMediaLogout(&Host{}, model.Event{}) // no coordinator yet
	if texPaintable(nil) != nil {
		t.Fatal("nil texture paintable")
	}
}

func TestGlibAfter(t *testing.T) {
	// GLib timers need no display; the default main context is pumped here.
	mc := glibv2.MainContextDefault()
	pump := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			if !mc.Iteration(false) {
				time.Sleep(time.Millisecond)
			}
		}
	}
	fired := 0
	stop := glibAfter(5*time.Millisecond, func() { fired++ })
	pump(60 * time.Millisecond)
	stop() // after firing: a no-op (no "source not found" warning)
	stopped := glibAfter(5*time.Millisecond, func() { fired += 10 })
	stopped()
	stopped()
	pump(60 * time.Millisecond)
	if fired != 1 {
		t.Fatalf("fired %d", fired)
	}
}

// TestLoaderSkipsCacheWithoutWaiters: a decode whose every ticket was
// cancelled is not wrapped or cached; one with a live waiter is, and a
// later request for the abandoned one decodes again.
func TestLoaderSkipsCacheWithoutWaiters(t *testing.T) {
	q := make(mediaQueue, 16)
	dec := &fakeDecoder{gate: make(chan struct{}), started: make(chan textureKey, 16)}
	wraps := 0
	l := newMediaLoader(q.post, dec.decode, func(d decodeResult) cachedTexture { wraps++; return fakeWrap(d) })
	l.workers = 1
	big := imageRequest{Path: "big", W: 64, H: 64, Scale: 1}
	c1 := l.Load(big, func(cachedTexture, error) { t.Error("abandoned callback ran") })
	c2 := l.Load(big, func(cachedTexture, error) { t.Error("abandoned callback ran") })
	<-dec.started
	c1()
	c2()
	dec.gate <- struct{}{}
	q.run(t)
	if _, ok := l.Cached(big); ok || wraps != 0 || l.cache.Len() != 0 || !l.Idle() {
		t.Fatalf("abandoned: cached %v wraps %d", ok, wraps)
	}
	got := 0
	l.Load(big, func(tx cachedTexture, err error) {
		if err == nil && tx.W == 64 {
			got++
		}
	})
	<-dec.started
	dec.gate <- struct{}{}
	q.run(t)
	if got != 1 || wraps != 1 || dec.n() != 2 {
		t.Fatalf("live waiter: got %d wraps %d decodes %d", got, wraps, dec.n())
	}
	if _, ok := l.Cached(big); !ok {
		t.Fatal("delivered result not cached")
	}
}

func TestLoaderDropChat(t *testing.T) {
	q := make(mediaQueue, 8)
	dec := &fakeDecoder{}
	l := newMediaLoader(q.post, dec.decode, fakeWrap)
	a := imageRequest{ChatID: "a", Path: "same", W: 4, H: 4}
	b, shared, pending := a, a, a
	b.ChatID, shared.ChatID, pending.Path = "b", "", "pending"
	delivered := 0
	cb := func(tx cachedTexture, err error) {
		if err != nil || tx.W != 4 {
			t.Fatalf("load: %v, width %d", err, tx.W)
		}
		delivered++
	}
	for _, r := range []imageRequest{a, b, shared} {
		l.Load(r, cb)
		q.run(t)
	}
	l.Load(pending, cb)
	l.dropChat("")
	l.dropChat("a")
	q.run(t)
	if delivered != 4 || !l.Idle() || l.cache.Cost() != 2*4*4*4 {
		t.Fatalf("delivered %d, idle %t, cache cost %d", delivered, l.Idle(), l.cache.Cost())
	}
	for r, want := range map[imageRequest]bool{a: false, pending: false, b: true, shared: true} {
		if _, ok := l.Cached(r); ok != want {
			t.Errorf("%+v cached %t, want %t", r, ok, want)
		}
	}
	l.Load(a, cb)
	q.run(t)
	if _, ok := l.Cached(a); !ok || delivered != 5 {
		t.Fatal("returning to the chat did not reload the texture")
	}
}

func TestExplicitDownloadStopSurvivesRebind(t *testing.T) {
	svc := newRecMedia()
	d, q, timers, _, _ := newTestDownloads(svc)
	svc.setGate(make(chan struct{}))
	d.Start("chat", "file")
	d.Cancel("chat", "file")
	q.run(t)
	d.Auto("chat", "file")
	var cancelled bool
	d.AutoFetch("chat", "file", func(_ model.Media, err error) { cancelled = errors.Is(err, context.Canceled) })
	timers.fire()
	if n, _ := svc.counts(); n != 1 || !cancelled || d.Downloading("chat", "file") {
		t.Fatal("cancelled download restarted after bind")
	}
	svc.setGate(nil)
	d.Start("chat", "file")
	q.run(t)
	if n, _ := svc.counts(); n != 2 {
		t.Fatal("explicit download should resume")
	}
}
