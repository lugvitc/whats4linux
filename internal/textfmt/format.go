package textfmt

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Format is the inverse of Parse for sending: it re-inserts WhatsApp markers
// around Bold/Italic/Strike/Code/Pre entities and "> " at the start of every
// line a Quote covers. List, URL and Mention entities need no markers (their
// text already carries them). Format(Parse(m)) == m for any valid UTF-8 m.
//
// Entities from elsewhere (the composer) are normalized into what Parse can
// read back, without modifying the input slice:
//   - invalid entities (out of bounds, empty, off rune boundaries, unknown
//     type) are skipped;
//   - inline entities (Bold/Italic/Strike/Code) are split at newlines and each
//     piece is shrunk to exclude edge whitespace (markers must hug non-space
//     text); whitespace-only pieces are dropped;
//   - an entity crossing an earlier/outer one is dropped, as is one nested in
//     Code/Pre, one nested in the same style, and a Pre nested in an inline
//     style (Parse produces none of these);
//   - a Quote marks each covered line that has text, starting at the line
//     that contains its Offset; newlines inside a Pre do not start lines.
//
// Remaining limit: WhatsApp markup has no escaping, so a style glued to word
// characters ("x*a*y") or text that itself contains markers (e.g. ``` inside
// a Pre) does not re-parse to the same entities.
func Format(text string, ents []Entity) string {
	var quotes []Entity
	var cands []Entity
	for _, e := range ents {
		if e.Offset < 0 || e.Length <= 0 || e.Offset > len(text) || e.Length > len(text)-e.Offset {
			continue
		}
		if !runeBoundary(text, e.Offset) || !runeBoundary(text, e.Offset+e.Length) {
			continue
		}
		switch e.Type {
		case Bold, Italic, Strike, Code:
			cands = appendLinePieces(cands, text, e)
		case Pre:
			cands = append(cands, e)
		case Quote:
			quotes = append(quotes, e)
		}
	}
	kept := keepNested(cands)

	opens := map[int][]string{}
	closes := map[int][]string{}
	var pres []Entity
	for _, e := range kept {
		m := markerOf(e.Type)
		opens[e.Offset] = append(opens[e.Offset], m)
		end := e.Offset + e.Length
		closes[end] = append(closes[end], m)
		if e.Type == Pre {
			pres = append(pres, e)
		}
	}
	quoteAt := quoteLines(text, quotes, pres)
	if len(opens) == 0 && len(quoteAt) == 0 {
		return text
	}

	positions := make([]int, 0, len(opens)+len(closes)+len(quoteAt))
	seen := map[int]bool{}
	for _, set := range []map[int][]string{opens, closes} {
		for pos := range set {
			if !seen[pos] {
				seen[pos] = true
				positions = append(positions, pos)
			}
		}
	}
	for pos := range quoteAt {
		if !seen[pos] {
			seen[pos] = true
			positions = append(positions, pos)
		}
	}
	sort.Ints(positions)

	// At each position: closers (innermost first), the quote marker, then
	// openers (outermost first).
	var b strings.Builder
	b.Grow(len(text) + 4*len(kept) + 2*len(quoteAt))
	last := 0
	for _, pos := range positions {
		b.WriteString(text[last:pos])
		cl := closes[pos]
		for i := len(cl) - 1; i >= 0; i-- {
			b.WriteString(cl[i])
		}
		if quoteAt[pos] {
			b.WriteString("> ")
		}
		for _, m := range opens[pos] {
			b.WriteString(m)
		}
		last = pos
	}
	b.WriteString(text[last:])
	return b.String()
}

func runeBoundary(s string, i int) bool {
	return i == len(s) || utf8.RuneStart(s[i])
}

// appendLinePieces appends e split at newlines, each piece trimmed of edge
// whitespace; empty pieces are dropped.
func appendLinePieces(dst []Entity, text string, e Entity) []Entity {
	start, end := e.Offset, e.Offset+e.Length
	for start < end {
		stop := end
		if nl := strings.IndexByte(text[start:end], '\n'); nl >= 0 {
			stop = start + nl
		}
		piece := trimSpace(text, Entity{Type: e.Type, Offset: start, Length: stop - start})
		if piece.Length > 0 {
			dst = append(dst, piece)
		}
		start = stop + 1
	}
	return dst
}

// trimSpace shrinks e to exclude leading and trailing whitespace.
func trimSpace(text string, e Entity) Entity {
	start, end := e.Offset, e.Offset+e.Length
	for start < end {
		r, n := utf8.DecodeRuneInString(text[start:end])
		if !unicode.IsSpace(r) {
			break
		}
		start += n
	}
	for end > start {
		r, n := utf8.DecodeLastRuneInString(text[start:end])
		if !unicode.IsSpace(r) {
			break
		}
		end -= n
	}
	e.Offset, e.Length = start, end-start
	return e
}

// keepNested returns the entities that form a nesting Parse can produce,
// in (Offset asc, Length desc, input order) order. Earlier/outer entities win.
func keepNested(cands []Entity) []Entity {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Offset != cands[j].Offset {
			return cands[i].Offset < cands[j].Offset
		}
		return cands[i].Length > cands[j].Length
	})
	var kept, stack []Entity
	for _, e := range cands {
		for len(stack) > 0 && stack[len(stack)-1].Offset+stack[len(stack)-1].Length <= e.Offset {
			stack = stack[:len(stack)-1]
		}
		if !fitsIn(e, stack) {
			continue
		}
		stack = append(stack, e)
		kept = append(kept, e)
	}
	return kept
}

// fitsIn reports whether e may nest inside every entity on stack (all of
// which start at or before e and end after e.Offset).
func fitsIn(e Entity, stack []Entity) bool {
	if len(stack) == 0 {
		return true
	}
	top := stack[len(stack)-1]
	if e.Offset+e.Length > top.Offset+top.Length {
		return false // crosses the innermost open entity
	}
	if e.Type == Pre {
		return false // blocks never sit inside inline spans
	}
	for _, k := range stack {
		if k.Type == Code || k.Type == Pre || k.Type == e.Type {
			return false
		}
	}
	return true
}

// quoteLines returns the line starts that get a "> " marker. Lines are
// delimited by newlines outside the given (sorted, disjoint) Pre entities.
func quoteLines(text string, quotes, pres []Entity) map[int]bool {
	at := map[int]bool{}
	inPre := func(i int) bool {
		k := sort.Search(len(pres), func(k int) bool { return pres[k].Offset+pres[k].Length > i })
		return k < len(pres) && pres[k].Offset <= i
	}
	isBreak := func(i int) bool { return text[i] == '\n' && !inPre(i) }
	nextBreak := func(s int) int {
		for i := s; i < len(text); i++ {
			if isBreak(i) {
				return i
			}
		}
		return len(text)
	}
	for _, q := range quotes {
		s := q.Offset
		for s > 0 && !isBreak(s-1) {
			s--
		}
		end := q.Offset + q.Length
		for {
			nl := nextBreak(s)
			if strings.TrimSpace(text[s:nl]) != "" {
				at[s] = true
			}
			s = nl + 1
			if s >= end {
				break
			}
		}
	}
	return at
}
