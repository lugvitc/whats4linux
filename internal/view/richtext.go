package view

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// AttrSpan is a styled byte range [Start, End) of rendered text. Spans
// returned by PangoAttrs never overlap, are sorted by Start and are never
// empty; they map one-to-one onto Pango attributes (whose indices are UTF-8
// byte offsets too).
type AttrSpan struct {
	Start, End int
	Bold       bool
	Italic     bool
	Strike     bool
	Mono       bool   // inline code or a ``` block
	Link       string // URL to open; "" when not a link
	Mention    string // mentioned JID; "" when not a mention
	Quote      bool   // inside a "> " quote (adjacent quote lines merged)
}

func (s AttrSpan) sameStyle(o AttrSpan) bool {
	return s.Bold == o.Bold && s.Italic == o.Italic && s.Strike == o.Strike && s.Mono == o.Mono &&
		s.Link == o.Link && s.Mention == o.Mention && s.Quote == o.Quote
}

func (s AttrSpan) styled() bool {
	return s.Bold || s.Italic || s.Strike || s.Mono || s.Link != "" || s.Mention != "" || s.Quote
}

// validEntities keeps entities that are non-empty, inside text and on UTF-8
// rune boundaries. Order is kept.
func validEntities(text string, ents []model.Entity) []model.Entity {
	out := make([]model.Entity, 0, len(ents))
	for _, e := range ents {
		end := e.Offset + e.Length
		if e.Offset < 0 || e.Length <= 0 || end > len(text) || end < e.Offset {
			continue
		}
		if !runeBoundary(text, e.Offset) || !runeBoundary(text, end) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func runeBoundary(s string, i int) bool {
	return i == len(s) || utf8.RuneStart(s[i])
}

// mergeQuotes joins Quote entities that touch or are separated by exactly one
// newline (textfmt emits one Quote per line) into one entity per block.
func mergeQuotes(text string, ents []model.Entity) []model.Entity {
	var quotes, out []model.Entity
	for _, e := range ents {
		if e.Type == textfmt.Quote {
			quotes = append(quotes, e)
		} else {
			out = append(out, e)
		}
	}
	if len(quotes) == 0 {
		return ents
	}
	sort.SliceStable(quotes, func(i, j int) bool { return quotes[i].Offset < quotes[j].Offset })
	cur := quotes[0]
	for _, q := range quotes[1:] {
		end := cur.Offset + cur.Length
		joined := q.Offset <= end || (q.Offset == end+1 && text[end] == '\n')
		if joined {
			if qe := q.Offset + q.Length; qe > end {
				cur.Length = qe - cur.Offset
			}
			continue
		}
		out = append(out, cur)
		cur = q
	}
	return append(out, cur)
}

// PangoAttrs turns the entities of text into non-overlapping styled spans.
// Overlapping entities combine (bold inside italic is both); when links or
// mentions nest, the innermost (latest-starting) wins. Invalid entities (out
// of range, empty, splitting a UTF-8 sequence) are ignored. Bullet and
// numbered list items carry no style (their markers are part of the text).
func PangoAttrs(text string, ents []model.Entity) []AttrSpan {
	ents = mergeQuotes(text, validEntities(text, ents))
	if len(ents) == 0 {
		return nil
	}
	cuts := make([]int, 0, 2*len(ents))
	for _, e := range ents {
		cuts = append(cuts, e.Offset, e.Offset+e.Length)
	}
	sort.Ints(cuts)
	// Entities sorted by start; active ones are scanned per segment. The
	// number simultaneously active is bounded by nesting, which is small.
	order := make([]model.Entity, len(ents))
	copy(order, ents)
	sort.SliceStable(order, func(i, j int) bool { return order[i].Offset < order[j].Offset })

	var out []AttrSpan
	var active []model.Entity
	next := 0
	for i := 0; i+1 < len(cuts); i++ {
		a, b := cuts[i], cuts[i+1]
		if a == b {
			continue
		}
		for next < len(order) && order[next].Offset <= a {
			active = append(active, order[next])
			next++
		}
		kept := active[:0]
		for _, e := range active {
			if e.Offset+e.Length > a {
				kept = append(kept, e)
			}
		}
		active = kept
		sp := AttrSpan{Start: a, End: b}
		for _, e := range active {
			applyEntity(&sp, e, text)
		}
		if !sp.styled() {
			continue
		}
		if n := len(out); n > 0 && out[n-1].End == a && out[n-1].sameStyle(sp) {
			out[n-1].End = b
			continue
		}
		out = append(out, sp)
	}
	return out
}

// applyEntity adds e's style to sp. Active entities arrive in start order,
// so a later link or mention is the inner one and overrides.
func applyEntity(sp *AttrSpan, e model.Entity, text string) {
	switch e.Type {
	case textfmt.Bold:
		sp.Bold = true
	case textfmt.Italic:
		sp.Italic = true
	case textfmt.Strike:
		sp.Strike = true
	case textfmt.Code, textfmt.Pre:
		sp.Mono = true
	case textfmt.Quote:
		sp.Quote = true
	case textfmt.URL:
		sp.Link = e.Data
		if sp.Link == "" {
			sp.Link = text[e.Offset : e.Offset+e.Length]
		}
	case textfmt.Mention:
		sp.Mention = e.Data
		if sp.Mention == "" {
			sp.Mention = text[e.Offset : e.Offset+e.Length]
		}
	}
}

// RichText prepares a message text for display: a ``` block keeps the
// newlines next to its fences in the plain text. Inside each Pre entity one
// leading newline is dropped when the block starts the text or a line, and
// one trailing newline when the block ends the text or is followed by a
// newline: those only repeat a line break that is already there. A newline
// that separates the block from text on the same line ("foo ```\ncode```")
// is kept. Entities are shifted to match, then PangoAttrs styles the result.
func RichText(text string, ents []model.Entity) (string, []AttrSpan) {
	ents = validEntities(text, ents)
	drop := map[int]bool{}
	for _, e := range ents {
		if e.Type != textfmt.Pre {
			continue
		}
		end := e.Offset + e.Length
		lineStart := e.Offset == 0 || text[e.Offset-1] == '\n'
		lineEnd := end == len(text) || text[end] == '\n'
		if text[e.Offset] == '\n' && lineStart {
			drop[e.Offset] = true
		}
		if end-1 > e.Offset && text[end-1] == '\n' && lineEnd {
			drop[end-1] = true
		}
	}
	if len(drop) == 0 {
		return text, PangoAttrs(text, ents)
	}
	out, shift := removeBytes(text, drop)
	moved := make([]model.Entity, 0, len(ents))
	for _, e := range ents {
		s, en := shift(e.Offset), shift(e.Offset+e.Length)
		if en > s {
			moved = append(moved, model.Entity{Type: e.Type, Offset: s, Length: en - s, Data: e.Data})
		}
	}
	return out, PangoAttrs(out, moved)
}

// removeBytes deletes the byte positions in drop from s and returns the new
// string plus a function mapping an old offset to its new offset.
func removeBytes(s string, drop map[int]bool) (string, func(int) int) {
	var b strings.Builder
	b.Grow(len(s))
	newPos := make([]int, len(s)+1)
	n := 0
	for i := 0; i < len(s); i++ {
		newPos[i] = n
		if !drop[i] {
			b.WriteByte(s[i])
			n++
		}
	}
	newPos[len(s)] = n
	return b.String(), func(i int) int { return newPos[i] }
}

// remapSpans moves spans through an offset mapping, dropping empty ones.
func remapSpans(spans []AttrSpan, shift func(int) int) []AttrSpan {
	out := make([]AttrSpan, 0, len(spans))
	for _, sp := range spans {
		sp.Start, sp.End = shift(sp.Start), shift(sp.End)
		if sp.End > sp.Start {
			out = append(out, sp)
		}
	}
	return out
}

// singleLine replaces "\r\n", "\n" and "\r" with one space each, moving the
// spans with the text.
func singleLine(s string, spans []AttrSpan) (string, []AttrSpan) {
	if !strings.ContainsAny(s, "\r\n") {
		return s, spans
	}
	drop := map[int]bool{}
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '\r' && s[i+1] == '\n' {
			drop[i+1] = true
		}
	}
	out, shift := removeBytes(s, drop)
	out = strings.NewReplacer("\n", " ", "\r", " ").Replace(out)
	return out, remapSpans(spans, shift)
}

// textStyleOnly keeps the typographic styles of spans (no links, mentions
// or quotes): chat-list previews are not interactive.
func textStyleOnly(spans []AttrSpan) []AttrSpan {
	out := make([]AttrSpan, 0, len(spans))
	for _, sp := range spans {
		sp.Link, sp.Mention, sp.Quote = "", "", false
		if !sp.styled() {
			continue
		}
		if n := len(out); n > 0 && out[n-1].End == sp.Start && out[n-1].sameStyle(sp) {
			out[n-1].End = sp.End
			continue
		}
		out = append(out, sp)
	}
	return out
}

func shiftSpans(spans []AttrSpan, by int) []AttrSpan {
	out := make([]AttrSpan, len(spans))
	for i, sp := range spans {
		sp.Start += by
		sp.End += by
		out[i] = sp
	}
	return out
}

// PreviewRich is the single-line chat-list preview with the text styles of
// the last message (bold, italic, strike, mono; see PreviewText).
func PreviewRich(c model.Chat) (string, []AttrSpan) {
	text, spans := RichText(c.LastMessage, c.LastEntities)
	if ph := Placeholder(c.LastKind, ""); ph != "" {
		prefix := ph
		if text != "" {
			prefix += ": "
		}
		text = prefix + text
		spans = shiftSpans(spans, len(prefix))
	}
	text, spans = singleLine(text, spans)
	if c.Kind == model.ChatGroup && !c.LastFromMe && c.LastSender != "" {
		prefix := c.LastSender + ": "
		text = prefix + text
		spans = shiftSpans(spans, len(prefix))
	}
	return text, textStyleOnly(spans)
}

// BubbleRich is the text of a message bubble with its styles. For non-text
// kinds the first phLen bytes are the placeholder line ("📷 Photo"), which
// the UI renders muted; the caption (if any) follows after a newline.
func BubbleRich(m model.Message) (text string, spans []AttrSpan, phLen int) {
	m = asDisplayed(m)
	body, spans := RichText(m.Text, m.Entities)
	if m.Kind == model.KindText {
		return body, spans, 0
	}
	ph := Placeholder(m.Kind, m.FileName)
	if body == "" {
		return ph, nil, len(ph)
	}
	return ph + "\n" + body, shiftSpans(spans, len(ph)+1), len(ph)
}
