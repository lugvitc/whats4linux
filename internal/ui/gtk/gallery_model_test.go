package gtkui

import (
	"fmt"
	"slices"
	"strings"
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

func rowIDs(rows []galleryGridRow) string {
	var out []string
	for _, r := range rows {
		if r.Header != "" {
			out = append(out, "#"+r.Header)
			continue
		}
		var ids []string
		for _, m := range r.Items {
			ids = append(ids, m.ID)
		}
		out = append(out, strings.Join(ids, ","))
	}
	return strings.Join(out, " | ")
}

func TestGalleryRows(t *testing.T) {
	now := time.Date(2026, time.March, 15, 12, 0, 0, 0, time.UTC)
	if got := galleryRows(nil, now, 3); len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
	msgs := []model.Message{
		gmsg("a", now.Add(-time.Hour)),
		gmsg("b", now.AddDate(0, 0, -10)),
		gmsg("c", now.AddDate(0, -1, 0)),
		gmsg("d", now.AddDate(0, -1, -2)),
		gmsg("e", now.AddDate(-1, 0, 0)),
		gmsg("f", now.AddDate(0, -1, -5)), // out of order: joins February
		gmsg("g", now.AddDate(0, -1, -6)),
	}
	if got := rowIDs(galleryRows(msgs, now, 3)); got != "#This month | a,b | #February | c,d,f | g | #March 2025 | e" {
		t.Fatalf("3 per row: %s", got)
	}
	if got := rowIDs(galleryRows(msgs[:2], now, 0)); got != "#This month | a | b" {
		t.Fatalf("1 per row: %s", got)
	}
	// 10 000 items over 100 months: 100 headers + 100×34 rows.
	var many []model.Message
	for i := range 10000 {
		many = append(many, gmsg(fmt.Sprint(i), now.AddDate(0, -i/100, 0)))
	}
	big := galleryRows(many, now, 3)
	headers, total := 0, 0
	for _, r := range big {
		if r.Header != "" {
			headers++
		}
		total += len(r.Items)
	}
	if headers != 100 || total != 10000 || len(big) != 100+100*34 {
		t.Fatalf("big: %d headers %d items %d rows", headers, total, len(big))
	}
}

func TestGalleryRowKeyAndDiff(t *testing.T) {
	r := galleryGridRow{Items: []model.Message{{ID: "a"}, {ID: "b"}}}
	h := galleryGridRow{Header: "May"}
	if r.key(nil) == r.key(map[string]int{"b": 1}) || r.key(map[string]int{"x": 3}) != r.key(nil) {
		t.Fatal("revision not in the key")
	}
	if h.key(map[string]int{"a": 1}) != h.key(nil) || h.key(nil) == (galleryGridRow{Header: "June"}).key(nil) {
		t.Fatal("header keys")
	}
	// IDs holding separators, NUL or the escape character never alias
	// another row's key.
	rowOf := func(ids ...string) galleryGridRow {
		var ms []model.Message
		for _, id := range ids {
			ms = append(ms, model.Message{ID: id})
		}
		return galleryGridRow{Items: ms}
	}
	pairs := []struct {
		a, b galleryGridRow
		ra   map[string]int
	}{
		{rowOf("a\x1fb"), rowOf("a", "b"), nil},
		{rowOf("x\x1e1"), rowOf("x"), map[string]int{"x": 1}},
		{rowOf("\\u"), rowOf("\x1f"), nil},
		{rowOf("a\x00"), rowOf("a"), nil},
		{rowOf("\\0"), rowOf("\x00"), nil},
		{galleryGridRow{Header: "May\x1fr"}, galleryGridRow{Header: "May"}, nil},
	}
	for i, pr := range pairs {
		ka, kb := pr.a.key(pr.ra), pr.b.key(pr.ra)
		if pr.ra != nil {
			ka = pr.a.key(nil)
		}
		if ka == kb {
			t.Errorf("pair %d: keys alias: %q", i, ka)
		}
	}
	if galleryKeyEscape("a\\b\x00c\x1ed\x1fe") != `a\\b\0c\rd\ue` {
		t.Errorf("escape %q", galleryKeyEscape("a\\b\x00c\x1ed\x1fe"))
	}
	// Keys survive C strings (GtkStringList): no NUL bytes.
	for _, k := range []string{r.key(map[string]int{"a": 2}), h.key(nil), galleryGridRow{Items: []model.Message{{ID: "x\x00y"}}}.key(nil)} {
		if strings.ContainsRune(k, 0) {
			t.Fatalf("NUL in key %q", k)
		}
	}
	cases := []struct {
		old, next []string
		pos, rem  int
		added     []string
	}{
		{nil, nil, 0, 0, nil},
		{nil, []string{"a", "b"}, 0, 0, []string{"a", "b"}},
		{[]string{"a", "b"}, nil, 0, 2, nil},
		{[]string{"a", "b", "c"}, []string{"a", "x", "c"}, 1, 1, []string{"x"}},
		{[]string{"a", "b"}, []string{"n", "a", "b"}, 0, 0, []string{"n"}},
		{[]string{"a", "b", "c"}, []string{"a", "c"}, 1, 1, nil},
		{[]string{"a", "b"}, []string{"a", "b"}, 2, 0, nil},
	}
	for i, c := range cases {
		sp := galleryDiff(c.old, c.next)
		if sp.pos != c.pos || sp.removed != c.rem || !slices.Equal(sp.added, c.added) {
			t.Errorf("case %d: %+v", i, sp)
		}
		// Applying the splice to old gives next.
		got := slices.Concat(c.old[:sp.pos], sp.added, c.old[sp.pos+sp.removed:])
		if !slices.Equal(got, c.next) && !(len(got) == 0 && len(c.next) == 0) {
			t.Errorf("case %d: applied %v, want %v", i, got, c.next)
		}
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
			// The launcher gets the escaped URI; the row shows the host as punycode.
			"https://b%C3%BCcher.example/katalog", "xn--bcher-kva.example"},
		{"homograph host", model.Message{Entities: []model.Entity{urlEnt(0, 0, "https://\u0430pple.com/")}},
			"https://%D0%B0pple.com/", "xn--pple-43d.com"},
		{"bidi host skipped", model.Message{Entities: []model.Entity{urlEnt(0, 0, "https://exa\u202emple.com/"),
			urlEnt(0, 0, "https://ok.example/")}}, "https://ok.example/", "ok.example"},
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
	if got := galleryLinkTitle(model.Message{}, "https://b%C3%BCcher.example/?q=\u202e"); got != "https://xn--bcher-kva.example/?q=%E2%80%AE" {
		t.Errorf("no preview, IDN: %q", got)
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

func TestGalleryDurationAndThumbPath(t *testing.T) {
	durs := map[time.Duration]string{-time.Second: "", 0: "", 7 * time.Second: "0:07", 192 * time.Second: "3:12",
		3723 * time.Second: "1:02:03", 1400 * time.Millisecond: "0:01"}
	for d, want := range durs {
		if got := galleryDuration(&model.Media{Duration: d}); got != want {
			t.Errorf("duration %v: %q, want %q", d, got, want)
		}
	}
	if galleryDuration(nil) != "" {
		t.Error("nil media")
	}
	if galleryThumbPath(model.Message{Media: &model.Media{ThumbPath: "m"}, LinkPreview: &model.LinkPreview{ThumbPath: "l"}}) != "m" ||
		galleryThumbPath(model.Message{LinkPreview: &model.LinkPreview{ThumbPath: "l"}}) != "l" ||
		galleryThumbPath(model.Message{}) != "" {
		t.Error("thumb path")
	}
}

func TestGalleryDateAndMonths(t *testing.T) {
	want := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	for m := time.January; m <= time.December; m++ {
		if got := galleryMonthAbbr(m); got != want[m-1] {
			t.Errorf("%v: %q", m, got)
		}
	}
	if got := galleryDate(time.Date(2026, time.May, 9, 0, 0, 0, 0, time.UTC)); got != "9 May 2026" {
		t.Errorf("date %q", got)
	}
	a := galleryMonthKey(time.Date(2026, time.January, 31, 23, 0, 0, 0, time.UTC))
	b := galleryMonthKey(time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC))
	c := galleryMonthKey(time.Date(2025, time.December, 1, 0, 0, 0, 0, time.UTC))
	if a == b || c >= a || b != a+1 || a != c+1 {
		t.Errorf("month keys %d %d %d", a, b, c)
	}
}

func TestGalleryLinkBody(t *testing.T) {
	if galleryLinkBody(model.Message{Text: " https://a.example "}, "https://a.example") != "" {
		t.Error("body equal to link")
	}
	if got := galleryLinkBody(model.Message{Text: "see \xff https://a.example"}, "https://a.example"); got != "see \uFFFD https://a.example" {
		t.Errorf("body %q", got)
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
	newer := model.Message{ID: "new", At: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	if !p.insert(newer) || p.items[0].ID != "new" || p.insert(newer) || p.insert(model.Message{}) {
		t.Fatal("insert")
	}
	p.reset()
	if len(p.items) != 0 || p.done || p.loading || p.started || p.insert(newer) || p.last != nil {
		t.Fatal("reset")
	}
	var empty galleryPager
	if empty.remove([]string{"x"}) {
		t.Fatal("remove on empty pager")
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
		for _, st := range []galleryThumbState{galleryThumbLoading, galleryThumbShown, galleryThumbNone} {
			if got := galleryTileTooltip(m, st); got != want {
				t.Errorf("%q, want %q", got, want)
			}
		}
	}
	m := model.Message{Kind: model.KindImage}
	if got := galleryTileTooltip(m, galleryThumbFailed); got != "Photo\nCouldn't load the preview" {
		t.Errorf("failed: %q", got)
	}
	if got := galleryTileTooltip(m, galleryThumbExpired); got != "Photo\nMedia expired" {
		t.Errorf("expired: %q", got)
	}
}

func TestGalleryPagerAcceptAndCursor(t *testing.T) {
	// Rejected messages are not shown, but paging moves past them.
	p := galleryPager{accept: func(m model.Message) bool { return m.ID != "m00002" && m.ID != "m00003" }}
	_, gen, _ := p.next()
	added := p.loaded(gen, page(0, 4), 4)
	if len(added) != 2 || len(p.items) != 2 || p.last == nil || p.last.ID != "m00003" {
		t.Fatalf("added %v last %+v", added, p.last)
	}
	before, gen, _ := p.next()
	if before.ID != "m00003" {
		t.Fatalf("cursor %+v", before)
	}
	// A full page of rejected messages does not end paging.
	p.accept = func(model.Message) bool { return false }
	if added := p.loaded(gen, page(4, 4), 4); len(added) != 0 || p.done {
		t.Fatalf("rejected page ended paging: %v", added)
	}
	p.accept = nil
	_, gen, _ = p.next()
	p.loaded(gen, page(8, 1), 4)
	if !p.done || len(p.items) != 3 {
		t.Fatalf("done %v items %d", p.done, len(p.items))
	}
	// An out-of-order page keeps the oldest cursor.
	var q galleryPager
	_, gen, _ = q.next()
	q.loaded(gen, []model.Message{page(5, 1)[0], page(2, 1)[0]}, 5)
	if q.last.ID != "m00005" {
		t.Fatalf("oldest cursor %+v", q.last)
	}
}

func TestGalleryPagerInsertReplace(t *testing.T) {
	var p galleryPager
	if p.insert(page(0, 1)[0]) {
		t.Fatal("insert before the first page")
	}
	_, gen, _ := p.next()
	p.loaded(gen, page(0, 3), 10) // short page: done
	base := page(0, 1)[0].At
	mid := model.Message{ID: "mid", At: base.Add(-90 * time.Second)} // between m00001 and m00002
	if !p.insert(mid) {
		t.Fatal("insert mid")
	}
	old := model.Message{ID: "old", At: base.Add(-time.Hour)}
	if !p.insert(old) {
		t.Fatal("insert older than all when done")
	}
	var ids []string
	for _, m := range p.items {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"m00000", "m00001", "mid", "m00002", "old"}) {
		t.Fatalf("order %v", ids)
	}
	// While more pages remain, an older message waits for paging.
	var q galleryPager
	_, gen, _ = q.next()
	q.loaded(gen, page(0, 3), 3)
	if q.insert(old) || q.has("old") {
		t.Fatal("older inserted before paging reached it")
	}
	q.accept = func(m model.Message) bool { return m.ID != "nope" }
	if q.insert(model.Message{ID: "nope", At: base.Add(time.Hour)}) {
		t.Fatal("rejected insert")
	}
	// replace swaps a shown message only.
	if !p.replace(model.Message{ID: "mid", Text: "edited"}) || p.items[2].Text != "edited" {
		t.Fatal("replace")
	}
	if p.replace(model.Message{ID: "absent"}) {
		t.Fatal("replace absent")
	}
}

func TestGalleryGridFit(t *testing.T) {
	for _, c := range []struct{ width, cols, side int }{
		{-5, galleryGridColumns, galleryTileSide}, // not laid out yet: the defaults
		{0, galleryGridColumns, galleryTileSide},
		{50, 1, 50},   // narrower than one tile: one tile, the whole width
		{100, 1, 100}, // exactly one minimum tile
		{203, 1, 203}, // two need 204
		{204, 2, 100},
		{376, 3, 122}, // the 400 px panel minus the cell margins
		{576, 5, 112},
		{1000, 9, 107},
		{1 << 20, galleryMaxColumns, (1<<20 - galleryTileGap*(galleryMaxColumns-1)) / galleryMaxColumns},
	} {
		cols, side := galleryGridFit(c.width)
		if cols != c.cols || side != c.side {
			t.Errorf("width %d: %d × %d, want %d × %d", c.width, cols, side, c.cols, c.side)
		}
		if c.width > 0 && cols*side+(cols-1)*galleryTileGap > c.width {
			t.Errorf("width %d: row %d px overflows", c.width, cols*side+(cols-1)*galleryTileGap)
		}
	}
}

func TestGalleryMediaChanged(t *testing.T) {
	remote := &model.Media{State: model.MediaRemote}
	for _, c := range []struct {
		name     string
		old, new *model.Media
		want     bool
	}{
		{"nil new", remote, nil, false},
		{"nil old", nil, remote, true},
		{"same", remote, &model.Media{State: model.MediaRemote}, false},
		{"thumbnail", remote, &model.Media{State: model.MediaRemote, ThumbPath: "/t"}, true},
		{"downloading", remote, &model.Media{State: model.MediaDownloading, Progress: 10}, false},
		{"downloading with a thumbnail", remote, &model.Media{State: model.MediaDownloading, Progress: 10, ThumbPath: "/t"}, false},
		{"progress", &model.Media{State: model.MediaDownloading}, &model.Media{State: model.MediaDownloading, Progress: 50}, false},
		{"ready", &model.Media{State: model.MediaDownloading}, &model.Media{State: model.MediaReady, LocalPath: "/f"}, true},
		{"new file", &model.Media{State: model.MediaReady, LocalPath: "/f"}, &model.Media{State: model.MediaReady, LocalPath: "/g"}, true},
		{"failed", &model.Media{State: model.MediaDownloading}, &model.Media{State: model.MediaFailed}, true},
		{"expired", remote, &model.Media{State: model.MediaExpired}, true},
	} {
		if got := galleryMediaChanged(c.old, c.new); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestGalleryPreparePage(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	msg := func(id string, y int, m time.Month, d int) model.Message {
		return model.Message{ID: id, At: time.Date(y, m, d, 10, 0, 0, 0, time.UTC)}
	}

	// Simulate paging across partial tail rows, full tail rows, and new months.
	pages := [][]model.Message{
		{msg("a", 2026, 3, 14), msg("b", 2026, 3, 13)},                                              // partial tail (2/3)
		{msg("c", 2026, 3, 12), msg("d", 2026, 3, 11), msg("e", 2026, 3, 10), msg("f", 2026, 3, 9)}, // fills tail + 1 full row (3/3)
		{msg("g", 2026, 3, 8), msg("h", 2026, 2, 20), msg("i", 2026, 2, 19)},                        // appends to full tail + new month
		{msg("j", 2026, 2, 18), msg("k", 2025, 12, 5)},                                              // merges partial Feb tail + Dec 2025
		{},                                                                                          // empty page
	}

	var all []model.Message
	var keys []string
	byKey := map[string]galleryGridRow{}
	tailMonth := ""
	rev := map[string]int{}

	for pi, pg := range pages {
		// Simulate an in-place edit of "a" after page 0 (before page 1 merges into the partial tail row).
		if pi == 1 {
			rev["a"] = 2
			rows := galleryRows(all, now, 3)
			keys = make([]string, len(rows))
			byKey = make(map[string]galleryGridRow, len(rows))
			for i, r := range rows {
				keys[i] = r.key(rev)
				byKey[keys[i]] = r
			}
		}
		var tailItems []model.Message
		var tailRev map[string]int
		if len(keys) > 0 {
			last := byKey[keys[len(keys)-1]]
			if len(last.Items) > 0 && len(last.Items) < 3 {
				tailItems = slices.Clone(last.Items)
				for _, m := range tailItems {
					if n := rev[m.ID]; n > 0 {
						if tailRev == nil {
							tailRev = map[string]int{}
						}
						tailRev[m.ID] = n
					}
				}
			}
		}
		patch := galleryPreparePage(pg, nil, now, 3, len(keys), tailMonth, tailItems, tailRev)
		if !patch.ok {
			t.Fatalf("page %d: expected ok patch", pi)
		}
		if len(patch.rows) > 0 {
			if patch.removed == 1 {
				delete(byKey, keys[patch.pos])
				keys = append(keys[:patch.pos], patch.keys...)
			} else {
				keys = append(keys, patch.keys...)
			}
			for i, r := range patch.rows {
				byKey[patch.keys[i]] = r
			}
			tailMonth = patch.tailMonth
		}
		all = append(all, pg...)

		wantRows := galleryRows(all, now, 3)
		wantKeys := make([]string, len(wantRows))
		for i, r := range wantRows {
			wantKeys[i] = r.key(rev)
		}
		if !slices.Equal(keys, wantKeys) {
			t.Fatalf("page %d:\n got %v\nwant %v", pi, keys, wantKeys)
		}
		if len(byKey) != len(keys) {
			t.Fatalf("page %d: byKey len %d != keys len %d", pi, len(byKey), len(keys))
		}
		for i, k := range keys {
			if !slices.EqualFunc(byKey[k].Items, wantRows[i].Items, func(a, b model.Message) bool { return a.ID == b.ID }) || byKey[k].Header != wantRows[i].Header {
				t.Fatalf("page %d row %d mismatch", pi, i)
			}
		}
	}

	// Out-of-order page visiting a new month then looping back to tailMonth forces fallback.
	bad := galleryPreparePage(
		[]model.Message{msg("x", 2025, 11, 1), msg("y", 2025, 12, 1)},
		nil, now, 3, len(keys), "December 2025", nil, nil,
	)
	if bad.ok {
		t.Fatal("expected fallback when page loops back to tailMonth")
	}

	// Duplicates within a page and rejected messages via accept are filtered.
	accept := func(m model.Message) bool { return m.ID != "skip" }
	filt := galleryPreparePage(
		[]model.Message{msg("skip", 2026, 3, 1), msg("ok", 2026, 3, 1), msg("ok", 2026, 3, 1), {At: now}},
		accept, now, 3, 0, "", nil, nil,
	)
	if !filt.ok || filt.accepted != 1 || len(filt.rows) != 2 || len(filt.rows[1].Items) != 1 || filt.rows[1].Items[0].ID != "ok" {
		t.Fatalf("unexpected filtered patch: %+v", filt)
	}
}
