package gtkui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestMemBudget(t *testing.T) {
	b := newMemBudget(100)
	if err := b.acquire(101); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over the whole budget: %v", err)
	}
	if err := b.acquire(60); err != nil || b.inUse() != 60 {
		t.Fatal("acquire 60")
	}
	got := make(chan error, 1)
	go func() { got <- b.acquire(50) }() // waits: 60+50 > 100
	select {
	case <-got:
		t.Fatal("second acquire did not wait")
	case <-time.After(30 * time.Millisecond):
	}
	b.release(60)
	if err := <-got; err != nil || b.inUse() != 50 {
		t.Fatalf("after release: %v, %d", err, b.inUse())
	}
	b.release(1000) // never below zero
	if err := b.acquire(-5); err != nil || b.inUse() != 0 {
		t.Fatal("negative acquire")
	}
	b.release(-5)
	if decodeMemBudget.max != decodeBudgetBytes {
		t.Fatal("shared budget size")
	}
}

func TestDecodeCost(t *testing.T) {
	var jbuf bytes.Buffer
	if err := jpeg.Encode(&jbuf, image.NewRGBA(image.Rect(0, 0, 10, 20)), nil); err != nil {
		t.Fatal(err)
	}
	png16 := encodePNG(t, image.NewNRGBA64(image.Rect(0, 0, 10, 20)))
	var gbuf bytes.Buffer
	if err := gif.Encode(&gbuf, image.NewPaletted(image.Rect(0, 0, 10, 20), []color.Color{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	anim := mediaTestdata(t, "anim_lossless.webp")
	cases := []struct {
		name string
		data []byte
		anim bool
		want int64
	}{
		{"baseline jpeg", jbuf.Bytes(), false, 200 * costJPEG},
		{"progressive jpeg", mediaTestdata(t, "progressive.jpg"), false, 64 * 32 * costJPEGProgressive},
		{"png", encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 10, 20))), false, 200 * costPNG},
		{"16-bit png", png16, false, 200 * costPNG16},
		{"gif", gbuf.Bytes(), false, 200 * costGIF},
		{"still webp", mediaTestdata(t, "still.webp"), false, 96 * 96 * costWebP},
		{"anim first frame", anim, false, 96 * 96 * costWebPAnimFirst},
		{"anim", anim, true, 96*96*costWebPAnim + defaultAnimLimits.MaxBytes},
	}
	for _, c := range cases {
		if got, err := decodeCost(c.data, c.anim, defaultLimits, defaultAnimLimits); err != nil || got != c.want {
			t.Errorf("%s: %d %v, want %d", c.name, got, err, c.want)
		}
	}
	// Header errors and limits, as a decode would report them.
	for name, data := range map[string][]byte{
		"garbage": []byte("nope"), "jpeg": {0xFF, 0xD8, 0xFF, 0xE0}, "png": []byte("\x89PNG\r\n\x1a\n"),
		"gif": []byte("GIF89a"), "webp": []byte("RIFF\x04\x00\x00\x00WEBPVP8 "), "short vp8x": anim[:26],
	} {
		if _, err := decodeCost(data, false, defaultLimits, defaultAnimLimits); !errors.Is(err, ErrUnsupportedImage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := decodeCost(mediaTestdata(t, "bomb.png"), false, defaultLimits, defaultAnimLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb: %v", err)
	}
	small := decodeLimits{MaxFileBytes: 1 << 20, MaxSourcePixels: 100, MaxSide: 50}
	if _, err := decodeCost(anim, true, small, defaultAnimLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("anim canvas: %v", err)
	}
	if _, err := decodeCost(anim, false, small, defaultAnimLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("anim first canvas: %v", err)
	}
}

func TestJPEGProgressive(t *testing.T) {
	if !jpegProgressive(mediaTestdata(t, "progressive.jpg")) || jpegProgressive(mediaTestdata(t, "exif6.jpg")) {
		t.Fatal("progressive detection")
	}
	for name, data := range map[string][]byte{
		"short":      {0xFF, 0xD8},
		"not jpeg":   []byte("PNG!"),
		"no marker":  {0xFF, 0xD8, 0x00, 0x00, 0, 0},
		"bad length": {0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x01, 0, 0},
		"sos first":  {0xFF, 0xD8, 0xFF, 0xDA, 0, 4, 0, 0},
		"fill, rst":  {0xFF, 0xD8, 0xFF, 0xFF, 0xD0, 0xFF, 0x01, 0xFF, 0xC2, 0, 0},
	} {
		want := name == "fill, rst"
		if got := jpegProgressive(data); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// withBudget swaps the shared decode budget for the test.
func withBudget(t *testing.T, max int64) {
	t.Helper()
	prev := decodeMemBudget
	decodeMemBudget = newMemBudget(max)
	t.Cleanup(func() { decodeMemBudget = prev })
}

func TestDecodeRequestBudget(t *testing.T) {
	// 64×32 progressive JPEG needs ~30 KiB: refused by a 20 KiB budget
	// (the part keeps its thumbnail), decoded within 64 KiB.
	k := textureKey{Path: filepath.Join("testdata", "media", "progressive.jpg"), W: 32, H: 16, Fit: fitCover}
	withBudget(t, 20<<10)
	if _, err := decodeRequest(k); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over budget: %v", err)
	}
	// An animation over the budget falls back to its first frame, which
	// is refused too here.
	ka := textureKey{Path: filepath.Join("testdata", "media", "anim_lossless.webp"), W: 48, H: 48, Fit: fitContain, Anim: true}
	if _, err := decodeRequest(ka); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("anim over budget: %v", err)
	}
	withBudget(t, 64<<10)
	if r, err := decodeRequest(k); err != nil || r.Img.W != 32 || decodeMemBudget.inUse() != 0 {
		t.Fatalf("within budget: %v, in use %d", err, decodeMemBudget.inUse())
	}
	if _, err := decodeRequest(textureKey{Path: filepath.Join("testdata", "media", "README"), W: 4, H: 4}); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("not an image: %v", err)
	}
}

func TestDecodeRequestAnimHalves(t *testing.T) {
	// 3 frames of 96×96×4 = 110 KiB do not fit 64 KiB; 48×48 does: the
	// animation comes back at half size instead of a static first frame.
	prev := defaultAnimLimits
	defaultAnimLimits = animLimits{MaxFrames: 120, MaxBytes: 64 << 10}
	t.Cleanup(func() { defaultAnimLimits = prev })
	k := textureKey{Path: filepath.Join("testdata", "media", "anim_lossless.webp"), W: 96, H: 96, Fit: fitContain, Anim: true}
	r, err := decodeRequest(k)
	if err != nil || len(r.Frames) != 3 || r.Img.W != 48 {
		t.Fatalf("halved: %v, %d frames of %d", err, len(r.Frames), r.Img.W)
	}
	// Too many frames: halving cannot help; the first frame is shown.
	defaultAnimLimits = animLimits{MaxFrames: 2, MaxBytes: 64 << 10}
	if r, err = decodeRequest(k); err != nil || r.Frames != nil || r.Img.W != 96 {
		t.Fatalf("frame limit: %v", err)
	}
	// A broken animation falls back to the still path.
	data, _ := os.ReadFile(k.Path)
	if _, ok := decodeAnimRequest(context.Background(), data[:60], k); ok {
		t.Fatal("broken animation decoded")
	}
}

func TestGIFFirstFrameOnScreen(t *testing.T) {
	// Logical screen 10×10, first frame 5×5 at (5,5): composed in place,
	// the rest transparent.
	frame := image.NewPaletted(image.Rect(5, 5, 10, 10), []color.Color{color.RGBA{0, 0, 255, 255}})
	g := &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: 10, Height: 10, ColorModel: frame.Palette}}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	d, err := decodeBytes(buf.Bytes(), 10, 10, fitContain, defaultLimits)
	if err != nil || d.W != 10 || d.H != 10 {
		t.Fatalf("%v %d×%d", err, d.W, d.H)
	}
	if px(d, 2, 2)[3] != 0 || px(d, 7, 7) != [4]byte{0, 0, 255, 255} {
		t.Fatalf("composition: %v %v", px(d, 2, 2), px(d, 7, 7))
	}
}

func TestLoaderRemembersFailures(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("not a png"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := make(mediaQueue, 16)
	calls := 0
	l := newMediaLoader(q.post, func(k textureKey) (decodeResult, error) {
		calls++
		if k.Path == filepath.Join(dir, "gone.png") {
			return decodeResult{}, os.ErrNotExist
		}
		return decodeResult{}, ErrUnsupportedImage
	}, fakeWrap)
	l.stat = os.Stat
	req := imageRequest{Path: bad, W: 4, H: 4}
	load := func(r imageRequest) error {
		var got error
		l.Load(r, func(_ cachedTexture, err error) { got = err })
		q.run(t)
		return got
	}
	for range 3 {
		if err := load(req); !errors.Is(err, ErrUnsupportedImage) {
			t.Fatalf("error %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("corrupt file decoded %d times", calls)
	}
	// A new version of the file (other size/mtime) is decoded again.
	if err := os.WriteFile(bad, []byte("still not a png, longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	load(req)
	if calls != 2 {
		t.Fatalf("new version not decoded (%d)", calls)
	}
	// Missing files and other errors are not remembered.
	gone := imageRequest{Path: filepath.Join(dir, "gone.png"), W: 4, H: 4}
	load(gone)
	load(gone)
	if calls != 4 {
		t.Fatalf("missing file remembered (%d)", calls)
	}
}

func TestLoaderDropNotifies(t *testing.T) {
	q := make(mediaQueue, 64)
	dec := &fakeDecoder{gate: make(chan struct{}), started: make(chan textureKey, 64)}
	l := newMediaLoader(q.post, dec.decode, fakeWrap)
	l.workers, l.maxPending = 1, 1
	l.Load(imageRequest{Path: "busy", W: 1, H: 1}, func(cachedTexture, error) {})
	<-dec.started
	var dropped error
	l.Load(imageRequest{Path: "old", W: 1, H: 1}, func(_ cachedTexture, err error) { dropped = err })
	l.Load(imageRequest{Path: "quiet", W: 1, H: 1}, func(cachedTexture, error) {}) // drops "old"
	if l.Idle() {
		t.Fatal("idle with a drop to deliver")
	}
	q.run(t)
	if !errors.Is(dropped, errLoadDropped) {
		t.Fatalf("dropped job: %v", dropped)
	}
	// A cancelled job leaves the queue at once (nothing to drop later).
	c := l.Load(imageRequest{Path: "nobody", W: 1, H: 1}, func(cachedTexture, error) {}) // drops "quiet"
	q.run(t)
	c()
	l.Load(imageRequest{Path: "last", W: 1, H: 1}, func(cachedTexture, error) {})
	q.none(t)
	// dropLocked of a job nobody waits for posts nothing.
	l.mu.Lock()
	l.dropLocked(&loadJob{waiters: map[uint64]func(cachedTexture, error){}})
	l.mu.Unlock()
	q.none(t)
	dec.gate <- struct{}{}
	q.run(t) // busy
	<-dec.started
	dec.gate <- struct{}{}
	q.run(t) // last
	if !l.Idle() {
		t.Fatal("not idle")
	}
}

func TestDownloadsAutoReleased(t *testing.T) {
	svc := newRecMedia()
	svc.setGate(make(chan struct{}))
	d, q, tm, _, _ := newTestDownloads(svc)

	// Auto-started, its bubble unbound and not rebound: cancelled.
	d.Hold("c", "a")
	d.Auto("c", "a")
	tm.fire()
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 1 })
	d.Release("c", "a")
	tm.fire()
	q.run(t)
	if svc.cancelled != 1 || d.Downloading("c", "a") {
		t.Fatal("unheld auto download kept")
	}
	// Rebound within the grace (a progress rebind): kept.
	d.Hold("c", "b")
	d.Auto("c", "b")
	tm.fire()
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 2 })
	d.Release("c", "b")
	d.Hold("c", "b")
	tm.fire()
	if !d.Downloading("c", "b") {
		t.Fatal("rebound auto download cancelled")
	}
	// Two bubbles: one release keeps it held.
	d.Hold("c", "b")
	d.Release("c", "b")
	if d.holds[mediaKey{"c", "b"}] != 1 {
		t.Fatal("hold count")
	}
	// A click joins: no longer auto, survives the release.
	d.Start("c", "b")
	d.Release("c", "b")
	tm.fire()
	if !d.Downloading("c", "b") {
		t.Fatal("clicked download cancelled")
	}
	// Manual downloads and Fetch waiters are never dropped.
	d.Start("c", "m")
	d.Hold("c", "m")
	d.Release("c", "m")
	tm.fire()
	d.Hold("c", "f")
	d.Auto("c", "f")
	tm.fire()
	d.Fetch("c", "f", func(model.Media, error) {})
	d.Release("c", "f")
	tm.fire()
	if !d.Downloading("c", "m") || !d.Downloading("c", "f") {
		t.Fatal("manual or awaited download cancelled")
	}
	close(svc.gateCh())
	for range 3 {
		q.run(t)
	}
	var nd *mediaDownloads
	nd.Hold("c", "x")
	nd.Release("c", "x")
}

func TestActivationKey(t *testing.T) {
	for _, k := range []uint{gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_space} {
		if !activationKey(k, 0) || activationKey(k, gdk.ControlMask) || activationKey(k, gdk.AltMask) {
			t.Fatalf("key %d", k)
		}
	}
	if activationKey('a', 0) {
		t.Fatal("letter activates")
	}
}
