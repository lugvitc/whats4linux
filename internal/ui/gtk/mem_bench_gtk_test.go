// Memory bench (offline, fake backend): a group of memBenchImages large
// camera photos (generated 12 MP JPEGs, downloaded, without embedded
// previews, like history-synced media of a real account), driven through
// the stages a user goes through: open the chat, scroll the timeline to
// the top and back, open the media gallery and scroll it, open the viewer
// and page through photos, close it. Each stage logs RSS, its peak, and
// the Go heap; W4L_MEM_BENCH_OUT=dir writes heap profiles there
// (<stage>.pprof; inspect with go tool pprof -sample_index=inuse_space or
// alloc_space). Skipped unless W4L_MEM_BENCH is set:
//
//	W4L_MEM_BENCH=1 go test ./internal/ui/gtk/ -run TestMemProfile -v -timeout 30m
//
// The photos are generated once into W4L_MEM_BENCH_DIR (default: a
// directory under os.TempDir()) and reused.
//
// A second table shows the C side: the resident [heap] (brk), anonymous
// and file mappings (/proc/self/smaps) and glibc's mallinfo2 (in use vs
// free). The test's GTK thread is not the process's first thread, so glibc
// serves it from an mmapped arena ("anon") where the app uses the brk
// heap; MALLOC_ARENA_MAX=1 makes the bench allocate like the app.
// W4L_MEM_BENCH_TRIM=1 also runs a malloc_trim(0) at the end of each stage
// and logs what it gave back.

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/memtrim"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	memBenchChats     = 300 // extra direct chats, each with a 640×640 avatar
	memBenchImages    = 200
	memBenchViewerN   = 30  // photos paged through in the viewer
	memBenchScrollPx  = 600 // per 50 ms poll
	memBenchStillPoll = 20  // polls without movement that end a scroll
	// memBenchQuiet is the idle time of the last stage (debounced work,
	// GObject releases queued by finalizers, a scheduled malloc trim).
	memBenchQuiet = 5 * time.Second
	// memBenchSwitchQuiet is the idle time after switching chats: the
	// freed rows are released over the GC cycles that follow, and the
	// heap trim waits until they (and the GC cycles) go quiet.
	memBenchSwitchQuiet = 15 * time.Second
)

// memBenchSizes are the photo sizes, cycled (12 MP landscape/portrait, a
// 16:9 12 MP and an 8 MP).
var memBenchSizes = [][2]int{{4000, 3000}, {3000, 4000}, {4624, 2600}, {3264, 2448}}

// memBenchPhotos returns the paths of n generated photos, creating the
// missing ones (in parallel).
func memBenchPhotos(t *testing.T, n int) []string {
	t.Helper()
	dir := os.Getenv("W4L_MEM_BENCH_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "w4l-mem-bench-v1")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := make([]string, n)
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(runtime.NumCPU()/2, 1))
	var mu sync.Mutex
	var firstErr error
	for i := range n {
		paths[i] = filepath.Join(dir, fmt.Sprintf("photo-%03d.jpg", i))
		if fi, err := os.Stat(paths[i]); err == nil && fi.Size() > 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			sz := memBenchSizes[i%len(memBenchSizes)]
			if err := writePhotoJPEG(paths[i], sz[0], sz[1], uint32(i)); err != nil {
				mu.Lock()
				firstErr = err
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	return paths
}

// writePhotoJPEG writes a w×h camera-like picture (smooth colour fields
// plus sensor noise, so it compresses like a photo: a few MB at q85).
func writePhotoJPEG(path string, w, h int, seed uint32) error {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	x := seed*2654435761 + 1
	for y := range h {
		row := img.Pix[y*img.Stride:]
		for i := range w {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			n := int(x&31) - 16
			r := (i*255/w+int(seed)*13)&255 + n
			g := (y*255/h+int(seed)*29)&255 + n
			b := ((i+y)*255/(w+h)+int(seed)*7)&255 + n
			o := i * 4
			row[o], row[o+1], row[o+2], row[o+3] = clamp8(r), clamp8(g), clamp8(b), 255
		}
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 85}); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func clamp8(v int) uint8 { return uint8(max(0, min(v, 255))) }

// memBenchBackend is the fake m4 scenario whose group holds the photos
// (Ready, no embedded preview) and pages them in its media gallery.
type memBenchBackend struct {
	*fake.Backend
	msgs    []model.Message // oldest first
	media   map[string]model.Media
	chats   []model.Chat      // extra chats (older than the fixtures)
	avatars map[string]string // their avatar files
}

// memBenchAvatars writes n distinct 640×640 JPEG avatars (WhatsApp's
// size) into dir.
func memBenchAvatars(t *testing.T, dir string, n int) []string {
	t.Helper()
	paths := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		paths[i] = filepath.Join(dir, fmt.Sprintf("avatar-%03d.jpg", i))
		if fi, err := os.Stat(paths[i]); err == nil && fi.Size() > 0 {
			continue
		}
		wg.Go(func() {
			if err := writePhotoJPEG(paths[i], 640, 640, uint32(1000+i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	return paths
}

func (b *memBenchBackend) ListChats(ctx context.Context) ([]model.Chat, error) {
	chats, err := b.Backend.ListChats(ctx)
	if err != nil {
		return nil, err
	}
	return append(chats, b.chats...), nil
}

func (b *memBenchBackend) AvatarPath(ctx context.Context, jid string) (string, error) {
	if p, ok := b.avatars[jid]; ok {
		return p, ctx.Err()
	}
	return b.Backend.AvatarPath(ctx, jid)
}

func newMemBenchBackend(t *testing.T, paths []string) *memBenchBackend {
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
	start := time.Now().Add(-time.Duration(len(paths)+1) * time.Minute)
	b := &memBenchBackend{Backend: fb, media: map[string]model.Media{}, avatars: map[string]string{}}
	for i, p := range memBenchAvatars(t, filepath.Dir(paths[0]), memBenchChats) {
		id := fmt.Sprintf("9100%06d@s.whatsapp.net", i)
		b.chats = append(b.chats, model.Chat{ID: id, Name: fmt.Sprintf("Contact %03d", i), Kind: model.ChatDirect,
			LastMessage: "hello", LastKind: model.KindText, LastAt: start.Add(-time.Duration(i+1) * time.Hour)})
		b.avatars[id] = p
	}
	for i, p := range paths {
		sz := memBenchSizes[i%len(memBenchSizes)]
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		md := model.Media{Mime: "image/jpeg", Width: sz[0], Height: sz[1], Size: fi.Size(), State: model.MediaReady, LocalPath: p}
		m := tmpl[0]
		m.ID = fmt.Sprintf("photo-%03d", i)
		m.ChatID, m.Kind, m.Text, m.Entities = fake.M4GroupID, model.KindImage, "", nil
		m.At, m.Seq = start.Add(time.Duration(i)*time.Minute), int64(i+1)
		m.Reactions, m.Quote = nil, nil
		mdc := md
		m.Media = &mdc
		b.msgs = append(b.msgs, m)
		b.media[m.ID] = md
	}
	return b
}

func (b *memBenchBackend) FetchMessages(ctx context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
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
	return slices.Clone(b.msgs[start:end]), nil
}

func (b *memBenchBackend) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error) {
	if md, ok := b.media[messageID]; ok && chatID == fake.M4GroupID {
		return md, ctx.Err()
	}
	return b.Backend.FetchMedia(ctx, chatID, messageID)
}

func (b *memBenchBackend) MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error) {
	if _, ok := b.media[messageID]; ok && chatID == fake.M4GroupID {
		return "", ctx.Err() // history media: no embedded preview
	}
	return b.Backend.MediaThumbnail(ctx, chatID, messageID)
}

func (b *memBenchBackend) ChatGallery(ctx context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	if chatID != fake.M4GroupID {
		return b.Backend.ChatGallery(ctx, chatID, kind, limit, before)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind != model.GalleryMedia {
		return []model.Message{}, nil
	}
	out := []model.Message{}
	for i := len(b.msgs) - 1; i >= 0 && len(out) < min(max(limit, 1), 200); i-- {
		if before == nil || model.CursorOf(b.msgs[i]).Before(*before) {
			out = append(out, b.msgs[i])
		}
	}
	return out, nil
}

// memSnap is one memory reading.
type memSnap struct {
	rss, hwm                        int64 // VmRSS, VmHWM (peak since the last reset)
	heapInuse, heapAlloc, heapResid int64 // Go heap: in-use spans, live+unswept objects, resident (Sys-Released)
	nextGC, totalAlloc              int64
	maps                            memtrim.Smaps      // resident by mapping kind
	malloc                          memtrim.MallocInfo // glibc mallinfo2 (zero off glibc)
}

// procStatus reads a kB field of /proc/self/status.
func procStatus(field string) int64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, field+":"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			return kb << 10
		}
	}
	return 0
}

// resetPeakRSS resets VmHWM to the current RSS (Linux ≥ 4.0).
func resetPeakRSS() { _ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0) }

func readMem() memSnap {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	maps, _ := memtrim.ReadSmaps()
	mi, _ := memtrim.Stats()
	return memSnap{
		rss: procStatus("VmRSS"), hwm: procStatus("VmHWM"),
		heapInuse: int64(ms.HeapInuse), heapAlloc: int64(ms.HeapAlloc), heapResid: int64(ms.HeapSys - ms.HeapReleased),
		nextGC: int64(ms.NextGC), totalAlloc: int64(ms.TotalAlloc),
		maps: maps, malloc: mi,
	}
}

// memStage is the result of one stage.
type memStage struct {
	name             string
	end, gc          memSnap // at the end of the stage, then after a GC
	peakHeapInuse    int64
	allocated        int64 // bytes allocated during the stage
	texCache, lbHeld int64 // texture cache cost; the viewer's own cache
	// Bubble parts: bound, of which mapped; pixel bytes shown by unmapped
	// (off-screen but still bound) parts.
	parts, mapped int
	offscreen     int64
	// W4L_MEM_BENCH_TRIM=1: a malloc_trim(0) after the GC reading, its
	// duration and the reading after it.
	trimmed  memSnap
	trimTook time.Duration
	trims    int // heap trims run (heaptrim.go) by the end of the stage
}

// partPixels counts the bound media parts and the pixels the unmapped
// ones still show.
func partPixels(h *Host) (bound, mapped int, offscreen int64) {
	for p := range hostExt(h, "m4.media.parts", func() mediaParts { return mediaParts{} }) {
		bound++
		if p.root.Mapped() {
			mapped++
		} else if p.shown != nil {
			offscreen += p.shown.Cost
		}
	}
	return bound, mapped, offscreen
}

// TestMemProfile runs the memory bench (see the file comment).
func TestMemProfile(t *testing.T) {
	if os.Getenv("W4L_MEM_BENCH") == "" {
		t.Skip("W4L_MEM_BENCH not set")
	}
	if _, ok := os.LookupEnv(benchRendererEnv); !ok {
		t.Setenv(benchRendererEnv, "cairo")
	}
	out := os.Getenv("W4L_MEM_BENCH_OUT")
	if out != "" {
		if err := os.MkdirAll(out, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	benchTrim := os.Getenv("W4L_MEM_BENCH_TRIM") == "1"
	paths := memBenchPhotos(t, memBenchImages)
	b := newMemBenchBackend(t, paths)
	runtime.GC()

	var stages []memStage
	var cur memStage
	var stageAlloc0 int64
	begin := func(name string) {
		runtime.GC()
		resetPeakRSS()
		s := readMem()
		cur = memStage{name: name, peakHeapInuse: s.heapInuse}
		stageAlloc0 = s.totalAlloc
	}
	sample := func() {
		s := readMem()
		cur.peakHeapInuse = max(cur.peakHeapInuse, s.heapInuse)
	}
	finish := func(u *ui) {
		h := u.c.host()
		cur.end = readMem()
		cur.trims = heapTrimmer.Load().Runs()
		cur.allocated = cur.end.totalAlloc - stageAlloc0
		cur.texCache = mediaLoaderFor(h).cache.Cost()
		cur.parts, cur.mapped, cur.offscreen = partPixels(h)
		if lb := lightboxSlotOf(h).cur; lb != nil && lb.loader != nil {
			cur.lbHeld = lb.loader.cache.Cost()
		}
		runtime.GC()
		runtime.GC()
		cur.gc = readMem()
		if benchTrim {
			t0 := time.Now()
			memtrim.Trim()
			cur.trimTook = time.Since(t0)
			cur.trimmed = readMem()
		}
		if out != "" {
			if f, err := os.Create(filepath.Join(out, cur.name+".pprof")); err == nil {
				_ = pprof.Lookup("heap").WriteTo(f, 0)
				f.Close()
			}
		}
		stages = append(stages, cur)
	}
	settledFor := func(u *ui, since *time.Time, extra bool) bool {
		h := u.c.host()
		if !extra || !mediaLoaderFor(h).Idle() || !mediaDownloadsFor(h).Settled() || !visiblePartsSettled(h) {
			*since = time.Time{}
			return false
		}
		if since.IsZero() {
			*since = time.Now()
		}
		return time.Since(*since) > 500*time.Millisecond
	}

	var settle time.Time
	still, dir := 0, -1
	scroll := func(u *ui) bool {
		v := u.chatView
		sample()
		old := v.adj.Value()
		if dir < 0 {
			v.adj.SetValue(max(old-memBenchScrollPx, 0))
		} else {
			v.adj.SetValue(min(old+memBenchScrollPx, v.adj.Upper()-v.adj.PageSize()))
		}
		if v.adj.Value() == old {
			still++
		} else {
			still = 0
		}
		if still < memBenchStillPoll {
			return false
		}
		if dir < 0 {
			dir, still = 1, 0
			return false
		}
		return true
	}
	var quiet time.Time
	var gal *galleryPage
	var lb *lightbox
	var lbErr error
	lbOpened, lbDone, paged := false, false, 0
	newest := b.msgs[len(b.msgs)-1].ID

	stagesDef := []idleStage{
		{"open chat", func(u *ui) bool {
			if cur.name == "" {
				begin("1-open-chat")
			}
			sample()
			if !settledFor(u, &settle, true) {
				return false
			}
			finish(u)
			begin("2-chat-list")
			return true
		}, nil},
		{"scroll the chat list to the end and back", func(u *ui) bool {
			sample()
			adj := u.sidebar.view.VAdjustment()
			old := adj.Value()
			if dir < 0 {
				adj.SetValue(min(old+memBenchScrollPx, adj.Upper()-adj.PageSize()))
			} else {
				adj.SetValue(max(old-memBenchScrollPx, 0))
			}
			if adj.Value() == old {
				still++
			} else {
				still = 0
			}
			if still < memBenchStillPoll {
				return false
			}
			if dir < 0 {
				dir, still = 1, 0
				return false
			}
			dir, still = -1, 0
			return true
		}, nil},
		{"chat list settled", func(u *ui) bool {
			sample()
			if !settledFor(u, &settle, true) {
				return false
			}
			finish(u)
			begin("3-scroll-timeline")
			return true
		}, nil},
		{"scroll the timeline to the top and back", func(u *ui) bool { return scroll(u) }, nil},
		{"timeline settled", func(u *ui) bool {
			sample()
			if !settledFor(u, &settle, true) {
				return false
			}
			finish(u)
			begin("4-gallery")
			return true
		}, nil},
		{"open the media gallery", func(u *ui) bool {
			sample()
			h := u.c.host()
			chat, ok := h.OpenChat()
			if !ok {
				return false
			}
			p := hubOf(h).panel
			if p == nil {
				toggleChatInfo(h, chat)
				return false
			}
			if !p.loaded || p.loading {
				return false
			}
			s := gallerySectionOf(p)
			if s == nil {
				t.Error("no gallery section")
				return true
			}
			if s.page == nil {
				s.openPage(model.GalleryMedia)
				return false
			}
			gal = s.page
			return true
		}, nil},
		{"scroll the gallery to the end", func(u *ui) bool {
			sample()
			v := gal.views[model.GalleryMedia]
			if !v.pager.loading {
				adj := v.scroll.VAdjustment()
				adj.SetValue(min(adj.Value()+memBenchScrollPx, adj.Upper()-adj.PageSize()))
				v.maybeMore()
			}
			if !v.pager.done || v.pager.loading {
				still = 0
				return false
			}
			adj := v.scroll.VAdjustment()
			if adj.Value() < adj.Upper()-adj.PageSize()-1 {
				return false
			}
			if still++; still < memBenchStillPoll {
				return false
			}
			return gal.settled(model.GalleryMedia)
		}, nil},
		{"gallery settled", func(u *ui) bool {
			sample()
			if !settledFor(u, &settle, gal.settled(model.GalleryMedia)) {
				return false
			}
			finish(u)
			begin("5-viewer")
			return true
		}, nil},
		{"page through the viewer", func(u *ui) bool {
			sample()
			h := u.c.host()
			if !lbOpened {
				lbOpened = true
				openLightboxByID(h, fake.M4GroupID, newest, func(ok bool) {
					if !ok {
						lbErr = fmt.Errorf("viewer: %s not found", newest)
					}
					lbDone = true
				})
				return false
			}
			if lbErr != nil {
				t.Error(lbErr)
				return true
			}
			if !lbDone {
				return false
			}
			lb = lightboxSlotOf(h).cur
			if lb == nil || !lb.settled() || lb.vw == 0 {
				return false
			}
			if paged == memBenchViewerN {
				return true
			}
			paged++
			lb.step(true)
			return false
		}, nil},
		{"viewer settled", func(u *ui) bool {
			sample()
			if !lb.settled() {
				return false
			}
			finish(u)
			begin("6-viewer-closed")
			lb.close()
			return true
		}, nil},
		{"viewer closed", func(u *ui) bool {
			sample()
			if lightboxSlotOf(u.c.host()).cur != nil || !settledFor(u, &settle, true) {
				return false
			}
			finish(u)
			begin("7-settled")
			return true
		}, nil},
		{"quiet for memBenchQuiet", func(u *ui) bool {
			sample()
			if quiet.IsZero() {
				quiet = time.Now()
			}
			if time.Since(quiet) < memBenchQuiet {
				return false
			}
			finish(u)
			begin("8-other-chat")
			u.c.host().SelectChat(b.chats[0].ID) // the photo timeline is let go
			quiet = time.Time{}
			return true
		}, nil},
		{"another chat, quiet", func(u *ui) bool {
			sample()
			if !u.chatView.Loaded() || !settledFor(u, &settle, true) {
				return false
			}
			if quiet.IsZero() {
				quiet = time.Now()
			}
			if time.Since(quiet) < memBenchSwitchQuiet {
				return false
			}
			finish(u)
			return true
		}, nil},
	}
	runIdleBench(t, b, fake.M4GroupID, stagesDef)

	t.Logf("renderer %s, %d photos (%v)", os.Getenv(benchRendererEnv), memBenchImages, memBenchSizes)
	t.Logf("%-18s %9s %9s | %9s %9s %9s %9s | %9s %9s | %9s %9s %9s",
		"stage", "RSS", "peakRSS", "heapInuse", "peakInuse", "heapResid", "nextGC", "GC:inuse", "GC:RSS", "allocated", "texCache", "viewer")
	for _, s := range stages {
		t.Logf("%-18s %9s %9s | %9s %9s %9s %9s | %9s %9s | %9s %9s %9s", s.name,
			mb(s.end.rss), mb(s.end.hwm), mb(s.end.heapInuse), mb(s.peakHeapInuse), mb(s.end.heapResid), mb(s.end.nextGC),
			mb(s.gc.heapInuse), mb(s.gc.rss), mb(s.allocated), mb(s.texCache), mb(s.lbHeld))
	}
	t.Logf("C side at the end of each stage, then after a forced GC: smaps RSS of [heap], anon (Go heap included), file; mallinfo2 arena/in use/free/mmapped; (n) = heap trims run so far, the last took %v",
		time.Duration(heapTrimNanos.Load()).Round(100*time.Microsecond))
	t.Logf("%-18s %9s %9s %9s %9s | %9s %9s %9s %9s %9s", "stage", "heap", "anon", "file", "dirty",
		"arena", "inUse", "free", "mmapped", "goResid")
	for _, s := range stages {
		logC := func(name string, m memSnap) {
			t.Logf("%-18s %9s %9s %9s %9s | %9s %9s %9s %9s %9s", name,
				mb(m.maps.Heap), mb(m.maps.Anon), mb(m.maps.File), mb(m.maps.Dirty),
				mb(m.malloc.Arena), mb(m.malloc.InUse), mb(m.malloc.Free), mb(m.malloc.Mmapped), mb(m.heapResid))
		}
		logC(fmt.Sprintf("%s (%d)", s.name, s.trims), s.end)
		logC("  after GC", s.gc)
		if benchTrim {
			logC(fmt.Sprintf("  trimmed %v", s.trimTook.Round(100*time.Microsecond)), s.trimmed)
		}
	}
	for _, s := range stages {
		t.Logf("%-18s bubble parts: %d bound, %d mapped; off-screen parts hold %s of pixels", s.name, s.parts, s.mapped, mb(s.offscreen))
	}
}

func mb(n int64) string { return fmt.Sprintf("%.0fM", float64(n)/(1<<20)) }
