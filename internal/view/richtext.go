package view

import (
	"sort"
	"strings"
	"unicode"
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
	return PreviewRichWithNames(c, nil)
}

// MediaPreviewRich is the chat-list preview for a row that renders its
// sender and media icon separately. Prefer a caption to the generic label,
// but keep the file name for documents. The label formatter receives only
// generated labels, never a caption.
func MediaPreviewRich(c model.Chat, name NameFunc, formatLabel func(string) string) (string, []AttrSpan) {
	c.LastSender = ""
	return previewRich(c, name, formatLabel)
}

// PreviewRichWithNames is PreviewRich with mentions shown as "@Name"
// (resolved through name, as in the bubble; nil keeps "@<digits>").
func PreviewRichWithNames(c model.Chat, name NameFunc) (string, []AttrSpan) {
	return previewRich(c, name, nil)
}

func previewRich(c model.Chat, name NameFunc, formatLabel func(string) string) (string, []AttrSpan) {
	if c.LastKind == model.KindPinNotice {
		return pinPreview(c), nil
	}
	if c.LastKind == model.KindCall {
		if title, detail, ok := strings.Cut(c.LastMessage, "\n"); ok && detail == "Click to call back" {
			return title, nil
		}
		return strings.ReplaceAll(c.LastMessage, "\n", " · "), nil
	}
	if c.LastKind == model.KindGroupNotice {
		return strings.ReplaceAll(c.LastMessage, "\n", " · "), nil
	}
	text, spans := RichTextWithNames(c.LastMessage, c.LastEntities, name)
	text, spans = singleLine(text, spans)
	text, spans = collapseSpaces(text, spans)
	label, sep := previewLabel(c, text != "")
	if formatLabel != nil {
		if text != "" && !(c.LastKind == model.KindDocument && previewFileName(c.LastFileName) != "") {
			label = ""
		} else {
			label = formatLabel(label)
		}
	}
	if label != "" {
		prefix := label
		if text != "" {
			prefix += sep
		}
		text = prefix + text
		spans = shiftSpans(spans, len(prefix))
	}
	if c.Kind == model.ChatGroup && !c.LastFromMe && c.LastSender != "" {
		prefix := c.LastSender + ": "
		text = prefix + text
		spans = shiftSpans(spans, len(prefix))
	}
	return text, textStyleOnly(spans)
}

// maxPreviewFileName caps a document's file name in the chat-list preview
// (bytes, before the ellipsis): the row ellipsizes anyway.
const maxPreviewFileName = 120

// previewLabel is the chat-list label of the last message's kind and the
// separator before its text (hasText): "📷 Photo" + ": ", "🎞 GIF" for a
// GIF, "📄 <file name>" + " · " for a named document, "📊" + " " before a
// poll's question. "" for text.
func previewLabel(c model.Chat, hasText bool) (label, sep string) {
	switch c.LastKind {
	case model.KindDocument:
		if n := previewFileName(c.LastFileName); n != "" {
			return "📄 " + n, " · "
		}
	case model.KindVideo:
		if c.LastGIF {
			return "🎞 GIF", ": "
		}
		if c.LastVideoNote {
			return "🎥 Video note", ": "
		}
	case model.KindPoll:
		if hasText {
			return "📊", " "
		}
	}
	return Placeholder(c.LastKind, ""), ": "
}

// previewFileName is a document file name made safe for a one-line
// preview: valid UTF-8, control characters as spaces, whitespace runs
// joined and trimmed, capped at
// maxPreviewFileName bytes, bidi controls removed and right-to-left names
// isolated (isolateName) so a name cannot reorder the caption after it.
func previewFileName(n string) string {
	n = strings.ToValidUTF8(n, "\uFFFD")
	n = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, n)
	n = strings.Join(strings.Fields(n), " ")
	if len(n) > maxPreviewFileName {
		n = cutNameUTF8(n, maxPreviewFileName) + "…"
	}
	return isolateName(n)
}

// collapseSpaces trims ASCII whitespace from both ends of s and joins
// inner runs into one space (strings.Fields, ASCII only so spans keep
// byte offsets), moving the spans with the text.
func collapseSpaces(s string, spans []AttrSpan) (string, []AttrSpan) {
	isSpace := func(b byte) bool {
		return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
	}
	drop := map[int]bool{}
	prevSpace := true // drops leading whitespace
	for i := 0; i < len(s); i++ {
		sp := isSpace(s[i])
		if sp && prevSpace {
			drop[i] = true
		}
		prevSpace = sp
	}
	for i := len(s) - 1; i >= 0 && isSpace(s[i]); i-- {
		drop[i] = true // trailing whitespace
	}
	if len(drop) == 0 && !strings.ContainsAny(s, "\t\n\r\v\f") {
		return s, spans
	}
	out, shift := removeBytes(s, drop)
	out = strings.Map(func(r rune) rune {
		if r < 0x80 && isSpace(byte(r)) {
			return ' '
		}
		return r
	}, out)
	return out, remapSpans(spans, shift)
}

// pinPreview is the preview of a chat whose last message is a pin notice:
// "You pinned a message" or "<who> pinned a message" (no "sender:"
// prefix); in a direct chat the other party is the chat itself.
func pinPreview(c model.Chat) string {
	name := c.LastSender
	if c.Kind != model.ChatGroup {
		name = c.Name
	}
	return PinNoticeText(model.Message{Kind: model.KindPinNotice}, c.LastFromMe, name)
}

// BubbleRich is the text of a message bubble with its styles. For non-text
// kinds the first phLen bytes are the placeholder line ("📷 Photo"), which
// the UI renders muted; the caption (if any) follows after a newline.
func BubbleRich(m model.Message) (text string, spans []AttrSpan, phLen int) {
	return BubbleRichWithNames(m, nil)
}

// NameFunc resolves a JID to a display name; ok is false when no name is
// known.
type NameFunc func(jid string) (name string, ok bool)

// maxMentionName bounds a substituted mention name (bytes).
const maxMentionName = 256

// mentionRepl swaps text[a:b) for a string of length n.
type mentionRepl struct{ a, b, n int }

// RichTextWithNames is RichText with each mention shown as "@Name" when name
// knows its JID, a group else as its GroupName entity says, and anything
// else as "@<number>" (the JID's user part). Entities after or
// around a mention move with the new text; an entity boundary inside a
// replaced mention snaps to its edge. A nil name leaves user mentions as
// sent, but group mentions still drop their "@g.us" suffix.
func RichTextWithNames(text string, ents []model.Entity, name NameFunc) (string, []AttrSpan) {
	body, moved, _ := expandMentions(text, ents, name)
	return RichText(body, moved)
}

func expandMentions(text string, ents []model.Entity, name NameFunc) (string, []model.Entity, []mentionRepl) {
	ents = validEntities(text, ents)
	ents = synthesizeGroupMentions(text, ents)
	var mentions []model.Entity
	sent := map[int]string{} // group names that came with the message, by offset
	for _, e := range ents {
		switch {
		case e.Type == textfmt.Mention && e.Data != "":
			mentions = append(mentions, e)
		case e.Type == textfmt.GroupName:
			sent[e.Offset] = e.Data
		}
	}
	if len(mentions) == 0 {
		return text, ents, nil
	}
	sort.SliceStable(mentions, func(i, j int) bool { return mentions[i].Offset < mentions[j].Offset })

	var b strings.Builder
	b.Grow(len(text))
	var reps []mentionRepl
	pos := 0
	for _, m := range mentions {
		if m.Offset < pos {
			continue // overlaps the previous mention
		}
		if name == nil && !isGroupMentionJID(m.Data) {
			continue // nil names keep user mentions as sent
		}
		shown := mentionShown(m.Data, orSentName(name, sent[m.Offset]))
		if shown == "" {
			continue
		}
		end := groupMentionEnd(text, m)
		b.WriteString(text[pos:m.Offset])
		b.WriteString(shown)
		reps = append(reps, mentionRepl{a: m.Offset, b: end, n: len(shown)})
		pos = end
	}
	b.WriteString(text[pos:])
	out := b.String()

	moved := make([]model.Entity, 0, len(ents))
	for _, e := range ents {
		s, en := mapMentionOffset(reps, e.Offset, false), mapMentionOffset(reps, e.Offset+e.Length, true)
		if en > s {
			moved = append(moved, model.Entity{Type: e.Type, Offset: s, Length: en - s, Data: e.Data})
		}
	}
	return out, moved, reps
}

// isGroupMentionJID reports whether jid is a group mention with a valid
// numeric group user, optionally carrying a legacy device suffix.
func isGroupMentionJID(jid string) bool {
	_, ok := groupMentionDigits(jid)
	return ok
}

// groupMentionDigits returns the all-digit user part of a group JID, dropping
// any device or agent suffix. Malformed values are rejected.
func groupMentionDigits(jid string) (string, bool) {
	user, server, ok := strings.Cut(jid, "@")
	if !ok || server != groupServer || user == "" {
		return "", false
	}
	if i := strings.IndexAny(user, ".:"); i >= 0 {
		user = user[:i]
	}
	if user == "" || strings.TrimFunc(user, isASCIIDigit) != "" {
		return "", false
	}
	return user, true
}

// groupMentionEnd returns the end of the text a Mention entity covers. Legacy
// stored group mentions only cover "@<digits>" while the full group token
// continues with the literal "@g.us" suffix; consume that suffix when it
// matches the JID exactly and ends on the same boundary the parser uses.
func groupMentionEnd(text string, m model.Entity) int {
	end := m.Offset + m.Length
	if m.Offset < 0 || m.Length <= 0 || end > len(text) {
		return end
	}
	digits, ok := groupMentionDigits(m.Data)
	if !ok || text[m.Offset:end] != "@"+digits {
		return end
	}
	suffix := "@" + groupServer
	if !strings.HasPrefix(text[end:], suffix) {
		return end
	}
	suffixEnd := end + len(suffix)
	if suffixEnd < len(text) {
		next, _ := utf8.DecodeRuneInString(text[suffixEnd:])
		if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '_' {
			return end
		}
	}
	return suffixEnd
}

// synthesizeGroupMentions adds Mention entities for standalone "@<digits>@g.us"
// tokens in text that no existing Mention, code, Pre or URL entity covers.
// Older stored messages may carry no group mention entity at all; filling the
// gaps here keeps the raw "@g.us" suffix from being rendered. The entities are
// returned unchanged where nothing is missing.
func synthesizeGroupMentions(text string, ents []model.Entity) []model.Entity {
	suffix := "@" + groupServer
	if !strings.Contains(text, suffix) {
		return ents
	}
	var blockers []model.Entity
	for _, e := range ents {
		switch e.Type {
		case textfmt.URL, textfmt.Code, textfmt.Pre, textfmt.Mention:
			blockers = append(blockers, e)
		}
	}
	blockers = append(blockers, textfmt.URLs(text)...)
	overlaps := func(start, end int) bool {
		for _, e := range blockers {
			if start < e.Offset+e.Length && e.Offset < end {
				return true
			}
		}
		return false
	}
	var added []model.Entity
	for i := 0; i < len(text); {
		rel := strings.IndexByte(text[i:], '@')
		if rel < 0 {
			break
		}
		at := i + rel
		i = at + 1
		if at > 0 {
			if prev, _ := utf8.DecodeLastRuneInString(text[:at]); unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				continue
			}
		}
		j := at + 1
		for j < len(text) && isASCIIDigit(rune(text[j])) {
			j++
		}
		if j == at+1 || !strings.HasPrefix(text[j:], suffix) {
			continue
		}
		end := j + len(suffix)
		if end < len(text) {
			next, _ := utf8.DecodeRuneInString(text[end:])
			if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '_' {
				continue
			}
		}
		if overlaps(at, end) {
			continue
		}
		added = append(added, model.Entity{
			Type:   textfmt.Mention,
			Offset: at,
			Length: end - at,
			Data:   text[at+1:j] + "@" + groupServer,
		})
		i = end
	}
	if len(added) == 0 {
		return ents
	}
	out := make([]model.Entity, 0, len(ents)+len(added))
	out = append(out, ents...)
	return append(out, added...)
}

// isolateName removes explicit bidi controls from a display name and,
// when it holds right-to-left text, wraps it in FSI … PDI so it can never
// reorder the text around the mention (the preview's "Sender: " prefix,
// the rest of the bubble). Names without RTL text stay as they are.
func isolateName(n string) string {
	rtl := false
	n = strings.Map(func(r rune) rune {
		switch {
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0x200E, r == 0x200F, r == 0x061C:
			return -1
		case r >= 0x0590 && r <= 0x08FF, r >= 0xFB1D && r <= 0xFDFF, r >= 0xFE70 && r <= 0xFEFF,
			r >= 0x10800 && r <= 0x10FFF, r >= 0x1E800 && r <= 0x1EFFF:
			rtl = true
		}
		return r
	}, n)
	n = strings.TrimSpace(n)
	if rtl && n != "" {
		return "\u2068" + n + "\u2069"
	}
	return n
}

// orSentName is name, and for a group that it doesn't know the name that
// came with the message.
func orSentName(name NameFunc, sent string) NameFunc {
	if sent == "" {
		return name
	}
	return func(jid string) (string, bool) {
		if name != nil {
			if n, ok := name(jid); ok {
				return n, true
			}
		}
		return sent, true
	}
}

// mentionShown is the shown text of a mention of jid: "@Name" or "@<user>".
// A group JID falls back to its digits only, never the "@g.us" suffix; ""
// keeps the original text (a JID without a user part).
func mentionShown(jid string, name NameFunc) string {
	if name != nil {
		if n, ok := name(jid); ok {
			n = strings.TrimSpace(strings.ToValidUTF8(n, "�"))
			n = strings.NewReplacer("\n", " ", "\r", " ").Replace(n)
			if len(n) > maxMentionName {
				n = cutNameUTF8(n, maxMentionName) + "…"
			}
			if n = isolateName(n); n != "" {
				return "@" + n
			}
		}
	}
	user, _, _ := strings.Cut(jid, "@")
	user, _, _ = strings.Cut(user, ":")
	if user == "" {
		return ""
	}
	return "@" + user
}

// cutNameUTF8 cuts s to at most n bytes on a rune boundary.
func cutNameUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// mapMentionOffset moves an offset of the original text through the replacements
// (sorted, non-overlapping). An offset strictly inside a replaced range maps
// to the range's new start (start offsets) or new end (end offsets).
func mapMentionOffset(reps []mentionRepl, x int, isEnd bool) int {
	delta := 0
	for _, r := range reps {
		switch {
		case x <= r.a:
			return x + delta
		case x >= r.b:
			delta += r.n - (r.b - r.a)
		default:
			if isEnd {
				return r.a + delta + r.n
			}
			return r.a + delta
		}
	}
	return x + delta
}

// BubbleRichWithNames is BubbleRich with mentions resolved through name (see
// RichTextWithNames).
func BubbleRichWithNames(m model.Message, name NameFunc) (text string, spans []AttrSpan, phLen int) {
	m = asDisplayed(m)
	body, spans := RichTextWithNames(m.Text, messageEntities(m), name)
	if m.Kind == model.KindText || m.Kind == model.KindCall || m.Kind == model.KindGroupNotice {
		return body, spans, 0
	}
	ph := Placeholder(m.Kind, m.FileName)
	if body == "" {
		return ph, nil, len(ph)
	}
	return ph + "\n" + body, shiftSpans(spans, len(ph)+1), len(ph)
}

// CaptionRichWithNames is the caption (or text) of m with its styles and
// mentions resolved through name, like BubbleRichWithNames without the
// placeholder line: a media part shows the media and puts this text below
// it. It is "" for a message without caption and for a deleted message
// (the bubble shows the deleted placeholder instead).
func CaptionRichWithNames(m model.Message, name NameFunc) (text string, spans []AttrSpan) {
	m = asDisplayed(m)
	return RichTextWithNames(m.Text, messageEntities(m), name)
}

// messageEntities fills gaps in older messages without changing stored text or
// reinterpreting formatting: missing web links and standalone group mentions.
// Scan before expanding mentions so a contact name that looks like a domain
// never becomes a link.
func messageEntities(m model.Message) []model.Entity {
	links := textfmt.URLs(m.Text)
	ents := validEntities(m.Text, m.Entities)
	// Sorted intervals let us skip existing links and literal code in one pass.
	sort.SliceStable(ents, func(i, j int) bool { return ents[i].Offset < ents[j].Offset })
	out := make([]model.Entity, 0, len(ents)+len(links))
	i := 0
	for _, e := range ents {
		switch e.Type {
		case textfmt.URL, textfmt.Code, textfmt.Pre, textfmt.Mention:
			for i < len(links) && links[i].Offset < e.Offset+e.Length {
				if links[i].Offset+links[i].Length <= e.Offset {
					out = append(out, links[i])
				}
				i++
			}
		}
		out = append(out, e)
	}
	out = append(out, links[i:]...)
	out = synthesizeGroupMentions(m.Text, out)
	valid := out[:0]
	for _, e := range out {
		if e.Type == textfmt.URL {
			if e.Data == "" {
				e.Data = m.Text[e.Offset : e.Offset+e.Length]
			}
			if _, ok := OpenableLink(e.Data); !ok {
				continue
			}
		}
		valid = append(valid, e)
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].Offset < valid[j].Offset })
	if len(valid) == 0 {
		return nil
	}
	return valid
}

// HasMention reports whether ents mention someone (a Mention with a JID).
func HasMention(ents []model.Entity) bool {
	for _, e := range ents {
		if e.Type == textfmt.Mention && e.Data != "" {
			return true
		}
	}
	return false
}

// HasMentionText reports whether text and ents would render a mention,
// including a standalone group mention synthesized from raw text when no
// Mention entity was stored.
func HasMentionText(text string, ents []model.Entity) bool {
	for _, e := range synthesizeGroupMentions(text, validEntities(text, ents)) {
		if e.Type == textfmt.Mention && e.Data != "" {
			return true
		}
	}
	return false
}
