// Package textfmt converts WhatsApp message markup into plain text plus
// formatting entities (Telegram style) and back.
//
// All offsets are UTF-8 byte offsets into the plain text and always fall on
// rune boundaries. Rules follow WhatsApp's behaviour; where it is ambiguous
// the choice is documented next to the code that implements it.
package textfmt

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// EntityType identifies the kind of formatting an Entity applies.
type EntityType uint8

// Entity types. Values are persisted in the database: append only.
const (
	Bold EntityType = iota + 1
	Italic
	Strike
	Code
	Pre
	Quote
	BulletItem
	NumberedItem
	URL
	Mention
	GroupName // over the Mention of a group: the name its sender gave it
)

// Entity is a formatted range of the plain text.
type Entity struct {
	Type   EntityType
	Offset int    // UTF-8 byte offset into the text
	Length int    // UTF-8 byte length
	Data   string // URL: normalized URL; Mention: full JID (empty for @all); GroupName: the name; otherwise empty
}

const preFence = "```"

// inline markers, indexed by markerIndex.
var markerTypes = [...]EntityType{Bold, Italic, Strike, Code}

func markerIndex(c byte) int {
	switch c {
	case '*':
		return 0
	case '_':
		return 1
	case '~':
		return 2
	case '`':
		return 3
	}
	return -1
}

func markerOf(t EntityType) string {
	switch t {
	case Bold:
		return "*"
	case Italic:
		return "_"
	case Strike:
		return "~"
	case Code:
		return "`"
	}
	return preFence
}

// Parse turns WhatsApp markup into plain text + entities. mentions are the
// message's ContextInfo.MentionedJID strings; "@<user>" tokens whose digits
// equal a mentioned JID's user part become Mention entities (Data = full JID);
// the "@<user>" text is kept as-is. A full "@<digits>@g.us" token is a group
// mention covering the whole token (Data = the group JID), whether or not
// mentions lists it; it takes precedence over a same-prefix user mention.
//
// Invalid UTF-8 is replaced with U+FFFD first, so the returned text is always
// valid (Pango requires it). Entities are sorted by Offset, outer before inner.
func Parse(markup string, mentions []string) (string, []Entity) {
	return ParseWithAll(markup, mentions, false)
}

// HasMentionAll uses the same token boundaries and code/URL exclusions
// as the renderer. A literal example in code must never notify a group.
func HasMentionAll(markup string) bool {
	if !strings.Contains(markup, "@all") {
		return false
	}
	text, entities := ParseWithAll(markup, nil, true)
	for _, e := range entities {
		if e.Type == Mention && e.Data == "" && e.Offset+e.Length <= len(text) &&
			text[e.Offset:e.Offset+e.Length] == "@all" {
			return true
		}
	}
	return false
}

// ParseWithAll also recognizes @all when the message carries WhatsApp's
// group-wide mention flag. It has no contact JID or profile to open.
func ParseWithAll(markup string, mentions []string, all bool) (string, []Entity) {
	if markup == "" {
		return "", nil
	}
	if !utf8.ValidString(markup) {
		markup = strings.ToValidUTF8(markup, "�")
	}
	p := newParser(markup, mentions)
	p.all = all
	p.run()
	if len(p.ents) == 0 {
		return p.out.String(), nil
	}
	// Stable: entities sharing offset and length keep emission order, which
	// is always outer first (a parent's slot is reserved before its children).
	sort.SliceStable(p.ents, func(i, j int) bool {
		a, b := p.ents[i], p.ents[j]
		if a.Offset != b.Offset {
			return a.Offset < b.Offset
		}
		return a.Length > b.Length
	})
	return p.out.String(), p.ents
}

// span is a ``` block in the markup: [start, end) including both fences.
type span struct{ start, end int }

type parser struct {
	src      string
	all      bool
	mentions map[string]string // user part -> JID
	pres     []span
	urls     map[int]urlMatch // keyed by start offset in src
	closers  [len(markerTypes)][]int
	out      strings.Builder
	ents     []Entity
}

func newParser(src string, mentions []string) *parser {
	p := &parser{src: src, mentions: mentionIndex(mentions), urls: map[int]urlMatch{}}
	p.pres = findPres(src)
	// URLs and closer candidates live only outside ``` blocks.
	from := 0
	for _, pr := range p.pres {
		p.scanSegment(from, pr.start)
		from = pr.end
	}
	p.scanSegment(from, len(src))
	return p
}

// mentionIndex maps the user part of each JID ("1234" for "1234@lid",
// "1234:5@s.whatsapp.net" or "1234.0:5@s.whatsapp.net") to the JID. Non-numeric
// users are ignored; the first JID for a user wins. Group JIDs ("<digits>@g.us")
// are not indexed as bare mentions: they match only the full "@<digits>@g.us"
// token, so they never swallow a same-prefix user mention.
func mentionIndex(jids []string) map[string]string {
	m := map[string]string{}
	for _, jid := range jids {
		at := strings.IndexByte(jid, '@')
		if at <= 0 {
			continue
		}
		if jid[at+1:] == "g.us" {
			continue
		}
		user := jid[:at]
		if i := strings.IndexAny(user, ".:"); i >= 0 {
			user = user[:i]
		}
		if !allDigits(user) {
			continue
		}
		if _, dup := m[user]; !dup {
			m[user] = jid
		}
	}
	return m
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// findPres locates ``` blocks. A block opens at any ``` (choice: no
// word-boundary rule, so x```y```z is formatted and Format output always
// re-parses), closes at the next ``` and must have
// non-empty content; it may span lines. With no closing fence the rest of the
// message has no blocks (any later fence would have closed the first one).
func findPres(s string) []span {
	var out []span
	for i := 0; ; {
		a := strings.Index(s[i:], preFence)
		if a < 0 {
			return out
		}
		a += i
		if a+len(preFence)+1 > len(s) {
			return out
		}
		b := strings.Index(s[a+len(preFence)+1:], preFence)
		if b < 0 {
			return out
		}
		b += a + len(preFence) + 1
		out = append(out, span{start: a, end: b + len(preFence)})
		i = b + len(preFence)
	}
}

// scanSegment records URLs and inline closer candidates in src[a:b], a
// segment outside ``` blocks. Positions inside a URL are never closers.
func (p *parser) scanSegment(a, b int) {
	if a >= b {
		return
	}
	findURLs(p.src[a:b], a, p.urls)
	for i := a; i < b; i++ {
		if u, ok := p.urls[i]; ok {
			i = u.end - 1
			continue
		}
		if k := markerIndex(p.src[i]); k >= 0 && p.isCloser(i) {
			p.closers[k] = append(p.closers[k], i)
		}
	}
}

// isBoundary reports whether r may sit next to the outer side of a marker.
func isBoundary(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// isOpener: a marker opens only at the start or after whitespace/punctuation,
// and only before a non-space. A marker directly followed by the same marker
// does not open (choice): in "**x**" the inner pair delimits and the outer
// markers stay visible ("*x*" in bold), and "``````" stays literal.
func (p *parser) isOpener(i int) bool {
	if i+1 >= len(p.src) || p.src[i+1] == p.src[i] {
		return false
	}
	if next, _ := utf8.DecodeRuneInString(p.src[i+1:]); unicode.IsSpace(next) {
		return false
	}
	if i == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(p.src[:i])
	return isBoundary(prev)
}

// isCloser: a marker closes only after a non-space (not the same marker) and
// before the end, whitespace or punctuation.
func (p *parser) isCloser(i int) bool {
	if i == 0 || p.src[i-1] == p.src[i] {
		return false
	}
	if prev, _ := utf8.DecodeLastRuneInString(p.src[:i]); unicode.IsSpace(prev) {
		return false
	}
	if i+1 == len(p.src) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(p.src[i+1:])
	return isBoundary(next)
}

// closer returns the first closer candidate of marker k in [from, hi), or -1.
func (p *parser) closer(k, from, hi int) int {
	c := p.closers[k]
	j := sort.SearchInts(c, from)
	if j < len(c) && c[j] < hi {
		return c[j]
	}
	return -1
}

// run walks the markup line by line. A line ends at a newline outside a ```
// block, so a block spanning lines belongs to the line it starts on.
func (p *parser) run() {
	for pos := 0; ; {
		end := p.lineEnd(pos)
		p.line(pos, end)
		if end == len(p.src) {
			return
		}
		p.out.WriteByte('\n')
		pos = end + 1
	}
}

func (p *parser) lineEnd(from int) int {
	for i := from; ; {
		j := strings.IndexByte(p.src[i:], '\n')
		if j < 0 {
			return len(p.src)
		}
		j += i
		k := sort.Search(len(p.pres), func(k int) bool { return p.pres[k].end > j })
		if k < len(p.pres) && p.pres[k].start <= j {
			i = p.pres[k].end
			continue
		}
		return j
	}
}

// lineMarker detects a line-level marker at the start of src[ls:le] and
// returns its type and byte length. Markers need text after them and must be
// at the very start of the line (no indentation, no nesting: "> - x" is a
// quote whose text is "- x").
func (p *parser) lineMarker(ls, le int) (EntityType, int) {
	line := p.src[ls:le]
	var t EntityType
	n := 0
	switch {
	case strings.HasPrefix(line, "> "):
		t, n = Quote, 2
	case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "* "):
		t, n = BulletItem, 2
	default:
		d := 0
		for d < len(line) && isDigit(line[d]) {
			d++
		}
		if d == 0 || !strings.HasPrefix(line[d:], ". ") {
			return 0, 0
		}
		t, n = NumberedItem, d+2
	}
	if strings.TrimSpace(line[n:]) == "" {
		return 0, 0
	}
	return t, n
}

// line emits one line. Quote removes its marker and covers the rest of the
// line; list items keep their visible bullet/number and cover the whole line.
// Each quoted line gets its own Quote entity; the UI merges adjacent ones.
func (p *parser) line(ls, le int) {
	t, n := p.lineMarker(ls, le)
	if t == 0 {
		p.segments(ls, le)
		return
	}
	idx := len(p.ents)
	p.ents = append(p.ents, Entity{Type: t, Offset: p.out.Len()})
	if t != Quote {
		p.out.WriteString(p.src[ls : ls+n])
	}
	p.segments(ls+n, le)
	p.ents[idx].Length = p.out.Len() - p.ents[idx].Offset
}

// segments emits src[a:b], splitting it around ``` blocks. Inline spans never
// cross a block, and nothing inside a block is parsed (no spans, URLs or
// mentions).
func (p *parser) segments(a, b int) {
	k := sort.Search(len(p.pres), func(k int) bool { return p.pres[k].start >= a })
	for ; k < len(p.pres) && p.pres[k].start < b; k++ {
		pr := p.pres[k]
		p.inline(a, pr.start, 0)
		content := p.src[pr.start+len(preFence) : pr.end-len(preFence)]
		p.ents = append(p.ents, Entity{Type: Pre, Offset: p.out.Len(), Length: len(content)})
		p.out.WriteString(content)
		a = pr.end
	}
	p.inline(a, b, 0)
}

// inline emits src[lo:hi] (within one line, outside blocks), turning marker
// pairs into entities. active has bit k set while inside a span of marker k:
// the same style does not nest in itself. The leftmost opener with a valid
// closer wins and takes the first such closer ("*a _b* c_" bolds "a _b").
// URLs and mentions are atomic: markers inside them stay literal.
func (p *parser) inline(lo, hi int, active uint8) {
	for i := lo; i < hi; {
		if u, ok := p.urls[i]; ok && u.end <= hi {
			p.ents = append(p.ents, Entity{Type: URL, Offset: p.out.Len(), Length: u.end - i, Data: u.data})
			p.out.WriteString(p.src[i:u.end])
			i = u.end
			continue
		}
		c := p.src[i]
		if c == '@' {
			if j, jid := p.mention(i, hi); j > 0 {
				p.ents = append(p.ents, Entity{Type: Mention, Offset: p.out.Len(), Length: j - i, Data: jid})
				p.out.WriteString(p.src[i:j])
				i = j
				continue
			}
		}
		if k := markerIndex(c); k >= 0 && active&(1<<k) == 0 && p.isOpener(i) {
			if j := p.closer(k, i+2, hi); j >= 0 {
				idx := len(p.ents)
				p.ents = append(p.ents, Entity{Type: markerTypes[k], Offset: p.out.Len()})
				if markerTypes[k] == Code {
					p.out.WriteString(p.src[i+1 : j]) // nothing nests inside code
				} else {
					p.inline(i+1, j, active|1<<k)
				}
				p.ents[idx].Length = p.out.Len() - p.ents[idx].Offset
				i = j + 1
				continue
			}
		}
		p.out.WriteByte(c)
		i++
	}
}

// mention returns the end of a standalone mention and its JID (empty
// for @all), or zero when no token matches the message's metadata.
func (p *parser) mention(i, hi int) (int, string) {
	if i > 0 {
		if prev, _ := utf8.DecodeLastRuneInString(p.src[:i]); unicode.IsLetter(prev) || unicode.IsDigit(prev) {
			return 0, ""
		}
	}
	j := i + 1
	if p.all && strings.HasPrefix(p.src[i:hi], "@all") {
		end := i + len("@all")
		next, _ := utf8.DecodeRuneInString(p.src[end:])
		if !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '_' && next != '@' {
			return end, ""
		}
		return 0, ""
	}
	for j < hi && isDigit(p.src[j]) {
		j++
	}
	if j == i+1 {
		return 0, ""
	}
	// A group mention is the full "@<digits>@g.us" token, suffix included.
	// It is recognized even without mentions metadata (the raw text still
	// formats) and wins over a bare mention with the same digits.
	if end := j + len("@g.us"); end <= hi && strings.HasPrefix(p.src[j:end], "@g.us") && groupTokenEnd(p.src, end, hi) {
		return end, p.src[i+1:j] + "@g.us"
	}
	if j < len(p.src) {
		if next, _ := utf8.DecodeRuneInString(p.src[j:]); unicode.IsLetter(next) || unicode.IsDigit(next) {
			return 0, ""
		}
	}
	jid, ok := p.mentions[p.src[i+1:j]]
	if !ok {
		return 0, ""
	}
	return j, jid
}

// groupTokenEnd reports whether a group mention token may end at end before
// hi: the next rune must not continue the word (letter, digit or underscore),
// unless end is the span boundary (the closing markup marker follows).
func groupTokenEnd(src string, end, hi int) bool {
	if end >= hi || end >= len(src) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(src[end:])
	return !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '_'
}
