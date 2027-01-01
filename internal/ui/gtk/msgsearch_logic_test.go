package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

func civil(y int, m time.Month, d int) view.CivilDate {
	return view.CivilDate{Year: y, Month: m, Day: d}
}

func TestMsgSearchFiltersQuery(t *testing.T) {
	loc := time.FixedZone("X", 5*3600)
	if q := (msgSearchFilters{}).query("c@s", loc); !q.Empty() || q.ChatID != "c@s" || q.Limit != model.MaxSearchResults {
		t.Fatalf("zero filters %+v", q)
	}
	if q := (msgSearchFilters{term: "   "}).query("c@s", loc); !q.Empty() {
		t.Fatal("blank term is a search")
	}
	f := msgSearchFilters{term: "  héllo ", hasSender: true, sender: model.SearchSender{JID: model.SenderSelf, Self: true},
		from: civil(2026, 3, 1), through: civil(2026, 3, 2)}
	q := f.query("c@s", loc)
	if q.Term != "héllo" || q.Sender != model.SenderSelf {
		t.Fatalf("term %q sender %q", q.Term, q.Sender)
	}
	if !q.From.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, loc)) || !q.Before.Equal(time.Date(2026, 3, 3, 0, 0, 0, 0, loc)) {
		t.Fatalf("bounds %v %v", q.From, q.Before)
	}
	// A sender alone is a search (lists its messages); open-ended dates too.
	if q := (msgSearchFilters{hasSender: true, sender: model.SearchSender{JID: "a@s"}}).query("c", nil); q.Empty() || q.Sender != "a@s" {
		t.Fatalf("sender only %+v", q)
	}
	if q := (msgSearchFilters{through: civil(2026, 1, 31)}).query("c", nil); q.Empty() || !q.From.IsZero() || q.Before.IsZero() {
		t.Fatalf("through only %+v", q)
	}
	// An unset sender flag ignores a stale sender value.
	if q := (msgSearchFilters{term: "x", sender: model.SearchSender{JID: "a@s"}}).query("c", nil); q.Sender != "" {
		t.Fatal("sender without hasSender")
	}
}

var searchCatalog sync.Once

// Only placeholders are translated: a message whose text happens to be a
// msgid ("📷 Photo", "Message") is shown as written.
func TestBuildSearchHitsTranslatesOnlyPlaceholders(t *testing.T) {
	searchCatalog.Do(func() {
		i18n.Register("x-search", "Search test", map[string]string{"📷 Photo": "📷 Foto", "Message": "Nachricht",
			"📄 Document": "📄 Dokument"})
	})
	prev := i18n.Current()
	if err := i18n.SetLanguage("x-search"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	msgs := []model.Message{
		{ID: "a", Kind: model.KindImage, At: now},
		{ID: "b", Kind: model.KindText, Text: "📷 Photo", At: now},
		{ID: "c", Kind: model.KindText, Text: "Message", At: now},
		{ID: "d", Kind: model.KindText, At: now},
		{ID: "e", Kind: model.KindDocument, FileName: "Message", At: now},
		{ID: "f", Kind: model.KindDocument, At: now},
		{ID: "g", Kind: model.KindDocument, FileName: "📄 report.pdf", Text: "📷 Photo", At: now},
		{ID: "h", Kind: model.KindImage, Text: "📷 Photo", At: now},
	}
	want := []string{"Foto", "📷 Photo", "Message", "Nachricht", "Message", "Dokument", "📄 report.pdf · 📷 Photo", "📷 Photo"}
	for i, h := range buildSearchHits(msgs, "", now, nil) {
		if h.snippet != want[i] {
			t.Errorf("%s: %q, want %q", h.id, h.snippet, want[i])
		}
	}
}

func TestBuildSearchHits(t *testing.T) {
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	long := strings.Repeat("lorem ipsum ", 40) + "needle" + strings.Repeat(" dolor", 40)
	mention := "@919800000001 said hi"
	msgs := []model.Message{
		{ID: "a", Kind: model.KindText, Text: "Hello\nworld", At: now.Add(-time.Hour)},
		{ID: "b", Kind: model.KindText, Text: long, At: now.Add(-24 * time.Hour)},
		{ID: "c", Kind: model.KindImage, At: now.Add(-72 * time.Hour)},
		{ID: "d", Kind: model.KindText, Text: mention, At: now, Entities: []model.Entity{
			{Type: textfmt.Mention, Offset: 0, Length: len("@919800000001"), Data: "919800000001@s.whatsapp.net"}}},
		{ID: "e", Kind: model.KindText, Text: mention, At: now, Entities: []model.Entity{
			{Type: textfmt.Bold, Offset: 0, Length: 3}}},
	}
	names := func(jid string) (string, bool) {
		if jid == "919800000001@s.whatsapp.net" {
			return "Dad", true
		}
		return "", false
	}
	hits := buildSearchHits(msgs, "needle", now, names)
	if len(hits) != len(msgs) {
		t.Fatalf("%d hits", len(hits))
	}
	if hits[0].id != "a" || hits[0].snippet != "Hello world" || hits[0].when != "Today at "+view.Clock(now.Add(-time.Hour)) {
		t.Fatalf("hit a %+v", hits[0])
	}
	if !strings.HasPrefix(hits[1].snippet, "…") || !strings.Contains(hits[1].snippet, "needle") || hits[1].when != "Yesterday at "+view.Clock(now.Add(-24*time.Hour)) {
		t.Fatalf("hit b %+v", hits[1])
	}
	if hits[2].snippet != "Photo" || hits[2].kind != model.KindImage {
		t.Fatalf("media placeholder %q", hits[2].snippet)
	}
	if hits[3].snippet != "@Dad said hi" {
		t.Fatalf("mention %q", hits[3].snippet)
	}
	if hits[4].snippet != mention {
		t.Fatalf("non-mention entity changed text: %q", hits[4].snippet)
	}
	// No name function: mentions show the number.
	if h := buildSearchHits(msgs[3:4], "", now, nil); h[0].snippet != "@919800000001 said hi" {
		t.Fatalf("unnamed mention %q", h[0].snippet)
	}
	if h := buildSearchHits(nil, "x", now, nil); len(h) != 0 {
		t.Fatal("hits from nothing")
	}
}

// namerStub answers ContactName lookups and counts them.
type namerStub struct {
	mu    sync.Mutex
	names map[string]string
	err   error
	asked []string
}

func (n *namerStub) ContactName(_ context.Context, jid string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.asked = append(n.asked, jid)
	return n.names[jid], n.err
}

func TestSearchNames(t *testing.T) {
	cn := &namerStub{names: map[string]string{"b@s": " Bob ", "num@s": "+91 98000"}}
	f := searchNames(context.Background(), map[string]string{"a@s": "Alice"}, nil, nil, cn)
	for _, c := range []struct {
		jid, want string
		ok        bool
	}{{"a@s", "Alice", true}, {"b@s", "Bob", true}, {"b@s", "Bob", true}, {"num@s", "", false}, {"x@s", "", false}, {"x@s", "", false}} {
		if got, ok := f(c.jid); got != c.want || ok != c.ok {
			t.Fatalf("%s: %q %v", c.jid, got, ok)
		}
	}
	if !slices.Equal(cn.asked, []string{"b@s", "num@s", "x@s"}) {
		t.Fatalf("lookups %v (each JID once, known ones never)", cn.asked)
	}
	cn.err = errors.New("offline")
	if _, ok := searchNames(context.Background(), nil, nil, nil, cn)("b@s"); ok {
		t.Fatal("failed lookup named")
	}
	if _, ok := searchNames(context.Background(), nil, nil, nil, nil)("b@s"); ok {
		t.Fatal("named without a namer")
	}
}

func TestSearchNamesGroupMention(t *testing.T) {
	const group = "120363025550050100@g.us"

	t.Run("known group name skips lookup", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "Backend Group", nil })
		f := searchNames(context.Background(), map[string]string{group: "Local Group"}, b, b, b)
		if got, ok := f(group); !ok || got != "Local Group" {
			t.Fatalf("known group = %q %v", got, ok)
		}
		if calls := b.callList(); len(calls) != 0 {
			t.Fatalf("calls %v for a known group", calls)
		}
	})

	t.Run("group namer wins and is cached", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "  Family  ", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Details"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		f := searchNames(context.Background(), nil, b, b, b)
		for range 2 {
			if got, ok := f(group); !ok || got != "Family" {
				t.Fatalf("group = %q %v", got, ok)
			}
		}
		if calls := b.callList(); !slices.Equal(calls, []string{"group " + group}) {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("group details fallback", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Details Group"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		if got, ok := searchNames(context.Background(), nil, b, b, b)(group); !ok || got != "Details Group" {
			t.Fatalf("group = %q %v", got, ok)
		}
		want := []string{"group " + group, "details " + group}
		if calls := b.callList(); !slices.Equal(calls, want) {
			t.Fatalf("calls %v, want %v", calls, want)
		}
	})

	t.Run("contact fallback", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "120363025550050100", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{}, model.ErrNotFound
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Fallback Group", nil })
		if got, ok := searchNames(context.Background(), nil, b, b, b)(group); !ok || got != "Fallback Group" {
			t.Fatalf("group = %q %v", got, ok)
		}
		want := []string{"group " + group, "details " + group, "contact " + group}
		if calls := b.callList(); !slices.Equal(calls, want) {
			t.Fatalf("calls %v, want %v", calls, want)
		}
	})

	t.Run("failed lookup falls back to number and is not retried", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{}, errors.New("offline")
		})
		b.setContactName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
		f := searchNames(context.Background(), nil, b, b, b)
		for range 2 {
			if got, ok := f(group); ok || got != "" {
				t.Fatalf("failed group = %q %v", got, ok)
			}
		}
		want := []string{"group " + group, "details " + group, "contact " + group}
		if calls := b.callList(); !slices.Equal(calls, want) {
			t.Fatalf("calls %v, want %v", calls, want)
		}
	})

	t.Run("cancelled and expired contexts make no calls", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			ctx  func() context.Context
		}{
			{"cancelled", func() context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			}},
			{"expired deadline", func() context.Context {
				ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				defer cancel()
				return ctx
			}},
		} {
			b := &mentionBackend{}
			b.setGroupName(func(context.Context, string) (string, error) { return "Family", nil })
			b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
				return model.GroupInfo{Name: "Details"}, nil
			})
			b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
			if got, ok := searchNames(tc.ctx(), nil, b, b, b)(group); ok || got != "" {
				t.Fatalf("%s ctx: group = %q %v", tc.name, got, ok)
			}
			if calls := b.callList(); len(calls) != 0 {
				t.Fatalf("%s ctx: calls %v", tc.name, calls)
			}
		}
	})

	t.Run("provider deadline stops the chain", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", context.DeadlineExceeded })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Details Group"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		if got, ok := searchNames(context.Background(), nil, b, b, b)(group); ok || got != "" {
			t.Fatalf("timed out group = %q %v", got, ok)
		}
		if calls := b.callList(); !slices.Equal(calls, []string{"group " + group}) {
			t.Fatalf("calls %v", calls)
		}
	})
}

func TestBuildSearchHitsGroupMention(t *testing.T) {
	const group = "120363025550050100@g.us"
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	text := "@120363025550050100 hello"
	msg := model.Message{
		ID: "g", Kind: model.KindText, Text: text, At: now, Entities: []model.Entity{
			{Type: textfmt.Mention, Offset: 0, Length: len("@120363025550050100"), Data: group},
		},
	}

	b := &mentionBackend{}
	b.setGroupName(func(context.Context, string) (string, error) { return "Family", nil })
	hits := buildSearchHits([]model.Message{msg}, "", now, searchNames(context.Background(), nil, b, b, b))
	if len(hits) != 1 || hits[0].snippet != "@Family hello" {
		t.Fatalf("resolved group mention hits %+v", hits)
	}

	failing := &mentionBackend{}
	failing.setGroupName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
	failing.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
		return model.GroupInfo{}, errors.New("offline")
	})
	failing.setContactName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
	hits = buildSearchHits([]model.Message{msg}, "", now, searchNames(context.Background(), nil, failing, failing, failing))
	if len(hits) != 1 || hits[0].snippet != text {
		t.Fatalf("failed group mention hits %+v", hits)
	}
}

func TestSearchKnownNamesIncludesSidebarGroups(t *testing.T) {
	b := &mentionBackend{}
	h, s := newMentionHarness(t, b)
	s.list.replace([]model.Chat{
		{ID: "120363025550050100@g.us", Name: " Family ", Kind: model.ChatGroup},
		{ID: "120363025550050200@g.us", Name: "120363025550050200", Kind: model.ChatGroup},
		{ID: "120363025550050400@g.us", Name: "Listed Group", Kind: model.ChatGroup},
		{ID: "direct@s.whatsapp.net", Name: "Direct"},
	})
	h.k.senderNames = map[string]string{"sender@s.whatsapp.net": "Sender"}
	h.k.contactNames = map[string]string{
		"friend@s.whatsapp.net":   "Friend",
		"120363025550050400@g.us": "Contact Group",
	}
	p := &msgSearchPanel{h: h.k.c.host(), chat: model.Chat{ID: "120363025550050300@g.us", Name: "Open Group"}}
	known := p.knownNames()
	want := map[string]string{
		"120363025550050100@g.us": "Family",
		"120363025550050300@g.us": "Open Group",
		"120363025550050400@g.us": "Contact Group",
		"sender@s.whatsapp.net":   "Sender",
		"friend@s.whatsapp.net":   "Friend",
	}
	if len(known) != len(want) {
		t.Fatalf("known = %v, want %v", known, want)
	}
	for jid, name := range want {
		if known[jid] != name {
			t.Errorf("known[%s] = %q, want %q", jid, known[jid], name)
		}
	}
	if _, ok := known["120363025550050200@g.us"]; ok {
		t.Error("numeric fallback group name seeded as known")
	}
	if _, ok := known["direct@s.whatsapp.net"]; ok {
		t.Error("direct chat name seeded as a mention group name")
	}
}

func TestMsgSearchTexts(t *testing.T) {
	cases := []struct {
		st             msgSearchState
		hits           int
		status, footer string
		announce       string
	}{
		{searchIdle, 0, "", "", ""},
		{searchBusy, 3, "Searching…", "", "Searching…"},
		{searchFailed, 0, "Search failed. Try again.", "", "Search failed. Try again."},
		{searchDone, 0, "No messages found", "", "No messages found"},
		{searchDone, 1, "", "", "1 result"},
		{searchDone, 42, "", "", "42 results"},
		{searchDone, model.MaxSearchResults, "", "Showing the first 100 results. Narrow your search to find more.", "100 results"},
	}
	for _, c := range cases {
		status, footer := msgSearchTexts(c.st, c.hits)
		if status != c.status || footer != c.footer {
			t.Errorf("%v/%d: %q %q", c.st, c.hits, status, footer)
		}
		if a := msgSearchAnnouncement(c.st, c.hits); a != c.announce {
			t.Errorf("%v/%d announce %q", c.st, c.hits, a)
		}
	}
}

func TestDateRangePick(t *testing.T) {
	today := civil(2026, 12, 13)
	var r dateRange
	// A future day is refused in either mode; so is no day.
	for _, mode := range []dateMode{pickFrom, pickThrough} {
		if _, m, ok, _ := r.pick(civil(2026, 12, 14), mode, today); ok || m != mode {
			t.Fatalf("future day accepted in mode %v", mode)
		}
		if _, _, ok, _ := r.pick(view.CivilDate{}, mode, today); ok {
			t.Fatal("zero day accepted")
		}
	}
	// Start: moves to the end, not done.
	r, mode, ok, done := r.pick(civil(2026, 12, 1), pickFrom, today)
	if !ok || done || mode != pickThrough || r.from != civil(2026, 12, 1) || !r.through.IsZero() {
		t.Fatalf("start %+v %v %v %v", r, mode, ok, done)
	}
	// An end before the start is refused.
	if _, m, ok, _ := r.pick(civil(2026, 11, 30), pickThrough, today); ok || m != pickThrough {
		t.Fatal("end before start accepted")
	}
	// Today is pickable; the end finishes.
	r, _, ok, done = r.pick(today, pickThrough, today)
	if !ok || !done || r.through != today {
		t.Fatalf("end %+v", r)
	}
	// One day: start == end is fine.
	if r2, _, ok, _ := r.pick(civil(2026, 12, 1), pickThrough, today); !ok || r2.through != r2.from {
		t.Fatal("one-day range refused")
	}
	// A new start after the end clears the end; one before keeps it.
	r3, _, _, _ := r.pick(civil(2026, 12, 5), pickFrom, today)
	if r3.through != today {
		t.Fatalf("earlier start dropped the end: %+v", r3)
	}
	r4, _, _, _ := (dateRange{from: civil(2026, 1, 1), through: civil(2026, 2, 1)}).pick(civil(2026, 3, 1), pickFrom, today)
	if !r4.through.IsZero() || r4.from != civil(2026, 3, 1) {
		t.Fatalf("later start kept the end: %+v", r4)
	}
	// Through-only ranges take any past end.
	if r5, _, ok, _ := (dateRange{}).pick(civil(2020, 2, 29), pickThrough, today); !ok || !r5.from.IsZero() {
		t.Fatalf("through only %+v", r5)
	}
}

func TestDateRangeMarkedDays(t *testing.T) {
	r := dateRange{from: civil(2026, 1, 30), through: civil(2026, 3, 2)}
	if got := r.markedDays(2026, time.January); !slices.Equal(got, []int{30, 31}) {
		t.Fatalf("january %v", got)
	}
	if got := r.markedDays(2026, time.February); len(got) != 28 || got[27] != 28 {
		t.Fatalf("february %v", got)
	}
	if got := r.markedDays(2026, time.March); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("march %v", got)
	}
	if got := r.markedDays(2026, time.April); len(got) != 0 {
		t.Fatalf("april %v", got)
	}
	if got := (dateRange{from: civil(2024, 2, 29)}).markedDays(2024, time.February); !slices.Equal(got, []int{29}) {
		t.Fatalf("from only %v", got)
	}
	if got := (dateRange{through: civil(2024, 2, 3)}).markedDays(2024, time.February); !slices.Equal(got, []int{3}) {
		t.Fatalf("through only %v", got)
	}
	if got := (dateRange{}).markedDays(2024, time.February); got != nil {
		t.Fatalf("no range %v", got)
	}
	if daysIn(2024, time.February) != 29 || daysIn(2026, time.December) != 31 {
		t.Fatal("daysIn")
	}
	if dateEndLabel(view.CivilDate{}) != "Any date" || dateEndLabel(civil(2026, 2, 1)) != "1/2/2026" {
		t.Fatalf("labels %q %q", dateEndLabel(view.CivilDate{}), dateEndLabel(civil(2026, 2, 1)))
	}
}

func TestSenderRows(t *testing.T) {
	var list []model.SearchSender
	list = append(list, model.SearchSender{JID: model.SenderSelf, Self: true})
	for i := range 45 {
		list = append(list, model.SearchSender{JID: strings.Repeat("9", 3) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "@s.whatsapp.net",
			Name: "Person " + string(rune('A'+i%26)) + string(rune('A'+i/26))})
	}
	rows, more := senderRows(list, "")
	if len(rows) != view.MaxSenderRows || !more || !rows[0].Self {
		t.Fatalf("all: %d more %v", len(rows), more)
	}
	rows, more = senderRows(list, "person ab")
	if len(rows) != 1 || more || rows[0].Name != "Person AB" {
		t.Fatalf("filtered %v %v", rows, more)
	}
	if rows, more := senderRows(list, "nobody"); len(rows) != 0 || more {
		t.Fatal("no match")
	}
	if rows, _ := senderRows(list, "you"); len(rows) != 1 || !rows[0].Self {
		t.Fatalf("self by label %v", rows)
	}
}

func TestBuildSearchHitsSynthesizesGroupMention(t *testing.T) {
	const group = "123@g.us"
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	m := model.Message{ID: "g", Kind: model.KindText, Text: "hi @123@g.us now", At: now}
	names := func(jid string) (string, bool) {
		if jid == group {
			return "Group", true
		}
		return "", false
	}
	hits := buildSearchHits([]model.Message{m}, "", now, names)
	if len(hits) != 1 || hits[0].snippet != "hi @Group now" || strings.Contains(hits[0].snippet, "@g.us") {
		t.Fatalf("resolved hit %+v", hits)
	}
	hits = buildSearchHits([]model.Message{m}, "", now, nil)
	if len(hits) != 1 || hits[0].snippet != "hi @123 now" || strings.Contains(hits[0].snippet, "@g.us") {
		t.Fatalf("fallback hit %+v", hits)
	}
}
