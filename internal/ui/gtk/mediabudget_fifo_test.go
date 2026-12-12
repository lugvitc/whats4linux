package gtkui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// waitQueued waits until b has n queued requests.
func waitQueued(t *testing.T, b *memBudget, n int) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for b.waiting() != n {
		if time.Now().After(end) {
			t.Fatalf("%d queued, want %d", b.waiting(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMemBudgetFIFO(t *testing.T) {
	b := newMemBudget(100)
	if err := b.acquire(60); err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 2)
	go func() { b.acquire(50); order <- "big" }() // waits: 60+50 > 100
	waitQueued(t, b, 1)
	go func() { b.acquire(30); order <- "small" }() // would fit, but queues behind "big"
	waitQueued(t, b, 2)
	select {
	case got := <-order:
		t.Fatalf("%s overtook the queue", got)
	case <-time.After(30 * time.Millisecond):
	}
	b.release(60)
	if a, c := <-order, <-order; a+c != "bigsmall" && a+c != "smallbig" {
		t.Fatalf("order %s %s", a, c)
	}
	if b.inUse() != 80 || b.waiting() != 0 {
		t.Fatalf("in use %d, waiting %d", b.inUse(), b.waiting())
	}
	// Nothing queued and room: granted at once.
	if err := b.acquire(20); err != nil || b.inUse() != 100 {
		t.Fatal("direct grant")
	}
	b.release(100)
}

func TestMemBudgetCancel(t *testing.T) {
	b := newMemBudget(100)
	b.acquire(60)
	// A cancelled waiter leaves the queue with ctx's error.
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() { got <- b.acquireCtx(ctx, 50) }()
	waitQueued(t, b, 1)
	// A smaller request queued behind it waits for it...
	small := make(chan error, 1)
	go func() { small <- b.acquire(10) }()
	waitQueued(t, b, 2)
	// ...and is granted when the head gives up.
	cancel()
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled acquire: %v", err)
	}
	if err := <-small; err != nil || b.inUse() != 70 || b.waiting() != 0 {
		t.Fatalf("after cancel: %v, %d in use, %d waiting", err, b.inUse(), b.waiting())
	}
	// An already ended context still gets a free grant (no wait needed).
	if err := b.acquireCtx(ctx, 10); err != nil {
		t.Fatalf("free room with an ended ctx: %v", err)
	}
	b.release(80)
	if b.inUse() != 0 {
		t.Fatal("not back to zero")
	}
}

// TestMemBudgetGrantCancelRace: a waiter cancelled while being granted
// either keeps the grant (nil) or gives it back (error); the books stay
// balanced either way.
func TestMemBudgetGrantCancelRace(t *testing.T) {
	for range 200 {
		b := newMemBudget(10)
		b.acquire(10)
		ctx, cancel := context.WithCancel(context.Background())
		got := make(chan error, 1)
		go func() { got <- b.acquireCtx(ctx, 10) }()
		waitQueued(t, b, 1)
		go cancel()
		b.release(10)
		err := <-got
		switch {
		case err == nil && b.inUse() != 10:
			t.Fatalf("kept the grant but %d in use", b.inUse())
		case err != nil && b.inUse() != 0:
			t.Fatalf("gave up but %d in use", b.inUse())
		}
		cancel()
	}
}

// TestLoaderCancelStopsBudgetWait: a running decode waiting for the memory
// budget stops waiting when its last ticket is cancelled, nothing is
// delivered or cached, and a new request starts a new decode.
func TestLoaderCancelStopsBudgetWait(t *testing.T) {
	b := newMemBudget(10)
	b.acquire(10) // full
	q := make(mediaQueue, 16)
	var calls atomic.Int32
	ended := make(chan error, 4)
	l := newMediaLoaderCtx(q.post, func(ctx context.Context, k textureKey) (decodeResult, error) {
		calls.Add(1)
		if err := b.acquireCtx(ctx, 5); err != nil {
			ended <- err
			return decodeResult{}, err
		}
		defer b.release(5)
		ended <- nil
		return decodeResult{Img: decodedImage{W: 1, H: 1, Stride: 4, Pix: make([]byte, 4)}}, nil
	}, fakeWrap)
	req := imageRequest{Path: "waits", W: 1, H: 1, Scale: 1}
	delivered := false
	cancelTicket := l.Load(req, func(cachedTexture, error) { delivered = true })
	waitQueued(t, b, 1)
	cancelTicket()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("decode kept waiting: %v", err)
	}
	q.run(t) // the abandoned result
	if delivered {
		t.Fatal("cancelled ticket got a result")
	}
	if _, ok := l.Cached(req); ok {
		t.Fatal("abandoned result cached")
	}
	if !l.Idle() {
		t.Fatal("not idle after the abandoned job")
	}
	// The picture is asked for again: a fresh decode, delivered.
	var got error = errors.New("none")
	l.Load(req, func(_ cachedTexture, err error) { got = err })
	waitQueued(t, b, 1)
	b.release(10)
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	q.run(t)
	if got != nil || calls.Load() != 2 {
		t.Fatalf("second load: %v after %d decodes", got, calls.Load())
	}
	if _, ok := l.Cached(req); !ok {
		t.Fatal("second result not cached")
	}
}

// TestDecodeRequestCtxCancelled: an ended context stops a decode that has
// to wait for the shared budget (still and animated paths).
func TestDecodeRequestCtxCancelled(t *testing.T) {
	full := decodeMemBudget.max
	if err := decodeMemBudget.acquire(full); err != nil {
		t.Fatal(err)
	}
	defer decodeMemBudget.release(full)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, k := range []textureKey{
		{Path: "testdata/media/alpha.png", W: 8, H: 8},
		{Path: "testdata/media/anim.webp", W: 48, H: 48, Anim: true},
	} {
		if _, err := decodeRequestCtx(ctx, k); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", k.Path, err)
		}
	}
	if decodeMemBudget.waiting() != 0 {
		t.Fatal("a cancelled decode stayed queued")
	}
}
