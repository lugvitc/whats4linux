package view

import (
	"slices"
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
	Bullet     bool   // "- " / "* " list item (marker rendered as a bullet)
	Numbered   bool   // "1. " list item
}

func (s AttrSpan) sameStyle(o AttrSpan) bool {
	return s.Bold == o.Bold && s.Italic == o.Italic && s.Strike == o.Strike && s.Mono == o.Mono &&
		s.Link == o.Link && s.Mention == o.Mention && s.Quote == o.Quote && s.Bullet == o.Bullet && s.Numbered == o.Numbered
}

func (s AttrSpan) styled() bool {
	return s.Bold || s.Italic || s.Strike || s.Mono || s.Link != "" || s.Mention != "" || s.Quote || s.Bullet || s.Numbered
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
	case textfmt.BulletItem:
		sp.Bullet = true
	case textfmt.NumberedItem:
		sp.Numbered = true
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
// is kept. Bullet list markers ("- " / "* ") are rendered as "• ". Entities
// are shifted to match, then PangoAttrs styles the result.
func RichText(text string, ents []model.Entity) (string, []AttrSpan) {
	ents = validEntities(text, ents)
	drop := map[int]bool{}
	repl := map[int]string{}
	for _, e := range ents {
		switch e.Type {
		case textfmt.Pre:
			end := e.Offset + e.Length
			lineStart := e.Offset == 0 || text[e.Offset-1] == '\n'
			lineEnd := end == len(text) || text[end] == '\n'
			if text[e.Offset] == '\n' && lineStart {
				drop[e.Offset] = true
			}
			if end-1 > e.Offset && text[end-1] == '\n' && lineEnd {
				drop[end-1] = true
			}
		case textfmt.BulletItem:
			// Replace "- " or "* " marker with "• ".
			if e.Offset+2 <= len(text) && (text[e.Offset:e.Offset+2] == "- " || text[e.Offset:e.Offset+2] == "* ") {
				repl[e.Offset] = "• "
				drop[e.Offset] = true
				drop[e.Offset+1] = true
			}
		}
	}
	if len(drop) == 0 && len(repl) == 0 {
		return text, PangoAttrs(text, ents)
	}
	out, shift := rewriteBytes(text, drop, repl)
	moved := make([]model.Entity, 0, len(ents))
	for _, e := range ents {
		s, en := shift(e.Offset), shift(e.Offset+e.Length)
		if en > s {
			moved = append(moved, model.Entity{Type: e.Type, Offset: s, Length: en - s, Data: e.Data})
		}
	}
	return out, PangoAttrs(out, moved)
}

// rewriteBytes deletes byte positions in drop from s and inserts repl[old]
// at that old offset (after dropping it). It returns the new string plus a
// function mapping an old offset to its new offset.
func rewriteBytes(s string, drop map[int]bool, repl map[int]string) (string, func(int) int) {
	extra := 0
	for _, r := range repl {
		extra += len(r)
	}
	var b strings.Builder
	b.Grow(len(s) + extra)
	newPos := make([]int, len(s)+1)
	n := 0
	for i := 0; i < len(s); i++ {
		newPos[i] = n
		if r, ok := repl[i]; ok {
			b.WriteString(r)
			n += len(r)
		}
		if !drop[i] {
			b.WriteByte(s[i])
			n++
		}
	}
	newPos[len(s)] = n
	return b.String(), func(i int) int {
		if i < 0 {
			return 0
		}
		if i >= len(newPos) {
			return n
		}
		return newPos[i]
	}
}

// removeBytes deletes the byte positions in drop from s and returns the new
// string plus a function mapping an old offset to its new offset.
func removeBytes(s string, drop map[int]bool) (string, func(int) int) {
	return rewriteBytes(s, drop, nil)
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

// mentionRepl swaps text[a:b) for a string of length n, which starts at byte
// at of the new text.
type mentionRepl struct{ a, b, n, at int }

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
	ents = groupMentions(text, validEntities(text, ents))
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
		if name == nil && !MentionGroup(m.Data) {
			continue // nil names keep user mentions as sent
		}
		shown := mentionShown(m.Data, orSentName(name, sent[m.Offset]))
		if shown == "" {
			continue
		}
		b.WriteString(text[pos:m.Offset])
		reps = append(reps, mentionRepl{a: m.Offset, b: m.Offset + m.Length, n: len(shown), at: b.Len()})
		b.WriteString(shown)
		pos = m.Offset + m.Length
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

// groupMentions returns ents with one Mention for every group token of text
// ("@<group ID>@g.us") outside code and links. Messages stored before the
// parser knew these tokens have none there, or one that covers the digits
// only. The result is for showing; it is never stored or sent.
func groupMentions(text string, ents []model.Entity) []model.Entity {
	if !strings.Contains(text, "@"+groupServer) {
		return ents
	}
	var tokens []model.Entity
	for i := 0; i < len(text); i++ {
		if text[i] != '@' {
			continue
		}
		if end, group := textfmt.MentionToken(text, i); group {
			tokens = append(tokens, model.Entity{Type: textfmt.Mention, Offset: i, Length: end - i, Data: text[i+1 : end]})
			i = end - 1
		}
	}
	if len(tokens) == 0 {
		return ents
	}
	literal := textfmt.URLs(text)
	for _, e := range ents {
		if e.Type == textfmt.URL || e.Type == textfmt.Code || e.Type == textfmt.Pre {
			literal = append(literal, e)
		}
	}
	tokens = slices.DeleteFunc(tokens, overlapping(literal))
	replaced := overlapping(tokens)
	out := make([]model.Entity, 0, len(ents)+len(tokens))
	for _, e := range ents {
		if e.Type != textfmt.Mention || !replaced(e) {
			out = append(out, e)
		}
	}
	return append(out, tokens...)
}

// overlapping sorts ents and returns a check for entities that share text
// with one of them. The sender picks how many there are on both sides, so the
// check is a binary search.
func overlapping(ents []model.Entity) func(model.Entity) bool {
	sort.Slice(ents, func(i, j int) bool { return ents[i].Offset < ents[j].Offset })
	ends := make([]int, len(ents)) // furthest end so far
	for i, e := range ents {
		ends[i] = e.Offset + e.Length
		if i > 0 {
			ends[i] = max(ends[i], ends[i-1])
		}
	}
	return func(e model.Entity) bool {
		n := sort.Search(len(ents), func(i int) bool { return ents[i].Offset >= e.Offset+e.Length })
		return n > 0 && ends[n-1] > e.Offset
	}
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
	n := sort.Search(len(reps), func(i int) bool { return reps[i].a >= x })
	if n == 0 {
		return x
	}
	switch r := reps[n-1]; {
	case x >= r.b:
		return r.at + r.n + x - r.b
	case isEnd:
		return r.at + r.n
	default:
		return r.at
	}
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
// reinterpreting formatting. Scan before expanding mentions so a contact name
// that looks like a domain never becomes a link.
func messageEntities(m model.Message) []model.Entity {
	links := textfmt.URLs(m.Text)
	if len(links) == 0 {
		hasURL := false
		for _, e := range m.Entities {
			if e.Type == textfmt.URL {
				hasURL = true
				break
			}
		}
		if !hasURL {
			return m.Entities
		}
	}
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

// HasMentionText is HasMention for a message as it is shown: it also counts
// a group token of text that has no entity.
func HasMentionText(text string, ents []model.Entity) bool {
	return HasMention(groupMentions(text, ents))
}
