package gtkui

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure logic of the chat info gallery (M5 U2): month sections, link and
// document labels, the pager and the bounded thumbnail queue. No GTK.

const (
	// galleryPageSize is one ChatGallery page.
	galleryPageSize = 60
	// galleryPreviewCount is the number of thumbnails in the info page strip.
	galleryPreviewCount = 3
	// maxThumbWorkers bounds concurrent thumbnail jobs of one gallery view.
	maxThumbWorkers = 4
)

// gallerySection is one month of gallery items (newest first).
type gallerySection struct {
	Label string
	Items []model.Message
}

// galleryMonthLabel names the month of t relative to now, in now's zone:
// "This month", the month name within now's year, else "January 2025".
// Timestamps in the future (clock skew) count as this month.
func galleryMonthLabel(t, now time.Time) string {
	t = t.In(now.Location())
	ty, tm, _ := t.Date()
	ny, nm, _ := now.Date()
	switch {
	case t.After(now), ty == ny && tm == nm:
		return i18n.T("This month")
	case ty == ny:
		return galleryMonthName(tm)
	}
	return fmt.Sprintf("%s %d", galleryMonthName(tm), ty)
}

// galleryMonthName is the translated name of m (literal msgids for the
// catalog).
func galleryMonthName(m time.Month) string {
	switch m {
	case time.January:
		return i18n.T("January")
	case time.February:
		return i18n.T("February")
	case time.March:
		return i18n.T("March")
	case time.April:
		return i18n.T("April")
	case time.May:
		return i18n.T("May")
	case time.June:
		return i18n.T("June")
	case time.July:
		return i18n.T("July")
	case time.August:
		return i18n.T("August")
	case time.September:
		return i18n.T("September")
	case time.October:
		return i18n.T("October")
	case time.November:
		return i18n.T("November")
	}
	return i18n.T("December")
}

// groupGalleryByMonth splits msgs (newest→oldest) into month sections in
// first-seen order; an out-of-order message joins its month's section.
func groupGalleryByMonth(msgs []model.Message, now time.Time) []gallerySection {
	var out []gallerySection
	index := map[string]int{}
	for _, m := range msgs {
		label := galleryMonthLabel(m.At, now)
		i, ok := index[label]
		if !ok {
			i = len(out)
			index[label] = i
			out = append(out, gallerySection{Label: label})
		}
		out[i].Items = append(out[i].Items, m)
	}
	return out
}

// galleryLink returns the first openable http(s) link of m: URL entities
// (their normalized Data, else the text they cover), then the link
// preview. host is the lower-case host without "www." (IDN hosts stay as
// written).
func galleryLink(m model.Message) (link, host string, ok bool) {
	try := func(raw string) bool {
		u, good := view.OpenableLink(raw)
		if !good {
			return false
		}
		parsed, _ := url.Parse(u) // OpenableLink already parsed it
		link, host = u, strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
		return true
	}
	for _, e := range m.Entities {
		if e.Type != textfmt.URL {
			continue
		}
		raw := e.Data
		if raw == "" && e.Offset >= 0 && e.Length > 0 && e.Offset+e.Length <= len(m.Text) {
			raw = m.Text[e.Offset : e.Offset+e.Length]
		}
		if try(raw) {
			return link, host, true
		}
	}
	if m.LinkPreview != nil && try(m.LinkPreview.URL) {
		return link, host, true
	}
	return "", "", false
}

// galleryLinkTitle is the title of a link row: the preview title, else
// the link itself.
func galleryLinkTitle(m model.Message, link string) string {
	if m.LinkPreview != nil {
		if t := strings.TrimSpace(validText(m.LinkPreview.Title)); t != "" {
			return t
		}
	}
	return link
}

// galleryDocName is a document's file name ("Document" when unknown).
func galleryDocName(m model.Message) string {
	name := m.FileName
	if m.Media != nil && m.Media.FileName != "" {
		name = m.Media.FileName
	}
	if name = strings.TrimSpace(validText(name)); name != "" {
		return name
	}
	return i18n.T("Document")
}

// galleryDocExt is the upper-case extension of name (≤ 4 runes), "" when
// none.
func galleryDocExt(name string) string {
	ext := strings.TrimPrefix(path.Ext(name), ".")
	if ext == "" || utf8.RuneCountInString(ext) > 4 || strings.ContainsAny(ext, " \t") {
		return ""
	}
	return strings.ToUpper(ext)
}

// galleryDocSubtitle is "PDF · 1.2 MB · 2 Jan 2026" (local date of m);
// an unknown extension or size is left out.
func galleryDocSubtitle(m model.Message) string {
	var parts []string
	if ext := galleryDocExt(galleryDocName(m)); ext != "" {
		parts = append(parts, ext)
	}
	if m.Media != nil && m.Media.Size > 0 {
		parts = append(parts, galleryFileSize(m.Media.Size))
	}
	if !m.At.IsZero() {
		parts = append(parts, m.At.Local().Format("2 Jan 2006"))
	}
	return strings.Join(parts, " · ")
}

// galleryFileSize formats n bytes like React formatSize: "512 B", "1 KB",
// "1.5 MB", "2 GB" (one decimal, a trailing ".0" dropped).
func galleryFileSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", max(n, 0))
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n) / 1024
	u := 0
	for v >= 1024 && u < len(units)-1 {
		v /= 1024
		u++
	}
	s := strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
	return s + " " + units[u]
}

// galleryDuration formats a video length: "0:07", "3:12", "1:02:03";
// "" when unknown (≤ 0).
func galleryDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	s := int64(d.Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// inGalleryKind reports whether m belongs to tab kind (as the backend
// query selects: images and videos, documents, messages with links).
func inGalleryKind(m model.Message, kind model.GalleryKind) bool {
	if m.Deleted {
		return false
	}
	switch kind {
	case model.GalleryMedia:
		return m.Kind == model.KindImage || m.Kind == model.KindVideo
	case model.GalleryDocs:
		return m.Kind == model.KindDocument
	case model.GalleryLinks:
		_, _, ok := galleryLink(m)
		return ok
	}
	return false
}

// validText replaces invalid UTF-8 (GTK labels reject it).
func validText(s string) string { return strings.ToValidUTF8(s, "�") }

// --- pager -------------------------------------------------------------

// galleryPager tracks one tab's loaded items newest→oldest and its paging
// state. gen bumps on every request and reset, so a late result of an
// older request is ignored. Main thread only.
type galleryPager struct {
	items   []model.Message
	ids     map[string]bool
	done    bool // the oldest item is loaded
	loading bool
	started bool // a page arrived since the last reset
	gen     int
}

// next starts a request: the cursor to page before (nil = newest) and the
// request's generation; ok=false while a request is in flight or when
// everything is loaded.
func (p *galleryPager) next() (before *model.Cursor, gen int, ok bool) {
	if p.loading || p.done {
		return nil, 0, false
	}
	p.loading = true
	p.gen++
	if n := len(p.items); n > 0 {
		c := model.CursorOf(p.items[n-1])
		before = &c
	}
	return before, p.gen, true
}

// loaded applies the page of request gen and returns the items it added
// (deduplicated by ID). A short page — or one that adds nothing — ends
// paging. A stale generation is ignored (nil).
func (p *galleryPager) loaded(gen int, page []model.Message, limit int) []model.Message {
	if gen != p.gen || !p.loading {
		return nil
	}
	p.loading = false
	p.started = true
	if p.ids == nil {
		p.ids = map[string]bool{}
	}
	var added []model.Message
	for _, m := range page {
		if m.ID == "" || p.ids[m.ID] {
			continue
		}
		p.ids[m.ID] = true
		added = append(added, m)
	}
	p.items = append(p.items, added...)
	if len(page) < limit || len(added) == 0 {
		p.done = true
	}
	return added
}

// failed ends request gen without data (it can be retried with next).
func (p *galleryPager) failed(gen int) {
	if gen == p.gen {
		p.loading = false
	}
}

// remove drops the items with the given IDs; it reports whether any was
// loaded.
func (p *galleryPager) remove(ids []string) bool {
	removed := false
	for _, id := range ids {
		if p.ids[id] {
			delete(p.ids, id)
			removed = true
		}
	}
	if removed {
		p.items = slices.DeleteFunc(p.items, func(m model.Message) bool { return !p.ids[m.ID] })
	}
	return removed
}

// prepend adds a newer message at the top (a live EventNewMessage); false
// when nothing was loaded yet (the first page will include it) or it is
// already present.
func (p *galleryPager) prepend(m model.Message) bool {
	if !p.started || m.ID == "" || p.ids[m.ID] {
		return false
	}
	p.ids[m.ID] = true
	p.items = slices.Insert(p.items, 0, m)
	return true
}

// reset forgets every item; a request in flight becomes stale.
func (p *galleryPager) reset() {
	p.items, p.ids = nil, nil
	p.done, p.loading, p.started = false, false, false
	p.gen++
}

// --- thumbnail queue ---------------------------------------------------

// thumbJob is one thumbnail load: work runs on a worker goroutine with
// the queue's context, apply on the main thread with its result (skipped
// after close).
type thumbJob struct {
	work  func(ctx context.Context) any
	apply func(v any)
}

// thumbQueue runs thumbnail jobs, at most max at a time, newest request
// first served in FIFO order. post runs a function on the main thread.
// Every method is main-thread only; close cancels running work and drops
// pending jobs.
type thumbQueue struct {
	ctx     context.Context
	cancel  context.CancelFunc
	post    func(func())
	max     int
	running int
	peak    int // highest concurrency seen (tests)
	pending []thumbJob
	closed  bool
}

func newThumbQueue(parent context.Context, post func(func()), workers int) *thumbQueue {
	ctx, cancel := context.WithCancel(parent)
	return &thumbQueue{ctx: ctx, cancel: cancel, post: post, max: max(workers, 1)}
}

// add queues a job (dropped after close or without post).
func (q *thumbQueue) add(j thumbJob) {
	if q == nil || q.closed || q.post == nil || j.work == nil {
		return
	}
	q.pending = append(q.pending, j)
	q.pump()
}

func (q *thumbQueue) pump() {
	for !q.closed && q.running < q.max && len(q.pending) > 0 {
		j := q.pending[0]
		q.pending = q.pending[1:]
		q.running++
		q.peak = max(q.peak, q.running)
		ctx, post := q.ctx, q.post
		go func() {
			v := j.work(ctx)
			post(func() { q.finish(j, v) })
		}()
	}
}

func (q *thumbQueue) finish(j thumbJob, v any) {
	q.running--
	if q.closed {
		return
	}
	if j.apply != nil {
		safeCall("gallery thumbnail", func() { j.apply(v) })
	}
	q.pump()
}

// close cancels running jobs and drops pending ones.
func (q *thumbQueue) close() {
	if q == nil || q.closed {
		return
	}
	q.closed = true
	q.pending = nil
	q.cancel()
}
