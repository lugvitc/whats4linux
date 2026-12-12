package gtkui

// The composer side of "Replace text with emojis" (settings_emoji_table.go
// has the rules). A typed separator is noted in the buffer's insert-text
// handler with a mark before it (the buffer must not change inside the
// handler); the replacement runs from the main loop right after, as one
// user action, so Ctrl+Z restores the text smiley. Only single typed
// separators count: pastes, drafts and inserted mentions never trigger it.

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func init() { registerStartup("emoji-replace", installEmojiReplace) }

// emojiReplacer watches one composer buffer. Main thread only.
type emojiReplacer struct {
	h       *Host
	buf     *gtk.TextBuffer
	post    func(func())
	editing bool // our own replacement is being applied
}

// installEmojiReplace attaches the replacer to the composer (startup).
func installEmojiReplace(h *Host) {
	v := h.ComposerView()
	if v == nil {
		return
	}
	r := &emojiReplacer{h: h, buf: v.Buffer(), post: hostPost(h)}
	r.buf.ConnectInsertText(r.inserted)
}

// inserted runs before text is inserted at loc: a lone separator typed
// while the setting is on schedules apply with a mark at loc.
func (r *emojiReplacer) inserted(loc *gtk.TextIter, text string, _ int) {
	if r.editing || !emojiReplaceSeparator(text) || !r.h.Prefs().ReplaceTextWithEmojis {
		return
	}
	mark := r.buf.CreateMark("", loc, true) // stays before the separator
	r.post(func() { r.apply(mark) })
}

// apply replaces the smiley before the separator that follows mark, if
// the text still calls for it (the setting may have been switched off,
// or the text edited, meanwhile).
func (r *emojiReplacer) apply(mark *gtk.TextMark) {
	if mark.Deleted() {
		return
	}
	at := r.buf.IterAtMark(mark)
	r.buf.DeleteMark(mark)
	if !r.h.Prefs().ReplaceTextWithEmojis {
		return
	}
	prefix := r.buf.Slice(r.buf.StartIter(), r.buf.IterAtOffset(at.Offset()+1), true)
	start, end, emoji, ok := emojiReplaceAt(prefix, len(prefix))
	if !ok {
		return
	}
	cs, ce := emojiReplaceCharRange(prefix, start, end)
	r.editing = true
	r.buf.BeginUserAction()
	r.buf.Delete(r.buf.IterAtOffset(cs), r.buf.IterAtOffset(ce))
	r.buf.Insert(r.buf.IterAtOffset(cs), emoji)
	r.buf.EndUserAction()
	r.editing = false
}
