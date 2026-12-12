package gtkui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestGalleryMonthLabel(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	now := time.Date(2026, time.March, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		t    time.Time
		now  time.Time
		want string
	}{
		{"same day", now.Add(-time.Hour), now, "This month"},
		{"first of month", time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC), now, "This month"},
		{"last month", time.Date(2026, time.February, 28, 23, 59, 59, 0, time.UTC), now, "February"},
		{"january same year", time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), now, "January"},
		{"previous year", time.Date(2025, time.December, 31, 23, 0, 0, 0, time.UTC), now, "December 2025"},
		{"far past", time.Date(1999, time.July, 4, 0, 0, 0, 0, time.UTC), now, "July 1999"},
		{"zero time", time.Time{}, now, "January 1"},
		{"future same month", now.Add(time.Hour), now, "This month"},
		{"future next year", now.AddDate(1, 0, 0), now, "This month"},
		// 2026-02-28 20:00 UTC is 1 March 01:30 in IST: the zone of now decides.
		{"local zone crosses month", time.Date(2026, time.February, 28, 20, 0, 0, 0, time.UTC), now.In(ist), "This month"},
		{"utc stays february", time.Date(2026, time.February, 28, 20, 0, 0, 0, time.UTC), now, "February"},
		// 2026-01-01 00:30 IST is still 2025 in UTC.
		{"year boundary in zone", time.Date(2026, time.January, 1, 0, 30, 0, 0, ist), time.Date(2026, time.January, 20, 0, 0, 0, 0, time.UTC), "December 2025"},
	}
	for _, c := range cases {
		if got := galleryMonthLabel(c.t, c.now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGalleryMonthName(t *testing.T) {
	for m := time.January; m <= time.December; m++ {
		if got := galleryMonthName(m); got != m.String() {
			t.Errorf("%v: %q", m, got)
		}
	}
}

func gmsg(id string, at time.Time) model.Message {
	return model.Message{ID: id, At: at, Kind: model.KindImage}
}

func TestGroupGalleryByMonth(t *testing.T) {
	now := time.Date(2026, time.March, 15, 12, 0, 0, 0, time.UTC)
	if got := groupGalleryByMonth(nil, now); len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
	msgs := []model.Message{
		gmsg("a", now.Add(-time.Hour)),
		gmsg("b", now.AddDate(0, 0, -10)),
		gmsg("c", now.AddDate(0, -1, 0)),
		gmsg("d", now.AddDate(0, -1, -2)),
		gmsg("e", now.AddDate(-1, 0, 0)),
		gmsg("f", now.AddDate(0, -1, -5)), // out of order: joins February
	}
	got := groupGalleryByMonth(msgs, now)
	var labels []string
	var ids [][]string
	for _, s := range got {
		labels = append(labels, s.Label)
		var in []string
		for _, m := range s.Items {
			in = append(in, m.ID)
		}
		ids = append(ids, in)
	}
	if !slices.Equal(labels, []string{"This month", "February", "March 2025"}) {
		t.Fatalf("labels %v", labels)
	}
	if fmt.Sprint(ids) != "[[a b] [c d f] [e]]" {
		t.Fatalf("ids %v", ids)
	}
	// 10 000 rows over 100 months.
	var many []model.Message
	for i := range 10000 {
		many = append(many, gmsg(fmt.Sprint(i), now.AddDate(0, -i/100, 0)))
	}
	big := groupGalleryByMonth(many, now)
	total := 0
	for _, s := range big {
		total += len(s.Items)
	}
	if len(big) != 100 || total != 10000 {
		t.Fatalf("big: %d sections, %d items", len(big), total)
	}
}

func urlEnt(off, n int, data string) model.Entity {
	return model.Entity{Type: textfmt.URL, Offset: off, Length: n, Data: data}
}

func TestGalleryLink(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("a", 10<<10)
	cases := []struct {
		name       string
		m          model.Message
		link, host string
	}{
		{"data", model.Message{Text: "see example.com", Entities: []model.Entity{urlEnt(4, 11, "https://example.com")}},
			"https://example.com", "example.com"},
		{"text slice", model.Message{Text: "go https://WWW.Example.org/x?q=1 now", Entities: []model.Entity{urlEnt(3, 29, "")}},
			"https://WWW.Example.org/x?q=1", "example.org"},
		{"javascript rejected, next wins", model.Message{Text: "x", Entities: []model.Entity{
			urlEnt(0, 1, "javascript:alert(1)"), urlEnt(0, 1, "file:///etc/passwd"), urlEnt(0, 1, "http://ok.example/")}},
			"http://ok.example/", "ok.example"},
		{"only rejected", model.Message{Text: "x", Entities: []model.Entity{urlEnt(0, 1, "javascript:alert(1)")}}, "", ""},
		{"IDN host", model.Message{Entities: []model.Entity{urlEnt(0, 0, "https://bücher.example/katalog")}},
			// The launcher gets the escaped URI; the row shows the Unicode host.
			"https://b%C3%BCcher.example/katalog", "bücher.example"},
		{"punycode host", model.Message{Entities: []model.Entity{urlEnt(0, 0, "https://xn--bcher-kva.example/")}},
			"https://xn--bcher-kva.example/", "xn--bcher-kva.example"},
		{"non-URL entity ignored", model.Message{Text: "*b*", Entities: []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 1}}}, "", ""},
		{"bad offsets", model.Message{Text: "abc", Entities: []model.Entity{urlEnt(2, 10, ""), urlEnt(-1, 2, "")}}, "", ""},
		{"preview fallback", model.Message{LinkPreview: &model.LinkPreview{URL: "https://p.example/a"}}, "https://p.example/a", "p.example"},
		{"bad preview", model.Message{LinkPreview: &model.LinkPreview{URL: "ftp://p.example/a"}}, "", ""},
		{"no url", model.Message{Text: "hello"}, "", ""},
		{"too long", model.Message{Entities: []model.Entity{urlEnt(0, 0, long+strings.Repeat("b", 8192))}}, "", ""},
		{"user info rejected", model.Message{Entities: []model.Entity{urlEnt(0, 0, "https://u:p@evil.example/")}}, "", ""},
	}
	for _, c := range cases {
		link, host, ok := galleryLink(c.m)
		if link != c.link || host != c.host || ok != (c.link != "") {
			t.Errorf("%s: %q %q %v, want %q %q", c.name, link, host, ok, c.link, c.host)
		}
	}
}

func TestGalleryLinkTitle(t *testing.T) {
	if got := galleryLinkTitle(model.Message{}, "https://a.example"); got != "https://a.example" {
		t.Errorf("no preview: %q", got)
	}
	m := model.Message{LinkPreview: &model.LinkPreview{Title: "  Recycling \xff "}}
	if got := galleryLinkTitle(m, "x"); got != "Recycling �" {
		t.Errorf("preview: %q", got)
	}
	m.LinkPreview.Title = "   "
	if got := galleryLinkTitle(m, "x"); got != "x" {
		t.Errorf("blank title: %q", got)
	}
}

func TestGalleryDocSubtitle(t *testing.T) {
	at := time.Date(2026, time.January, 2, 12, 0, 0, 0, time.Local)
	cases := []struct {
		name string
		m    model.Message
		want string
	}{
		{"full", model.Message{At: at, FileName: "a.pdf", Media: &model.Media{Size: 1258291}}, "PDF · 1.2 MB · 2 Jan 2026"},
		{"media name wins", model.Message{At: at, FileName: "a.pdf", Media: &model.Media{FileName: "b.docx", Size: 1024}}, "DOCX · 1 KB · 2 Jan 2026"},
		{"no size", model.Message{At: at, FileName: "notes.txt", Media: &model.Media{}}, "TXT · 2 Jan 2026"},
		{"no media", model.Message{At: at, FileName: "notes.txt"}, "TXT · 2 Jan 2026"},
		{"no ext", model.Message{At: at, FileName: "README", Media: &model.Media{Size: 10}}, "10 B · 2 Jan 2026"},
		{"long ext", model.Message{At: at, FileName: "x.markdown"}, "2 Jan 2026"},
		{"no date", model.Message{FileName: "x.zip"}, "ZIP"},
		{"nothing", model.Message{}, ""},
		{"multibyte ext", model.Message{FileName: "x.ödt"}, "ÖDT"},
	}
	for _, c := range cases {
		if got := galleryDocSubtitle(c.m); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := galleryDocName(model.Message{FileName: "  "}); got != "Document" {
		t.Errorf("blank name: %q", got)
	}
	if got := galleryDocName(model.Message{FileName: "r\xffport.pdf"}); got != "r�port.pdf" {
		t.Errorf("invalid utf8: %q", got)
	}
	if got := galleryDocExt("a. b"); got != "" {
		t.Errorf("space ext: %q", got)
	}
}

func TestGalleryFileSizeAndDuration(t *testing.T) {
	sizes := map[int64]string{-5: "0 B", 0: "0 B", 1023: "1023 B", 1024: "1 KB", 1536: "1.5 KB",
		1258291: "1.2 MB", 2 << 30: "2 GB", 5 << 40: "5 TB", 5 << 50: "5120 TB"}
	for n, want := range sizes {
		if got := galleryFileSize(n); got != want {
			t.Errorf("size %d: %q, want %q", n, got, want)
		}
	}
	durs := map[time.Duration]string{-time.Second: "", 0: "", 7 * time.Second: "0:07", 192 * time.Second: "3:12",
		3723 * time.Second: "1:02:03", 1400 * time.Millisecond: "0:01"}
	for d, want := range durs {
		if got := galleryDuration(d); got != want {
			t.Errorf("duration %v: %q, want %q", d, got, want)
		}
	}
}

func TestInGalleryKind(t *testing.T) {
	link := model.Message{Text: "https://a.example", Entities: []model.Entity{urlEnt(0, 17, "")}}
	cases := []struct {
		m                   model.Message
		media, docs, linkOK bool
	}{
		{model.Message{Kind: model.KindImage}, true, false, false},
		{model.Message{Kind: model.KindVideo}, true, false, false},
		{model.Message{Kind: model.KindDocument}, false, true, false},
		{model.Message{Kind: model.KindAudio}, false, false, false},
		{link, false, false, true},
		{model.Message{Kind: model.KindImage, Deleted: true}, false, false, false},
	}
	for i, c := range cases {
		if inGalleryKind(c.m, model.GalleryMedia) != c.media || inGalleryKind(c.m, model.GalleryDocs) != c.docs ||
			inGalleryKind(c.m, model.GalleryLinks) != c.linkOK {
			t.Errorf("case %d mismatch", i)
		}
	}
	if inGalleryKind(model.Message{Kind: model.KindImage}, model.GalleryKind(99)) {
		t.Error("unknown kind")
	}
}

func page(from, n int) []model.Message {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var out []model.Message
	for i := from; i < from+n; i++ {
		out = append(out, model.Message{ID: fmt.Sprintf("m%05d", i), At: base.Add(-time.Duration(i) * time.Minute)})
	}
	return out
}

func TestGalleryPager(t *testing.T) {
	var p galleryPager
	before, gen, ok := p.next()
	if !ok || before != nil || gen != 1 {
		t.Fatalf("first next: %v %d %v", before, gen, ok)
	}
	if _, _, ok := p.next(); ok {
		t.Fatal("next while loading")
	}
	added := p.loaded(gen, page(0, 3), 3)
	if len(added) != 3 || p.done {
		t.Fatalf("added %d done %v", len(added), p.done)
	}
	before, gen, ok = p.next()
	if !ok || before == nil || before.ID != "m00002" {
		t.Fatalf("cursor %+v", before)
	}
	// Duplicates are dropped; a short page ends paging.
	added = p.loaded(gen, append(page(2, 1), page(3, 1)...), 3)
	if len(added) != 1 || added[0].ID != "m00003" || !p.done || len(p.items) != 4 {
		t.Fatalf("dedupe: %v done %v items %d", added, p.done, len(p.items))
	}
	if _, _, ok := p.next(); ok {
		t.Fatal("next after done")
	}
	// Paging to done over 10 000 rows in pages of galleryPageSize.
	var q galleryPager
	all := page(0, 10000)
	for {
		before, gen, ok := q.next()
		if !ok {
			break
		}
		start := 0
		if before != nil {
			start = slices.IndexFunc(all, func(m model.Message) bool { return m.ID == before.ID }) + 1
		}
		q.loaded(gen, all[start:min(start+galleryPageSize, len(all))], galleryPageSize)
	}
	if len(q.items) != 10000 || !q.done {
		t.Fatalf("paged %d done %v", len(q.items), q.done)
	}
	// A full page of duplicates ends paging (no endless loop).
	var d galleryPager
	_, g, _ := d.next()
	d.loaded(g, page(0, 2), 2)
	_, g, _ = d.next()
	if added := d.loaded(g, page(0, 2), 2); len(added) != 0 || !d.done {
		t.Fatalf("dup page: %v %v", added, d.done)
	}
	// Empty IDs are skipped.
	var e galleryPager
	_, g, _ = e.next()
	if added := e.loaded(g, []model.Message{{}}, 5); len(added) != 0 || !e.done {
		t.Fatalf("empty id: %v", added)
	}
}

func TestGalleryPagerStaleGen(t *testing.T) {
	var p galleryPager
	_, gen, _ := p.next()
	p.reset() // a tab switch / reload while the request is in flight
	if added := p.loaded(gen, page(0, 3), 3); added != nil || len(p.items) != 0 {
		t.Fatalf("stale page applied: %v", added)
	}
	_, gen2, ok := p.next()
	if !ok || gen2 == gen {
		t.Fatalf("next after reset: %d %v", gen2, ok)
	}
	p.failed(gen) // stale failure does not end the new request
	if !p.loading {
		t.Fatal("stale failure applied")
	}
	if p.loaded(gen2+1, page(0, 1), 1) != nil {
		t.Fatal("future gen applied")
	}
	if added := p.loaded(gen2, page(0, 2), 3); len(added) != 2 {
		t.Fatalf("current gen: %v", added)
	}
	// A second delivery of the same gen is ignored.
	if p.loaded(gen2, page(5, 2), 3) != nil {
		t.Fatal("double delivery applied")
	}
}

func TestGalleryPagerFailureRetryRemoveReset(t *testing.T) {
	var p galleryPager
	_, gen, _ := p.next()
	p.failed(gen)
	if p.loading || p.done {
		t.Fatal("failure state")
	}
	before, gen, ok := p.next()
	if !ok || before != nil {
		t.Fatal("retry")
	}
	p.loaded(gen, page(0, 5), 10)
	if p.remove([]string{"nope"}) {
		t.Fatal("removed unknown")
	}
	if !p.remove([]string{"m00001", "m00003", "m00001"}) {
		t.Fatal("remove")
	}
	var ids []string
	for _, m := range p.items {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"m00000", "m00002", "m00004"}) {
		t.Fatalf("after remove %v", ids)
	}
	if p.remove(nil) {
		t.Fatal("remove nil")
	}
	newer := model.Message{ID: "new"}
	if !p.prepend(newer) || p.items[0].ID != "new" || p.prepend(newer) || p.prepend(model.Message{}) {
		t.Fatal("prepend")
	}
	p.reset()
	if len(p.items) != 0 || p.done || p.loading || p.started || p.prepend(newer) {
		t.Fatal("reset")
	}
	var empty galleryPager
	if empty.remove([]string{"x"}) {
		t.Fatal("remove on empty pager")
	}
}

func TestThumbQueue(t *testing.T) {
	// post runs the main-thread half on a single goroutine, like GTK.
	mainQ := make(chan func(), 1024)
	post := func(f func()) { mainQ <- f }
	q := newThumbQueue(context.Background(), post, maxThumbWorkers)
	var active, peak atomic.Int32
	release := make(chan struct{})
	var applied []int
	for i := range 20 {
		q.add(thumbJob{
			work: func(ctx context.Context) any {
				n := active.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				<-release
				active.Add(-1)
				return i
			},
			apply: func(v any) { applied = append(applied, v.(int)) },
		})
	}
	if q.running != maxThumbWorkers || len(q.pending) != 16 {
		t.Fatalf("running %d pending %d", q.running, len(q.pending))
	}
	close(release)
	for len(applied) < 20 {
		(<-mainQ)()
	}
	if peak.Load() > maxThumbWorkers || q.peak != maxThumbWorkers {
		t.Fatalf("peak %d / %d", peak.Load(), q.peak)
	}
	slices.Sort(applied)
	if len(applied) != 20 || applied[0] != 0 || applied[19] != 19 {
		t.Fatalf("applied %v", applied)
	}
	// A panicking apply does not stop the queue.
	q.add(thumbJob{work: func(context.Context) any { return nil }, apply: func(any) { panic("boom") }})
	ok := false
	q.add(thumbJob{work: func(context.Context) any { return nil }, apply: func(any) { ok = true }})
	(<-mainQ)()
	(<-mainQ)()
	if !ok || q.running != 0 {
		t.Fatalf("after panic ok=%v running=%d", ok, q.running)
	}
}

func TestThumbQueueClose(t *testing.T) {
	mainQ := make(chan func(), 64)
	q := newThumbQueue(context.Background(), func(f func()) { mainQ <- f }, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	var cancelled atomic.Int32
	applied := 0
	for range 5 {
		q.add(thumbJob{
			work: func(ctx context.Context) any {
				defer wg.Done()
				<-ctx.Done()
				cancelled.Add(1)
				return nil
			},
			apply: func(any) { applied++ },
		})
	}
	q.close()
	wg.Wait()
	(<-mainQ)()
	(<-mainQ)()
	if cancelled.Load() != 2 || applied != 0 || len(q.pending) != 0 {
		t.Fatalf("cancelled %d applied %d pending %d", cancelled.Load(), applied, len(q.pending))
	}
	q.add(thumbJob{work: func(context.Context) any { return nil }})
	q.close()
	if len(q.pending) != 0 || q.running != 0 {
		t.Fatal("add after close")
	}
	// nil queue, nil post and nil work are no-ops.
	var nq *thumbQueue
	nq.add(thumbJob{})
	nq.close()
	np := newThumbQueue(context.Background(), nil, 0)
	np.add(thumbJob{work: func(context.Context) any { return nil }})
	if np.max != 1 || len(np.pending) != 0 {
		t.Fatal("nil post")
	}
	np.add(thumbJob{})
}

// writeGalleryPNG writes a w×h PNG into dir and returns its path.
func writeGalleryPNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// thumbOnly is a MediaService whose MediaThumbnail returns path (or err).
type thumbOnly struct {
	model.MediaService
	path  string
	err   error
	calls int
}

func (s *thumbOnly) MediaThumbnail(context.Context, string, string) (string, error) {
	s.calls++
	return s.path, s.err
}

func TestLoadGalleryThumb(t *testing.T) {
	dir := t.TempDir()
	big := writeGalleryPNG(t, dir, "big.png", 640, 480)
	small := writeGalleryPNG(t, dir, "small.png", 40, 30)
	ctx := context.Background()
	img := model.Message{ID: "i", Kind: model.KindImage}

	// ThumbPath decodes, centre-cropped and scaled to side.
	m := img
	m.Media = &model.Media{ThumbPath: big}
	got, err := loadGalleryThumb(ctx, nil, "c", m, 100)
	if err != nil || got.Bounds().Dx() != 100 || got.Bounds().Dy() != 100 {
		t.Fatalf("thumb path: %v %v", err, got)
	}
	// Smaller than side: not upscaled.
	m.Media = &model.Media{ThumbPath: small}
	if got, err = loadGalleryThumb(ctx, nil, "c", m, 100); err != nil || got.Bounds().Dx() != 30 {
		t.Fatalf("small: %v %v", err, got)
	}
	// side 0 keeps the crop.
	if got, err = loadGalleryThumb(ctx, nil, "c", m, 0); err != nil || got.Bounds().Dx() != 30 {
		t.Fatalf("side 0: %v", err)
	}
	// Missing ThumbPath file falls back to MediaThumbnail.
	ms := &thumbOnly{path: big}
	m.Media = &model.Media{ThumbPath: filepath.Join(dir, "missing.png")}
	if got, err = loadGalleryThumb(ctx, ms, "c", m, 50); err != nil || got.Bounds().Dx() != 50 || ms.calls != 1 {
		t.Fatalf("fallback: %v calls %d", err, ms.calls)
	}
	// No ThumbPath: MediaThumbnail.
	m.Media = &model.Media{}
	if _, err = loadGalleryThumb(ctx, ms, "c", m, 50); err != nil {
		t.Fatalf("service: %v", err)
	}
	// Service says none, or the same broken path, or fails.
	for _, s := range []*thumbOnly{{path: ""}, {path: m.Media.ThumbPath}, {err: errors.New("boom")}} {
		if _, err = loadGalleryThumb(ctx, s, "c", m, 50); err == nil {
			t.Fatalf("service %+v: no error", s)
		}
	}
	broken := &thumbOnly{path: filepath.Join(dir, "missing.png")}
	m.Media = &model.Media{ThumbPath: broken.path}
	if _, err = loadGalleryThumb(ctx, broken, "c", m, 50); !errors.Is(err, errNoThumb) {
		t.Fatalf("same broken path: %v", err)
	}
	// Without a service, or without media: no thumbnail.
	m.Media = &model.Media{}
	if _, err = loadGalleryThumb(ctx, nil, "c", m, 50); !errors.Is(err, errNoThumb) {
		t.Fatalf("no service: %v", err)
	}
	if _, err = loadGalleryThumb(ctx, ms, "c", model.Message{ID: "t"}, 50); !errors.Is(err, errNoThumb) {
		t.Fatalf("no media: %v", err)
	}
	// Link preview thumbnail.
	link := model.Message{ID: "l", LinkPreview: &model.LinkPreview{ThumbPath: small}}
	if _, err = loadGalleryThumb(ctx, nil, "c", link, 48); err != nil {
		t.Fatalf("link preview: %v", err)
	}
	// A file that is not an image, a directory, a cancelled context.
	txt := filepath.Join(dir, "x.txt")
	os.WriteFile(txt, []byte("hello"), 0o600)
	for _, p := range []string{txt, dir} {
		if _, err = galleryDecodeThumb(p, 10); err == nil {
			t.Fatalf("%s decoded", p)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = loadGalleryThumb(cctx, ms, "c", m, 50); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestGalleryTileTooltip(t *testing.T) {
	cases := map[string]model.Message{
		"Photo":   {Kind: model.KindImage},
		"Video":   {Kind: model.KindVideo, Media: &model.Media{}},
		"GIF":     {Kind: model.KindVideo, Media: &model.Media{GIF: true}},
		"Party �": {Kind: model.KindImage, Text: "Party \xff"},
	}
	for want, m := range cases {
		if got := galleryTileTooltip(m); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
