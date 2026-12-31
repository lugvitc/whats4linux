package view

import (
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// In-chat message search helpers.

const (
	// SnippetRunes is the default length of a search result snippet.
	SnippetRunes = 240
	// SnippetContext is how many runes of a long text a default snippet
	// shows before the match (a quarter of the window).
	SnippetContext = SnippetRunes / 4
	// MaxSenderRows caps the rows of the sender picker.
	MaxSenderRows = 40
)

// SearchSnippet is the one-line snippet of a search hit: text with its
// lines joined and white space collapsed, whole when it has at most max
// runes (max <= 0 = SnippetRunes), else a max-rune window starting a
// quarter of max before the first match of term (case-insensitive, see
// model.FoldSearch), with "…" on each cut side. Offsets are counted in
// runes of the text, so folding that changes lengths (Ⱥ, K, İ, ß) does
// not move the window. No match (or no term) starts at the beginning. The
// text is returned in NFC form, which renders the same. Linear in the
// text (about 8 ms for a 64 KB non-Latin text): build snippets in the
// goroutine that ran the search, not on the GTK main thread.
func SearchSnippet(text, term string, max int) string {
	if max <= 0 {
		max = SnippetRunes
	}
	line := norm.NFC.String(strings.Join(strings.Fields(cleanLine(text)), " "))
	runes := utf8.RuneCountInString(line)
	if runes <= max {
		return line
	}
	start := 0
	if at := matchRune(line, term); at > 0 {
		start = at - max/4
	}
	start = max0(min(start, runes-max))
	end := start + max
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(runeSlice(line, start, end))
	if end < runes {
		b.WriteString("…")
	}
	return b.String()
}

func max0(n int) int { return max(n, 0) }

// matchRune is the rune index in line (NFC) of the first match of term,
// or -1. The text is folded one normalization segment at a time so a byte
// offset in the folded text maps back to the segment, hence a rune, it
// came from.
func matchRune(line, term string) int {
	ft := model.FoldSearch(strings.TrimSpace(term))
	if ft == "" {
		return -1
	}
	var folded strings.Builder
	var segByte, segRune []int // start of each segment: in folded, in runes of line
	var it norm.Iter
	it.InitString(norm.NFC, line)
	memo := map[string]string{} // texts reuse few segments: fold each once
	r := 0
	for !it.Done() {
		seg := it.Next()
		segByte, segRune = append(segByte, folded.Len()), append(segRune, r)
		if len(seg) == 1 && seg[0] < utf8.RuneSelf { // ASCII fast path
			c := seg[0]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			folded.WriteByte(c)
		} else {
			f, ok := memo[string(seg)]
			if !ok {
				f = model.FoldSearch(string(seg))
				memo[string(seg)] = f
			}
			folded.WriteString(f)
		}
		r += utf8.RuneCount(seg)
	}
	at := strings.Index(folded.String(), ft)
	if at < 0 {
		return -1
	}
	i := 0
	for i+1 < len(segByte) && segByte[i+1] <= at {
		i++
	}
	return segRune[i]
}

// runeSlice is s from rune index start to end (end <= rune count).
func runeSlice(s string, start, end int) string {
	from, i := 0, 0
	for pos := range s {
		if i == start {
			from = pos
		}
		if i == end {
			return s[from:pos]
		}
		i++
	}
	return s[from:]
}

// SearchResultText is the text a search hit is shown with: its text or
// caption; a document's file name before its caption ("📄 name · caption");
// a poll's question ("📊 question"); else the placeholder of its kind.
// placeholder reports a kind placeholder (kindSnippet): a fixed msgid the
// UI translates, or "📄 name" / "📊 question" composed from one. A
// message's own text is never a placeholder, even when it reads like one.
func SearchResultText(m model.Message) (text string, placeholder bool) {
	trimmed := strings.TrimSpace(m.Text)
	switch m.Kind {
	case model.KindDeleted:
		return kindSnippet(model.KindDeleted, "", ""), true
	case model.KindEvent:
		if trimmed == "" && m.Event != nil {
			trimmed = m.Event.Title
		}
		return kindSnippet(model.KindEvent, "", trimmed), true
	case model.KindPoll:
		if trimmed == "" && m.Poll != nil {
			trimmed = m.Poll.Question
		}
		return kindSnippet(model.KindPoll, "", trimmed), true
	case model.KindDocument:
		name := m.FileName
		if name == "" && m.Media != nil {
			name = m.Media.FileName
		}
		if cleanLine(name) != "" {
			if trimmed == "" {
				return kindSnippet(model.KindDocument, name, ""), true
			}
			return kindSnippet(model.KindDocument, name, "") + " · " + m.Text, false
		}
	}
	if trimmed != "" {
		return m.Text, false
	}
	return kindSnippet(m.Kind, "", ""), true
}

// CivilDate is a calendar day without time or location (the zero value =
// none).
type CivilDate struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf is t's calendar day in t's location; the zero time gives the
// zero CivilDate.
func DateOf(t time.Time) CivilDate {
	if t.IsZero() {
		return CivilDate{}
	}
	y, m, d := t.Date()
	return CivilDate{y, m, d}
}

// IsZero reports whether d is the zero CivilDate (no date).
func (d CivilDate) IsZero() bool { return d == CivilDate{} }

// Before reports whether d is an earlier day than other.
func (d CivilDate) Before(other CivilDate) bool {
	if d.Year != other.Year {
		return d.Year < other.Year
	}
	if d.Month != other.Month {
		return d.Month < other.Month
	}
	return d.Day < other.Day
}

// String formats d like every other date (Date: "2/1/2006", day first).
func (d CivilDate) String() string {
	return Date(time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC)) // noon: never the zero time
}

// DayBounds turns a range of calendar days into the times of a
// model.SearchQuery: start is from's midnight (inclusive), before the
// midnight after through (exclusive), both in loc (nil = time.Local).
// Midnights come from time.Date, so days of 23 or 25 hours (DST changes)
// are whole. A zero date leaves its side open (the zero time).
func DayBounds(from, through CivilDate, loc *time.Location) (start, before time.Time) {
	if loc == nil {
		loc = time.Local
	}
	if !from.IsZero() {
		start = time.Date(from.Year, from.Month, from.Day, 0, 0, 0, 0, loc)
	}
	if !through.IsZero() {
		before = time.Date(through.Year, through.Month, through.Day+1, 0, 0, 0, 0, loc)
	}
	return start, before
}

// DateRangeLabel is the date filter chip: "Since x", "Through y", "x – y"
// (one day: "x"), "" when both are open. Translated.
func DateRangeLabel(from, through CivilDate) string {
	switch {
	case from.IsZero() && through.IsZero():
		return ""
	case through.IsZero():
		return i18n.Tf("Since %s", from) // not the sender chip's "From %s"
	case from.IsZero():
		return i18n.Tf("Through %s", through)
	case from == through:
		return from.String()
	}
	return i18n.Tf("%s – %s", from, through)
}

// SearchSenderLabel is a sender picker row's title: "You" for our own
// messages, else the name, the phone number, "Unknown" for a LID-only
// sender, or the JID (Member.Label). Translated.
func SearchSenderLabel(s model.SearchSender) string {
	if s.Self {
		return i18n.T("You")
	}
	return Member{JID: s.JID, Name: s.Name}.Label()
}

// FilterSenders returns the senders whose label (SearchSenderLabel) or raw
// JID contains query (trimmed, case-insensitive, see model.FoldSearch), in
// list order, at most max (max <= 0 = MaxSenderRows). A blank query keeps
// everyone. The result is a new slice.
func FilterSenders(list []model.SearchSender, query string, max int) []model.SearchSender {
	if max <= 0 {
		max = MaxSenderRows
	}
	q := model.FoldSearch(strings.TrimSpace(query))
	out := make([]model.SearchSender, 0, min(len(list), max))
	for _, s := range list {
		if len(out) == max {
			break
		}
		if q == "" || strings.Contains(model.FoldSearch(SearchSenderLabel(s)), q) ||
			strings.Contains(model.FoldSearch(s.JID), q) {
			out = append(out, s)
		}
	}
	return out
}
