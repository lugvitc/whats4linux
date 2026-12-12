// M4 measurements (Task 8): idle CPU on the m4 chat once its GIFs and
// animated stickers rested (with a GIF on screen), idle CPU with the
// lightbox open on an image, and the scrolling cost of a generated
// 300-image variant of the m4 group (RSS against the texture cache caps,
// frame time against the M2 scroll bench). Skipped unless W4L_M4_BENCH is
// set; GSK_RENDERER picks the renderer (cairo when unset, like the scroll
// bench):
//
//	W4L_M4_BENCH=1 go test ./internal/ui/gtk/ -run 'TestM4IdleCPU|TestM4ScrollCost' -v -timeout 30m

//go:build !race

package gtkui

import (
	"bufio"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	m4BenchIdle     = 5 * time.Second
	m4BenchImages   = 300
	m4BenchPasses   = 3
	m4BenchStep     = 300 // px per frame while flinging (about one picture)
	m4BenchMaxPhase = 240 * time.Second
)

func skipUnlessM4Bench(t *testing.T) {
	t.Helper()
	if os.Getenv("W4L_M4_BENCH") == "" {
		t.Skip("W4L_M4_BENCH not set")
	}
	if _, ok := os.LookupEnv(benchRendererEnv); !ok {
		t.Setenv(benchRendererEnv, "cairo") // the app's default at scale 1
	}
}

// rssBytes is the process's resident set (VmRSS).
func rssBytes() int64 {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			return kb << 10
		}
	}
	return 0
}

func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

// benchStep is one stage of a benchmark run: poll is called every frame
// (with the frame clock's counter) until it returns true.
type benchStep struct {
	name string
	poll func(u *ui, frame int64) bool
}

// runBench runs the real UI on b with chatID open at 1280×800 and drives
// steps from a tick callback on the timeline (one stage at a time, each
// limited to m4BenchMaxPhase).
func runBench(t *testing.T, b model.Backend, chatID string, steps []benchStep) {
	t.Helper()
	testUI(t)
	app := gtk.NewApplication(AppID+".m4bench", gio.ApplicationNonUnique)
	exit := 0
	var failure string
	app.ConnectActivate(func() {
		u, err := newUI(app, b, Options{Theme: "light", Page: PageMain, Width: 1280, Height: 800, SelectChat: chatID}, &exit)
		if err != nil {
			failure = err.Error()
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		deadline := time.Now().Add(60 * time.Second)
		coreglib.TimeoutAdd(50, func() bool {
			if time.Now().After(deadline) {
				failure = "chat never loaded"
				app.Quit()
				return false
			}
			if !u.chatView.Loaded() || u.chatView.tickID != 0 {
				return true
			}
			i := 0
			phaseEnd := time.Now().Add(m4BenchMaxPhase)
			u.chatView.list.AddTickCallback(func(_ gtk.Widgetter, fc gdk.FrameClocker) bool {
				frame := gdk.BaseFrameClock(fc).FrameCounter()
				if time.Now().After(phaseEnd) {
					a := u.chatView.adj
					failure = fmt.Sprintf("timed out in %s (scroll %.0f of %.0f, page %.0f, frame %d)", steps[i].name, a.Value(), a.Upper(), a.PageSize(), frame)
					app.Quit()
					return false
				}
				if !steps[i].poll(u, frame) {
					return true
				}
				t.Logf("step %q done", steps[i].name)
				i++
				phaseEnd = time.Now().Add(m4BenchMaxPhase)
				if i == len(steps) {
					app.Quit()
					return false
				}
				return true
			})
			return false
		})
	})
	if status := app.Run(nil); status != 0 || exit != 0 {
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if failure != "" {
		t.Fatal(failure)
	}
}

// idleMeasure measures CPU and frames over m4BenchIdle with nothing to do.
// It is driven by a GLib timeout, not a tick callback, so the measurement
// itself asks for no frames.
type idleMeasure struct {
	cpu    time.Duration
	frames int64
}

// mediaSettled: no decode queued or running, no download in flight, no
// GIF stream or animated sticker running.
func mediaSettled(h *Host) bool {
	return mediaLoaderFor(h).Idle() && mediaDownloadsFor(h).Settled() &&
		gifBudget.InUse() == 0 && stickerBudget.inUse() == 0
}

// TestM4IdleCPU measures idle CPU on the m4 chat after GIFs and animated
// stickers rested (the rested GIF stays on screen), then with the lightbox
// open on an image. Plan: < 0.3 s per 5 s each.
func TestM4IdleCPU(t *testing.T) {
	skipUnlessM4Bench(t)
	fb, err := fake.New(fake.Options{Scenario: "m4", Seed: 1, MediaDir: t.TempDir(), AvatarDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	var chatIdle, boxIdle idleMeasure
	var gifSeen bool
	var gifOnScreen bool
	var loaded time.Time
	var lbErr error
	lbDone := false
	runIdleBench(t, fb, fake.M4ChatID, []idleStage{
		{"GIFs and stickers rest", func(u *ui) bool {
			h := u.c.host()
			if loaded.IsZero() {
				loaded = time.Now()
			}
			if gifBudget.InUse() > 0 || stickerBudget.inUse() > 0 {
				gifSeen = true
			}
			// Let them start (auto-download 200 ms, decode), then rest.
			return time.Since(loaded) > 12*time.Second && mediaSettled(h)
		}, nil},
		{"idle on the chat", func(u *ui) bool {
			for v := range playerPartsFor(u.c.host()).video {
				if v.gif && inViewport(v.root) {
					gifOnScreen = true
				}
			}
			return true
		}, &chatIdle},
		{"open the lightbox", func(u *ui) bool {
			if !lbDone && lightboxSlotOf(u.c.host()).cur == nil {
				shotLightbox(u.c.host(), fake.M4ChatID, fake.M4MsgImage, 1, func(err error) { lbErr, lbDone = err, true })
			}
			return lbDone
		}, nil},
		{"idle with the lightbox", func(u *ui) bool { return true }, &boxIdle},
	})
	if lbErr != nil {
		t.Fatal(lbErr)
	}
	t.Logf("renderer %s", os.Getenv(benchRendererEnv))
	t.Logf("GIF/sticker animated before resting: %v; a rested GIF in view while idle: %v", gifSeen, gifOnScreen)
	t.Logf("idle on the m4 chat (rested): %v CPU over %v, %d frames", chatIdle.cpu.Round(time.Millisecond), m4BenchIdle, chatIdle.frames)
	t.Logf("idle with the lightbox open on an image: %v CPU over %v, %d frames", boxIdle.cpu.Round(time.Millisecond), m4BenchIdle, boxIdle.frames)
	for name, m := range map[string]idleMeasure{"chat": chatIdle, "lightbox": boxIdle} {
		if m.cpu > 300*time.Millisecond {
			t.Errorf("%s idle CPU %v > 0.3 s per 5 s", name, m.cpu)
		}
	}
}

// idleStage is a stage of runIdleBench: wait polls every 50 ms until
// true; measure (when set) then records CPU and frames over m4BenchIdle
// with nothing else running.
type idleStage struct {
	name    string
	wait    func(u *ui) bool
	measure *idleMeasure
}

// runIdleBench runs stages from GLib timeouts (no tick callback, so the
// harness asks for no frames while measuring).
func runIdleBench(t *testing.T, b model.Backend, chatID string, stages []idleStage) {
	t.Helper()
	testUI(t)
	app := gtk.NewApplication(AppID+".m4idle", gio.ApplicationNonUnique)
	exit := 0
	var failure string
	app.ConnectActivate(func() {
		u, err := newUI(app, b, Options{Theme: "light", Page: PageMain, Width: 1280, Height: 800, SelectChat: chatID}, &exit)
		if err != nil {
			failure = err.Error()
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		i := 0
		var deadline time.Time
		var mStart time.Time
		var cpu0 time.Duration
		var f0 int64
		frames := func() int64 {
			if fc := u.window.FrameClock(); fc != nil {
				return gdk.BaseFrameClock(fc).FrameCounter()
			}
			return 0
		}
		loaded := false
		coreglib.TimeoutAdd(50, func() bool {
			if !loaded {
				if deadline.IsZero() {
					deadline = time.Now().Add(60 * time.Second)
				}
				if time.Now().After(deadline) {
					failure = "chat never loaded"
					app.Quit()
					return false
				}
				if !u.chatView.Loaded() || u.chatView.tickID != 0 {
					return true
				}
				loaded, deadline = true, time.Now().Add(m4BenchMaxPhase)
			}
			st := stages[i]
			switch {
			case !mStart.IsZero():
				if time.Since(mStart) < m4BenchIdle {
					return true
				}
				st.measure.cpu, st.measure.frames = cpuTime()-cpu0, frames()-f0
				mStart = time.Time{}
			case time.Now().After(deadline):
				failure = "timed out in " + st.name
				app.Quit()
				return false
			case !st.wait(u):
				return true
			case st.measure != nil:
				mStart, cpu0, f0 = time.Now(), cpuTime(), frames()
				return true
			}
			t.Logf("stage %q done", st.name)
			i++
			deadline = time.Now().Add(m4BenchMaxPhase)
			if i == len(stages) {
				app.Quit()
				return false
			}
			return true
		})
	})
	if status := app.Run(nil); status != 0 || exit != 0 {
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if failure != "" {
		t.Fatal(failure)
	}
}

// --- 300-image variant of the m4 group ---

// benchBackend is the fake m4 scenario whose group holds benchImages
// generated pictures (Ready, distinct files) instead of its fixtures.
type benchBackend struct {
	*fake.Backend
	msgs  []model.Message // oldest first
	media map[string]model.Media
}

func newBenchBackend(t *testing.T, n int) *benchBackend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m4", Seed: 1, MediaDir: t.TempDir(), AvatarDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	tmpl, err := fb.FetchMessages(context.Background(), fake.M4GroupID, 1, nil)
	if err != nil || len(tmpl) == 0 {
		t.Fatalf("group template: %v", err)
	}
	dir := t.TempDir()
	sizes := [][2]int{{800, 600}, {600, 800}, {1200, 500}, {640, 640}}
	start := time.Now().Add(-time.Duration(n+1) * time.Minute)
	bb := &benchBackend{Backend: fb, media: map[string]model.Media{}}
	for i := range n {
		w, h := sizes[i%len(sizes)][0], sizes[i%len(sizes)][1]
		p := filepath.Join(dir, fmt.Sprintf("img-%03d.jpg", i))
		writeBenchJPEG(t, p, w, h, i)
		fi, _ := os.Stat(p)
		md := model.Media{Mime: "image/jpeg", Width: w, Height: h, Size: fi.Size(), State: model.MediaReady, LocalPath: p}
		m := tmpl[0]
		m.ID = fmt.Sprintf("bench-%03d", i)
		m.ChatID, m.Kind, m.Text, m.Entities = fake.M4GroupID, model.KindImage, "", nil
		m.At, m.Seq = start.Add(time.Duration(i)*time.Minute), int64(i+1)
		m.Reactions, m.Quote = nil, nil
		mdc := md
		m.Media = &mdc
		bb.msgs = append(bb.msgs, m)
		bb.media[m.ID] = md
	}
	return bb
}

// writeBenchJPEG writes a w×h gradient (distinct per i) as a JPEG.
func writeBenchJPEG(t *testing.T, path string, w, h, i int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{uint8(x*255/w + i), uint8(y*255/h + 3*i), uint8(7 * i), 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
}

func (b *benchBackend) FetchMessages(ctx context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	if chatID != fake.M4GroupID {
		return b.Backend.FetchMessages(ctx, chatID, limit, before)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	end := len(b.msgs)
	if before != nil {
		end = sort.Search(len(b.msgs), func(i int) bool { return !model.CursorOf(b.msgs[i]).Before(*before) })
	}
	start := max(end-max(limit, 1), 0)
	return append([]model.Message(nil), b.msgs[start:end]...), nil
}

func (b *benchBackend) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error) {
	if md, ok := b.media[messageID]; ok && chatID == fake.M4GroupID {
		return md, ctx.Err()
	}
	return b.Backend.FetchMedia(ctx, chatID, messageID)
}

func (b *benchBackend) MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error) {
	if _, ok := b.media[messageID]; ok && chatID == fake.M4GroupID {
		return "", nil
	}
	return b.Backend.MediaThumbnail(ctx, chatID, messageID)
}

// TestM4ScrollCost scrolls the 300-image group top↔bottom three times
// (older pages load on the way up) and reports RSS against the texture
// cache caps, CPU and the frame time while flinging. Plan: RSS within the
// caps + 60 MB of the M2 baseline; frame time ≤ M2 scroll bench + 20 %.
func TestM4ScrollCost(t *testing.T) {
	skipUnlessM4Bench(t)
	bb := newBenchBackend(t, m4BenchImages)

	type pass struct {
		cpu    time.Duration
		frames int64
		dur    time.Duration
	}
	var passes []pass
	var rss0, rssPeak, rss1, rss1GC int64
	var cacheLen int
	var cacheCost int64
	var ms runtime.MemStats
	var settleStart time.Time
	var pStart time.Time
	var pCPU time.Duration
	var pFrame int64
	dir, still := 0, 0 // dir: -1 up, +1 down
	n := 0
	rows := newRowTracker()
	var rowsTorn int

	settled := func(u *ui) bool {
		h := u.c.host()
		if !mediaLoaderFor(h).Idle() || !mediaDownloadsFor(h).Settled() {
			settleStart = time.Time{}
			return false
		}
		if settleStart.IsZero() {
			settleStart = time.Now()
		}
		return time.Since(settleStart) > 500*time.Millisecond
	}
	fling := func(u *ui, frame int64) bool {
		v := u.chatView
		if pStart.IsZero() {
			pStart, pCPU, pFrame, dir, still = time.Now(), cpuTime(), frame, -1, 0
		}
		if r := rssBytes(); r > rssPeak {
			rssPeak = r
		}
		rows.poll(v)
		old := v.adj.Value()
		if dir < 0 {
			v.adj.SetValue(max(old-m4BenchStep, 0))
		} else {
			v.adj.SetValue(min(old+m4BenchStep, v.adj.Upper()-v.adj.PageSize()))
		}
		if v.adj.Value() == old {
			still++
		} else {
			still = 0
		}
		// An end is reached when the view stops moving for 30 frames (at
		// the top, older pages had their chance to load).
		if still < 30 {
			return false
		}
		if dir < 0 {
			dir, still = 1, 0
			return false
		}
		passes = append(passes, pass{cpu: cpuTime() - pCPU, frames: frame - pFrame, dur: time.Since(pStart)})
		pStart = time.Time{}
		n++
		return true
	}
	steps := []benchStep{
		{"first page decoded", func(u *ui, _ int64) bool {
			if !settled(u) {
				return false
			}
			rss0 = rssBytes()
			return true
		}},
	}
	for range m4BenchPasses {
		steps = append(steps, benchStep{"fling top and back", fling})
	}
	steps = append(steps, benchStep{"settled after scrolling", func(u *ui, _ int64) bool {
		if !settled(u) {
			return false
		}
		rss1 = rssBytes()
		l := mediaLoaderFor(u.c.host())
		cacheLen, cacheCost = l.cache.Len(), l.cache.Cost()
		runtime.GC()
		return true
	}})
	gcRounds := 0
	steps = append(steps, benchStep{"dropped textures released", func(u *ui, _ int64) bool {
		// gotk4 v0.4.1 drops a collected wrapper's toggle reference from
		// the main loop, and the texture's finalization then unregisters
		// its Go buffer: collect over several frames.
		runtime.GC()
		if gcRounds++; gcRounds < 10 {
			return false
		}
		debug.FreeOSMemory()
		rss1GC = rssBytes()
		rowsTorn = rows.torn(u.chatView)
		runtime.ReadMemStats(&ms)
		if p := os.Getenv("W4L_M4_BENCH_HEAP"); p != "" {
			if f, err := os.Create(p); err == nil {
				pprof.WriteHeapProfile(f)
				f.Close()
			}
		}
		return true
	}})
	runBench(t, bb, fake.M4GroupID, steps)

	t.Logf("renderer %s, %d images", os.Getenv(benchRendererEnv), m4BenchImages)
	for i, p := range passes {
		ft := time.Duration(0)
		if p.frames > 0 {
			ft = p.dur / time.Duration(p.frames)
		}
		cpf := time.Duration(0)
		if p.frames > 0 {
			cpf = p.cpu / time.Duration(p.frames)
		}
		t.Logf("pass %d: %v CPU over %v, %d frames, %v per frame, %v CPU per frame", i+1, p.cpu.Round(time.Millisecond), p.dur.Round(time.Millisecond), p.frames, ft.Round(10*time.Microsecond), cpf.Round(10*time.Microsecond))
	}
	t.Logf("RSS: %s after the first page, peak %s while scrolling, %s after (%s after GC + FreeOSMemory)", mib(rss0), mib(rssPeak), mib(rss1), mib(rss1GC))
	t.Logf("Go heap after GC: %s in use, %s from the OS", mib(int64(ms.HeapInuse)), mib(int64(ms.Sys)))
	t.Logf("texture cache after scrolling: %d entries, %s (caps %d / %s)", cacheLen, mib(cacheCost), textureCacheEntries, mib(textureCacheBytes))
	t.Logf("timeline rows: %v, %d torn down", rows, rowsTorn)
	if f := int(rows.finalized.Load()); f < rowsTorn-2 {
		t.Errorf("torn-down rows leak: %d/%d freed", f, rowsTorn)
	}
	if cacheLen > textureCacheEntries || cacheCost > textureCacheBytes {
		t.Errorf("texture cache over its caps")
	}
	if growth := rss1GC - rss0; growth > textureCacheBytes+decodeBudgetBytes/4+60<<20 {
		t.Errorf("RSS grew %s: more than the texture cache + 60 MB", mib(growth))
	}
}

// TestM4TextureRelease checks that a dropped GdkMemoryTexture made from
// Go pixels (the loader's wrapTextures) gives its pixels back. gotk4
// v0.3.1 never did (0/20: its intern never ran the box finalizer, so the
// toggle reference stayed, the texture was never finalized and
// glib.NewBytesWithGo kept the Go buffer registered; see the M4 T8
// report); v0.4.1 does. Not a bench: it always runs, as the regression
// test of that leak.
func TestM4TextureRelease(t *testing.T) {
	testUI(t)
	var freed atomic.Int32
	const n = 20
	for range n {
		img := decodedImage{W: 512, H: 512, Stride: 2048, Pix: make([]byte, 2048*512)}
		runtime.AddCleanup(&img.Pix[0], func(int) { freed.Add(1) }, 0)
		_ = wrapTextures(decodeResult{Img: img})
	}
	for i := 0; i < 40 && freed.Load() < n; i++ {
		runtime.GC()
		pumpFor(50 * time.Millisecond)
	}
	t.Logf("pixel buffers released after their textures were dropped: %d/%d", freed.Load(), n)
	if freed.Load() < n-1 {
		t.Errorf("dropped textures keep their pixels (%d/%d released)", freed.Load(), n)
	}
}
