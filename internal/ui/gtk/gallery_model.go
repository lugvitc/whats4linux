package gtkui

import (
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure logic of the chat info gallery (M5 U2): month labels, grid rows,
// link and document labels and the pager. No GTK.

const (
	// galleryPageSize is one ChatGallery page.
	galleryPageSize = 60
	// galleryPreviewCount is the number of thumbnails in the info page strip.
	galleryPreviewCount = 3
	// galleryGridColumns is the number of media tiles per grid row until
	// the grid knows its width (galleryGridFit).
	galleryGridColumns = 3
	// galleryTileMin is the smallest media tile of the grid; the grid
	// fits as many as the width holds and stretches them to fill the row.
	galleryTileMin = 100
	// galleryTileGap is the space between grid tiles.
	galleryTileGap = 4
	// galleryMaxColumns caps the tiles per row (a very wide panel).
	galleryMaxColumns = 12
)

// galleryGridFit returns the columns and tile side of a grid row width
// px wide: as many tiles of at least galleryTileMin as fit (at least
// one, at most galleryMaxColumns), stretched to fill the row. A width
// <= 0 (not laid out) gives the defaults.
func galleryGridFit(width int) (cols, side int) {
	if width <= 0 {
		return galleryGridColumns, galleryTileSide
	}
	cols = min(max((width+galleryTileGap)/(galleryTileMin+galleryTileGap), 1), galleryMaxColumns)
	return cols, (width - galleryTileGap*(cols-1)) / cols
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
	// TRANSLATORS: a gallery section: month name, then the year.
	return i18n.Tf("%[1]s %[2]d", galleryMonthName(tm), ty)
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

// galleryMonthAbbr is the translated short name of m ("Jan").
func galleryMonthAbbr(m time.Month) string {
	switch m {
	case time.January:
		return i18n.T("Jan")
	case time.February:
		return i18n.T("Feb")
	case time.March:
		return i18n.T("Mar")
	case time.April:
		return i18n.T("Apr")
	case time.May:
		return i18n.T("May") // the short and the long name are the same in English
	case time.June:
		return i18n.T("Jun")
	case time.July:
		return i18n.T("Jul")
	case time.August:
		return i18n.T("Aug")
	case time.September:
		return i18n.T("Sep")
	case time.October:
		return i18n.T("Oct")
	case time.November:
		return i18n.T("Nov")
	}
	return i18n.T("Dec")
}

// galleryDate is the short date of t: "2 Jan 2026".
func galleryDate(t time.Time) string {
	y, m, d := t.Date()
	// TRANSLATORS: a document's date: day, short month name, year.
	return i18n.Tf("%[1]d %[2]s %[3]d", d, galleryMonthAbbr(m), y)
}

// galleryMonthKey identifies the calendar month of now (labels are
// recomputed when it changes).
func galleryMonthKey(now time.Time) int {
	y, m, _ := now.Date()
	return y*12 + int(m)
}

// galleryGridRow is one row of a gallery list: a month header (Header
// set) or up to perRow items of one month.
type galleryGridRow struct {
	Header string
	Items  []model.Message
}

// key identifies the row's content (list rebinding keeps unchanged
// rows); rev counts in-place changes of a message. Keys go through a
// GtkStringList (C strings), so the separators are control characters
// other than NUL, and IDs and labels are escaped (galleryKeyEscape) so no
// two different rows share a key.
func (r galleryGridRow) key(rev map[string]int) string {
	if r.Header != "" {
		return "h\x1f" + galleryKeyEscape(r.Header)
	}
	var b strings.Builder
	b.WriteString("r")
	for _, m := range r.Items {
		b.WriteByte(0x1f)
		b.WriteString(galleryKeyEscape(m.ID))
		if n := rev[m.ID]; n > 0 {
			b.WriteByte(0x1e)
			b.WriteString(strconv.Itoa(n))
		}
	}
	return b.String()
}

// galleryKeyEscaper makes a key field free of the separators and NUL. It
// replaces in one pass and escapes the escape character too, so the
// encoding is injective.
var galleryKeyEscaper = strings.NewReplacer(`\`, `\\`, "\x00", `\0`, "\x1e", `\r`, "\x1f", `\u`)

// galleryKeyEscape escapes one key field.
func galleryKeyEscape(s string) string { return galleryKeyEscaper.Replace(s) }

// galleryDiff is the splice turning the shown keys old into next: equal
// keys at both ends are kept, everything between is replaced.
func galleryDiff(old, next []string) listSplice {
	pre := 0
	for pre < len(old) && pre < len(next) && old[pre] == next[pre] {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(next)-pre && old[len(old)-1-suf] == next[len(next)-1-suf] {
		suf++
	}
	sp := listSplice{pos: pre, removed: len(old) - pre - suf}
	if added := next[pre : len(next)-suf]; len(added) > 0 {
		sp.added = slices.Clone(added)
	}
	return sp
}

// galleryRows lays items (newest→oldest) out as month headers followed by
// rows of at most perRow items; a message out of order joins its month
// (sections keep first-seen order).
func galleryRows(items []model.Message, now time.Time, perRow int) []galleryGridRow {
	perRow = max(perRow, 1)
	var labels []string
	months := map[string][]model.Message{}
	for _, m := range items {
		l := galleryMonthLabel(m.At, now)
		if _, ok := months[l]; !ok {
			labels = append(labels, l)
		}
		months[l] = append(months[l], m)
	}
	var rows []galleryGridRow
	for _, l := range labels {
		rows = append(rows, galleryGridRow{Header: l})
		ms := months[l]
		for i := 0; i < len(ms); i += perRow {
			rows = append(rows, galleryGridRow{Items: ms[i:min(i+perRow, len(ms))]})
		}
	}
	return rows
}

// galleryPagePatch is a precomputed incremental splice for a newly
// fetched gallery page. It is built off the main thread in O(len(page))
// time when the page extends the current layout's tail without
// revisiting an earlier month. When ok is false the main thread falls
// back to a full relayout.
type galleryPagePatch struct {
	rows      []galleryGridRow
	keys      []string
	pos       int
	removed   int
	newMonths []string
	tailMonth string
	accepted  int
	ok        bool
}

// galleryPreparePage computes the rows, keys and splice range for a raw
// page appended after prevLen existing rows whose last month section is
// tailMonth and whose last row contains tailItems (with tailRev holding
// any in-place revision counts for tailItems). accept matches
// galleryPager.accept. No GTK; safe to call from a worker goroutine.
func galleryPreparePage(
	page []model.Message,
	accept func(model.Message) bool,
	now time.Time,
	perRow int,
	prevLen int,
	tailMonth string,
	tailItems []model.Message,
	tailRev map[string]int,
) galleryPagePatch {
	perRow = max(perRow, 1)
	inPage := make(map[string]bool, len(page))
	var added []model.Message
	for _, m := range page {
		if m.ID == "" || inPage[m.ID] {
			continue
		}
		inPage[m.ID] = true
		if accept == nil || accept(m) {
			added = append(added, m)
		}
	}
	if len(added) == 0 {
		return galleryPagePatch{pos: prevLen, tailMonth: tailMonth, ok: true}
	}
	var labels []string
	months := map[string][]model.Message{}
	for _, m := range added {
		l := galleryMonthLabel(m.At, now)
		if _, exists := months[l]; !exists {
			labels = append(labels, l)
		}
		months[l] = append(months[l], m)
	}
	// If the page visits a new month first and then loops back to the
	// existing tail month, those items belong inside the earlier section.
	if tailMonth != "" {
		for _, l := range labels[1:] {
			if l == tailMonth {
				return galleryPagePatch{}
			}
		}
	}
	p := galleryPagePatch{
		pos:       prevLen,
		accepted:  len(added),
		tailMonth: labels[len(labels)-1],
		ok:        true,
	}
	for idx, l := range labels {
		ms := months[l]
		if idx == 0 && tailMonth != "" && l == tailMonth {
			if len(tailItems) > 0 && len(tailItems) < perRow {
				p.pos = prevLen - 1
				p.removed = 1
				combined := make([]model.Message, 0, len(tailItems)+len(ms))
				combined = append(combined, tailItems...)
				combined = append(combined, ms...)
				for i := 0; i < len(combined); i += perRow {
					p.rows = append(p.rows, galleryGridRow{Items: combined[i:min(i+perRow, len(combined))]})
				}
			} else {
				for i := 0; i < len(ms); i += perRow {
					p.rows = append(p.rows, galleryGridRow{Items: ms[i:min(i+perRow, len(ms))]})
				}
			}
			continue
		}
		p.newMonths = append(p.newMonths, l)
		p.rows = append(p.rows, galleryGridRow{Header: l})
		for i := 0; i < len(ms); i += perRow {
			p.rows = append(p.rows, galleryGridRow{Items: ms[i:min(i+perRow, len(ms))]})
		}
	}
	p.keys = make([]string, len(p.rows))
	for i, r := range p.rows {
		if i == 0 && p.removed == 1 {
			p.keys[i] = r.key(tailRev)
		} else {
			p.keys[i] = r.key(nil)
		}
	}
	return p
}

// galleryLink returns the first openable http(s) link of m: URL entities
// (their normalized Data, else the text they cover), then the link
// preview. host is the host as it may be displayed (safeLinkHost:
// punycode for IDN hosts) without "www."; a link whose host cannot be
// displayed safely is skipped.
func galleryLink(m model.Message) (link, host string, ok bool) {
	try := func(raw string) bool {
		u, good := view.OpenableLink(raw)
		if !good {
			return false
		}
		parsed, _ := url.Parse(u) // OpenableLink already parsed it
		h := safeLinkHost(parsed.Hostname())
		if h == "" {
			return false
		}
		link, host = u, strings.TrimPrefix(h, "www.")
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
// the link itself as safe text (safeLinkText; plain ASCII).
func galleryLinkTitle(m model.Message, link string) string {
	if m.LinkPreview != nil {
		if t := strings.TrimSpace(validText(m.LinkPreview.Title)); t != "" {
			return t
		}
	}
	if t := safeLinkText(link); t != "" {
		return t
	}
	return escapeNonASCII(link)
}

// galleryLinkBody is the message text under a link row ("" when it is
// just the link).
func galleryLinkBody(m model.Message, link string) string {
	t := strings.TrimSpace(validText(m.Text))
	if t == link {
		return ""
	}
	return t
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
		parts = append(parts, view.FormatFileSize(m.Media.Size))
	}
	if !m.At.IsZero() {
		parts = append(parts, galleryDate(m.At.Local()))
	}
	return strings.Join(parts, " · ")
}

// galleryDuration is a video tile's length ("" when unknown).
func galleryDuration(md *model.Media) string {
	if md == nil || md.Duration <= 0 {
		return ""
	}
	return view.FormatClock(md.Duration)
}

// galleryThumbPath is the cached thumbnail of m ("" = none yet).
func galleryThumbPath(m model.Message) string {
	switch {
	case m.Media != nil:
		return m.Media.ThumbPath
	case m.LinkPreview != nil:
		return m.LinkPreview.ThumbPath
	}
	return ""
}

// inGalleryKind reports whether m belongs to tab kind (as the backend
// query selects: images and videos, documents, messages with an
// openable link).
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

// galleryPager tracks one tab's shown items newest→oldest and its paging
// state. gen bumps on every request and reset, so a late result of an
// older request is ignored. accept (optional) filters what is shown
// (links without an openable URL); paging still advances past rejected
// messages. Main thread only.
type galleryPager struct {
	items   []model.Message
	accept  func(model.Message) bool
	seen    map[string]bool // every ID paged in (shown or rejected)
	last    *model.Cursor   // the oldest message paged in
	done    bool            // the oldest item is loaded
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
	if p.last != nil {
		c := *p.last
		before = &c
	}
	return before, p.gen, true
}

// loaded applies the page of request gen and returns the items it added
// (new IDs that accept takes). A short page — or one without a new ID —
// ends paging. A stale generation is ignored (nil).
func (p *galleryPager) loaded(gen int, page []model.Message, limit int) []model.Message {
	if gen != p.gen || !p.loading {
		return nil
	}
	p.loading = false
	p.started = true
	if p.seen == nil {
		p.seen = map[string]bool{}
	}
	var added []model.Message
	fresh := 0
	for _, m := range page {
		if m.ID == "" || p.seen[m.ID] {
			continue
		}
		p.seen[m.ID] = true
		fresh++
		c := model.CursorOf(m)
		if p.last == nil || c.Before(*p.last) {
			p.last = &c
		}
		if p.accept == nil || p.accept(m) {
			added = append(added, m)
		}
	}
	p.items = append(p.items, added...)
	if len(page) < limit || fresh == 0 {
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

// has reports whether id is shown.
func (p *galleryPager) has(id string) bool {
	return slices.ContainsFunc(p.items, func(m model.Message) bool { return m.ID == id })
}

// remove drops the shown items with the given IDs; it reports whether
// any was shown.
func (p *galleryPager) remove(ids []string) bool {
	n := len(p.items)
	p.items = slices.DeleteFunc(p.items, func(m model.Message) bool { return slices.Contains(ids, m.ID) })
	return len(p.items) != n
}

// insert shows a live message at its place in the order. false when
// nothing was loaded yet (the first page will include it), when it is
// already shown, when accept rejects it, or when it is older than every
// loaded message while more pages remain (paging will bring it).
func (p *galleryPager) insert(m model.Message) bool {
	if !p.started || m.ID == "" || p.has(m.ID) || (p.accept != nil && !p.accept(m)) {
		return false
	}
	c := model.CursorOf(m)
	i := slices.IndexFunc(p.items, func(o model.Message) bool { return model.CursorOf(o).Before(c) })
	if i < 0 {
		if !p.done {
			return false
		}
		i = len(p.items)
	}
	p.seen[m.ID] = true // started: loaded made seen
	p.items = slices.Insert(p.items, i, m)
	return true
}

// replace swaps in a changed version of a shown message; false when it
// is not shown.
func (p *galleryPager) replace(m model.Message) bool {
	i := slices.IndexFunc(p.items, func(o model.Message) bool { return o.ID == m.ID })
	if i < 0 {
		return false
	}
	p.items[i] = m
	return true
}

// reset forgets every item; a request in flight becomes stale.
func (p *galleryPager) reset() {
	p.items, p.seen, p.last = nil, nil, nil
	p.done, p.loading, p.started = false, false, false
	p.gen++
}

// galleryMediaChanged reports whether a media update changes what a tile
// shows: a new thumbnail, a downloaded (or replaced) file, a failure or
// expiry. Download progress does not, even with a thumbnail (the tile
// would restart its work and flicker).
func galleryMediaChanged(old, md *model.Media) bool {
	switch {
	case md == nil:
		return false
	case old == nil:
		return true
	case md.State == model.MediaDownloading:
		return false // progress: the finished state rebinds (no flicker)
	case old.ThumbPath != md.ThumbPath:
		return true
	}
	return old.State != md.State || old.LocalPath != md.LocalPath
}
