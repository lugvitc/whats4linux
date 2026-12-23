package gtkui

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// emojiSuggestMax caps the suggestions: the popup is a hint, the picker
// shows everything.
const emojiSuggestMax = 6

// emojiPopup is the ":query" suggestion list. Main-thread only.
type emojiPopup struct {
	*suggestPopup
	items []emojiSuggestion

	// onPick receives the chosen emoji.
	onPick func(s emojiSuggestion)
}

// emojiSuggestion is one row: the sequence it inserts (skin tone applied)
// and its English CLDR name.
type emojiSuggestion struct{ seq, name string }

// emojiSuggestions are the rows for the query, in h's skin tone.
func emojiSuggestions(h *Host, query string) []emojiSuggestion {
	found := emoji.Suggest(query, emojiSuggestMax)
	if len(found) == 0 {
		return nil
	}
	tone := emojiState(h).State().Tone
	out := make([]emojiSuggestion, len(found))
	for i, e := range found {
		out[i] = emojiSuggestion{e.WithTone(tone), e.Name}
	}
	return out
}

// newEmojiPopup creates the popup attached to parent.
func newEmojiPopup(parent gtk.Widgetter) *emojiPopup {
	p := &emojiPopup{suggestPopup: newSuggestPopup(parent)}
	setAccessibleLabel(p.popover, i18n.T("Emoji"))
	p.picked = func(i int) { p.onPick(p.items[i]) }
	return p
}

// show lists items (non-empty) at rect (see showAt).
func (p *emojiPopup) show(items []emojiSuggestion, rect gdk.Rectangle) {
	if !slices.Equal(p.items, items) {
		p.items = items
		p.setRows(len(items), func(i int) *gtk.ListBoxRow { return p.row(items[i]) })
	}
	p.showAt(rect)
}

// row is one suggestion: the emoji and its name.
func (p *emojiPopup) row(s emojiSuggestion) *gtk.ListBoxRow {
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	glyph := gtk.NewLabel(s.seq)
	glyph.AddCSSClass("emoji-suggest-char")
	box.Append(glyph)
	name := suggestNameLabel(s.name)
	name.SetHExpand(true)
	box.Append(name)
	row := suggestRow(box, s.name)
	setAccessibleLabel(row, s.name)
	return row
}
