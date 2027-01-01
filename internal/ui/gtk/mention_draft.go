package gtkui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Rune offsets match GtkTextBuffer. Only a selected range carries an ID,
// so identical names can mention different members in the same draft.
type draftMention struct {
	start, end int
	token      string
}

func (k *composer) trackMentions() {
	k.buf.ConnectInsertText(func(at *gtk.TextIter, text string, _ int) {
		if len(k.mentions) > 0 {
			k.moveMentions(at.Offset(), at.Offset(), utf8.RuneCountInString(text))
		}
	})
	k.buf.ConnectDeleteRange(func(start, end *gtk.TextIter) {
		if len(k.mentions) > 0 {
			k.moveMentions(start.Offset(), end.Offset(), 0)
		}
	})
}

// Edits before a mention shift it. Editing its name makes it ordinary text.
func (k *composer) moveMentions(start, end, inserted int) {
	delta := inserted - (end - start)
	kept := k.mentions[:0]
	for _, m := range k.mentions {
		switch {
		case end <= m.start:
			m.start += delta
			m.end += delta
		case start < m.end:
			k.buf.RemoveTag(k.mentionTag, k.buf.IterAtOffset(m.start), k.buf.IterAtOffset(m.end))
			continue
		}
		kept = append(kept, m)
	}
	k.mentions = kept
}

// text is the markup used for sending, comparing held sends and saving drafts.
func (k *composer) text() string {
	text := k.displayText()
	if len(k.mentions) == 0 {
		return text
	}
	rs := []rune(text)
	var b strings.Builder
	last := 0
	for _, m := range k.mentions {
		if m.start < last || m.end > len(rs) {
			continue
		}
		b.WriteString(string(rs[last:m.start]))
		b.WriteString(m.token)
		last = m.end
	}
	b.WriteString(string(rs[last:]))
	return b.String()
}

func (k *composer) markMention(start, end int, token string) {
	if k.mentionTag == nil {
		k.mentionTag = gtk.NewTextTag("mention")
		k.buf.TagTable().Add(k.mentionTag)
	}
	color := mentionColorLight
	if k.c != nil && k.c.Dark != nil && k.c.Dark() {
		color = mentionColorDark
	}
	k.mentionTag.SetObjectProperty("foreground", color)
	k.buf.ApplyTag(k.mentionTag, k.buf.IterAtOffset(start), k.buf.IterAtOffset(end))
	i, _ := slices.BinarySearchFunc(k.mentions, start, func(m draftMention, x int) int { return m.start - x })
	k.mentions = slices.Insert(k.mentions, i, draftMention{start, end, token})
}

// Replace only the active query, preserving other mentions, selection
// identities and the text following the caret.
func (k *composer) insertMention(m view.Member) {
	text, cursor := k.displayText(), k.cursor()
	if m.User() == "" {
		return
	}
	name := m.MentionLabel()
	start, end, label, pos := view.MentionEdit([]rune(text), cursor, name)
	first := start
	if strings.HasPrefix(label, " ") {
		first++
	}
	after := first + utf8.RuneCountInString(name)
	k.quiet++
	k.buf.BeginUserAction()
	k.buf.Delete(k.buf.IterAtOffset(start), k.buf.IterAtOffset(end))
	k.buf.Insert(k.buf.IterAtOffset(start), label)
	k.markMention(first, after, "@"+m.User())
	k.buf.PlaceCursor(k.buf.IterAtOffset(pos))
	k.buf.EndUserAction()
	k.quiet--
	k.sync()
	k.typing.keystroke(k.presenceChat())
	k.view.GrabFocus()
}

// A switched chat or a failed send restores canonical markup. Resolve
// tokens once from that group's members, never by matching display names.
func (k *composer) showDraftMentions() {
	if !k.restoreMentions || !k.members.loaded {
		return
	}
	k.restoreMentions = false
	names := make(map[string]view.Member, len(k.members.members))
	for _, m := range k.members.members {
		if u := m.User(); u != "" {
			names[u] = m
		}
	}
	rs := []rune(k.displayText())
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	k.quiet++
	defer func() { k.quiet-- }()
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i] != '@' || (i > 0 && word(rs[i-1])) {
			continue
		}
		end := i + 1
		if end+3 <= len(rs) && string(rs[end:end+3]) == "all" {
			end += 3
		} else {
			for end < len(rs) && rs[end] >= '0' && rs[end] <= '9' {
				end++
			}
		}
		if end < len(rs) && word(rs[end]) {
			continue
		}
		m, ok := names[string(rs[i+1:end])]
		if !ok {
			continue
		}
		if _, group := textfmt.MentionToken(string(rs[i:]), 0); group {
			continue // its ID may start with a member's number
		}
		label := m.MentionLabel()
		k.buf.Delete(k.buf.IterAtOffset(i), k.buf.IterAtOffset(end))
		k.buf.Insert(k.buf.IterAtOffset(i), label)
		k.markMention(i, i+utf8.RuneCountInString(label), string(rs[i:end]))
	}
}
