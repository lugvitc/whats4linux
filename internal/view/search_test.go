package view

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestSearchSnippetShortAndEllipsis(t *testing.T) {
	cases := []struct {
		name, text, term string
		max              int
		want             string
	}{
		{"short kept", "hello world", "world", 240, "hello world"},
		{"lines joined, spaces collapsed", "  hello\n\nworld \t again ", "x", 240, "hello world again"},
		{"empty", "", "x", 240, ""},
		{"blank", " \n\t", "x", 240, ""},
		{"exactly max", strings.Repeat("a", 10), "a", 10, strings.Repeat("a", 10)},
		{"no match starts at the beginning", strings.Repeat("a", 20), "zz", 10, strings.Repeat("a", 10) + "…"},
		{"empty term starts at the beginning", strings.Repeat("a", 20), "", 10, strings.Repeat("a", 10) + "…"},
		{"match at the end", strings.Repeat("a", 30) + "needle", "needle", 12, "…aaaaaaneedle"},
		{"invalid utf8 cleaned", "a\xffb", "b", 240, "a\ufffdb"},
		{"max <= 0 uses default", strings.Repeat("é", SnippetRunes), "é", 0, strings.Repeat("é", SnippetRunes)},
	}
	for _, c := range cases {
		if got := SearchSnippet(c.text, c.term, c.max); got != c.want {
			t.Errorf("%s: SearchSnippet = %q, want %q", c.name, got, c.want)
		}
	}
	long := strings.Repeat("x", 100) + " needle " + strings.Repeat("y", 300)
	got := SearchSnippet(long, "NEEDLE", 0)
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || !strings.Contains(got, "needle") {
		t.Fatalf("middle match: %q", got)
	}
	if n := utf8.RuneCountInString(strings.Trim(got, "…")); n != SnippetRunes {
		t.Fatalf("window of %d runes, want %d", n, SnippetRunes)
	}
	if i := strings.Index(got, "needle"); utf8.RuneCountInString(got[:i]) != SnippetContext+1 { // +1: the ellipsis
		t.Fatalf("match not %d runes in: %q", SnippetContext, got)
	}
}

func TestSearchSnippetUnicodeOffsets(t *testing.T) {
	// Folding changes the byte length of these prefixes (Ⱥ grows, K and İ
	// change), so byte offsets in the folded text are not rune offsets.
	for _, prefix := range []string{"Ⱥ", "K", "İ", "ß", "😀", "e\u0301"} {
		text := strings.Repeat(prefix, 300) + " needle tail"
		got := SearchSnippet(text, "Needle", 0)
		if !strings.Contains(got, "needle") {
			t.Errorf("after %q: match lost: %q", prefix, got)
		}
		if !utf8.ValidString(got) {
			t.Errorf("after %q: invalid UTF-8", prefix)
		}
	}
	// A folded term longer than the text it matches (ß = ss).
	got := SearchSnippet(strings.Repeat("z", 300)+" Straße "+strings.Repeat("z", 300), "STRASSE", 0)
	if !strings.Contains(got, "Straße") {
		t.Errorf("ß term lost: %q", got)
	}
}

func TestSearchResultText(t *testing.T) {
	cases := []struct {
		name        string
		m           model.Message
		want        string
		placeholder bool
	}{
		{"text", model.Message{Kind: model.KindText, Text: "hi\nthere"}, "hi\nthere", false},
		{"text that reads like a placeholder", model.Message{Kind: model.KindText, Text: "📷 Photo"}, "📷 Photo", false},
		{"caption", model.Message{Kind: model.KindImage, Text: "look"}, "look", false},
		{"photo", model.Message{Kind: model.KindImage}, "📷 Photo", true},
		{"blank caption", model.Message{Kind: model.KindVideo, Text: "  "}, "🎥 Video", true},
		{"document name", model.Message{Kind: model.KindDocument, FileName: "a.pdf"}, "📄 a.pdf", true},
		{"document name and caption", model.Message{Kind: model.KindDocument, FileName: "a.pdf", Text: "see"}, "📄 a.pdf · see", false},
		{"document caption only", model.Message{Kind: model.KindDocument, Text: "see"}, "see", false},
		{"document without name", model.Message{Kind: model.KindDocument}, "📄 Document", true},
		{"document via media", model.Message{Kind: model.KindDocument, Media: &model.Media{FileName: "b.txt"}}, "📄 b.txt", true},
		{"poll", model.Message{Kind: model.KindPoll, Text: "Lunch?"}, "📊 Lunch?", true},
		{"poll without text", model.Message{Kind: model.KindPoll, Poll: &model.Poll{Question: "Q?"}}, "📊 Q?", true},
		{"poll without question", model.Message{Kind: model.KindPoll}, "📊 Poll", true},
		{"deleted", model.Message{Kind: model.KindDeleted, Deleted: true, Text: "gone"}, "This message was deleted", true},
		{"sticker", model.Message{Kind: model.KindSticker}, "Sticker", true},
		{"empty text", model.Message{Kind: model.KindText}, "Message", true},
	}
	for _, c := range cases {
		got, ph := SearchResultText(c.m)
		if got != c.want || ph != c.placeholder {
			t.Errorf("%s: %q placeholder %v, want %q %v", c.name, got, ph, c.want, c.placeholder)
		}
	}
}

func TestDayBoundsDST(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	// 2026-03-29 has 23 hours in Berlin, 2026-10-25 has 25.
	start, before := DayBounds(CivilDate{2026, time.March, 29}, CivilDate{2026, time.March, 29}, berlin)
	if got := before.Sub(start); got != 23*time.Hour {
		t.Errorf("spring day: %v", got)
	}
	start, before = DayBounds(CivilDate{2026, time.October, 25}, CivilDate{2026, time.October, 25}, berlin)
	if got := before.Sub(start); got != 25*time.Hour {
		t.Errorf("autumn day: %v", got)
	}
	start, before = DayBounds(CivilDate{2026, time.December, 31}, CivilDate{2026, time.December, 31}, time.UTC)
	if !start.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) || !before.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("year end: %v %v", start, before)
	}
	start, before = DayBounds(CivilDate{}, CivilDate{2024, time.February, 29}, time.UTC)
	if !start.IsZero() || !before.Equal(time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("through only: %v %v", start, before)
	}
	start, before = DayBounds(CivilDate{2024, time.February, 29}, CivilDate{}, nil)
	if !before.IsZero() || !start.Equal(time.Date(2024, 2, 29, 0, 0, 0, 0, time.Local)) {
		t.Errorf("from only, nil location: %v %v", start, before)
	}
	if s, b := DayBounds(CivilDate{}, CivilDate{}, time.UTC); !s.IsZero() || !b.IsZero() {
		t.Errorf("open: %v %v", s, b)
	}
}

func TestCivilDate(t *testing.T) {
	if !(CivilDate{}).IsZero() || (CivilDate{2026, 1, 1}).IsZero() {
		t.Fatal("IsZero")
	}
	at := time.Date(2026, 12, 13, 23, 59, 0, 0, time.UTC)
	if d := DateOf(at); d != (CivilDate{2026, time.December, 13}) {
		t.Fatalf("DateOf = %+v", d)
	}
	if DateOf(time.Time{}) != (CivilDate{}) {
		t.Fatal("DateOf(zero) not zero")
	}
	a, b := CivilDate{2026, 1, 31}, CivilDate{2026, 2, 1}
	if !a.Before(b) || b.Before(a) || a.Before(a) {
		t.Fatal("Before")
	}
	if !(CivilDate{2025, 12, 31}).Before(a) || !(CivilDate{2026, 1, 30}).Before(a) {
		t.Fatal("Before across years/days")
	}
	if got := (CivilDate{2026, time.March, 5}).String(); got != "5/3/2026" {
		t.Fatalf("String = %q", got)
	}
}

func TestDateRangeLabel(t *testing.T) {
	a, b := CivilDate{2026, time.March, 5}, CivilDate{2026, time.December, 13}
	cases := []struct {
		from, through CivilDate
		want          string
	}{
		{CivilDate{}, CivilDate{}, ""},
		{a, CivilDate{}, "Since 5/3/2026"},
		{CivilDate{}, b, "Through 13/12/2026"},
		{a, b, "5/3/2026 – 13/12/2026"},
		{a, a, "5/3/2026"},
	}
	for _, c := range cases {
		if got := DateRangeLabel(c.from, c.through); got != c.want {
			t.Errorf("DateRangeLabel(%v, %v) = %q, want %q", c.from, c.through, got, c.want)
		}
	}
}

// The date chip's open-ended label has its own msgid: the sender chip's
// "From %s" may be translated differently (a person, not a day).
var datesCatalog sync.Once

func TestDateRangeLabelOwnMsgid(t *testing.T) {
	datesCatalog.Do(func() {
		i18n.Register("x-dates", "Dates test", map[string]string{"From %s": "Von %s", "Since %s": "Seit %s"})
	})
	prev := i18n.Current()
	if err := i18n.SetLanguage("x-dates"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
	if got := DateRangeLabel(CivilDate{2026, time.March, 5}, CivilDate{}); got != "Seit 5/3/2026" {
		t.Fatalf("translated date label %q", got)
	}
}

func TestSearchSenderLabel(t *testing.T) {
	cases := []struct {
		s    model.SearchSender
		want string
	}{
		{model.SearchSender{JID: model.SenderSelf, Self: true}, "You"},
		{model.SearchSender{JID: "1@s.whatsapp.net", Name: " Alice "}, "Alice"},
		{model.SearchSender{JID: "4915@s.whatsapp.net"}, "+4915"},
		{model.SearchSender{JID: "987@lid"}, UnknownMember},
		{model.SearchSender{JID: "odd@bot"}, "odd@bot"},
	}
	for _, c := range cases {
		if got := SearchSenderLabel(c.s); got != c.want {
			t.Errorf("%+v: %q, want %q", c.s, got, c.want)
		}
	}
}

func TestFilterSendersCap(t *testing.T) {
	var list []model.SearchSender
	list = append(list, model.SearchSender{JID: model.SenderSelf, Self: true})
	for i := 0; i < 60; i++ {
		list = append(list, model.SearchSender{JID: fmt.Sprintf("49%03d@s.whatsapp.net", i), Name: fmt.Sprintf("Person %d", i)})
	}
	list = append(list, model.SearchSender{JID: "777@lid"}, model.SearchSender{JID: "1@s.whatsapp.net", Name: "STRAßE Ⱥnna"},
		model.SearchSender{JID: "4477@s.whatsapp.net"})
	if got := FilterSenders(list, "", 0); len(got) != MaxSenderRows || got[0].JID != model.SenderSelf {
		t.Fatalf("empty query: %d rows", len(got))
	}
	if got := FilterSenders(list, "  ", 5); len(got) != 5 {
		t.Fatalf("blank query, cap 5: %d rows", len(got))
	}
	if got := FilterSenders(list, "person 1", 0); len(got) != 11 { // 1, 10..19
		t.Fatalf("name query: %d rows", len(got))
	}
	if got := FilterSenders(list, "strasse ⱥ", 0); len(got) != 1 || got[0].JID != "1@s.whatsapp.net" {
		t.Fatalf("folded name: %+v", got)
	}
	if got := FilterSenders(list, "49059@", 0); len(got) != 1 || got[0].Name != "Person 59" {
		t.Fatalf("raw JID: %+v", got)
	}
	if got := FilterSenders(list, "+447", 0); len(got) != 1 || got[0].JID != "4477@s.whatsapp.net" {
		t.Fatalf("number label: %+v", got)
	}
	if got := FilterSenders(list, "+49001", 0); len(got) != 0 {
		t.Fatalf("a named sender's label is its name: %+v", got)
	}
	if got := FilterSenders(list, "777", 0); len(got) != 1 || got[0].JID != "777@lid" {
		t.Fatalf("LID digits: %+v", got)
	}
	if got := FilterSenders(list, "you", 0); len(got) != 1 || !got[0].Self {
		t.Fatalf("self: %+v", got)
	}
	if got := FilterSenders(list, "nobody here", 0); len(got) != 0 {
		t.Fatalf("no match: %+v", got)
	}
	if got := FilterSenders(nil, "", 0); len(got) != 0 {
		t.Fatalf("nil list: %+v", got)
	}
	orig := list[1]
	got := FilterSenders(list, "", 3)
	got[1].Name = "changed"
	if list[1] != orig {
		t.Fatal("FilterSenders aliases its input")
	}
}

func BenchmarkSearchSnippetLongNonASCII(b *testing.B) {
	text := strings.Repeat("Привет мир ", 6000) + "needle" // ~ 130 KB
	for i := 0; i < b.N; i++ {
		SearchSnippet(text, "NEEDLE", 0)
	}
}
