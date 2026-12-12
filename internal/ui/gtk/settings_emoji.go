package gtkui

// The composer side of "Replace text with emojis" (settings_emoji_table.go
// has the rules). A typed separator is noted in the buffer's insert-text
// handler with a mark before it (the buffer must not change inside the
// handler); the replacement runs from the main loop right after, as one
// user action, so Ctrl+Z restores the text smiley. Only single typed
// separators count: pastes, drafts and inserted mentions never trigger it.
// Enter also replaces a smiley that ends the text, just before the
// composer sends it (no separator follows a sent smiley).

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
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
func installEmojiReplace(h *Host) { attachEmojiReplace(h) }

// attachEmojiReplace connects a replacer to h's composer: the buffer's
// insert-text and, in the capture phase on the text view's parent (so it
// runs before the composer's own Enter handling), Enter. nil without a
// composer.
func attachEmojiReplace(h *Host) *emojiReplacer {
	v := h.ComposerView()
	if v == nil {
		return nil
	}
	r := &emojiReplacer{h: h, buf: v.Buffer(), post: hostPost(h)}
	r.buf.ConnectInsertText(r.inserted)
	if parent := gtk.BaseWidget(v).Parent(); parent != nil {
		keys := gtk.NewEventControllerKey()
		keys.SetPropagationPhase(gtk.PhaseCapture)
		keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
			if isEnterKey(keyval) {
				r.trailing()
			}
			return false // the composer handles Enter as usual
		})
		gtk.BaseWidget(parent).AddController(keys)
	}
	return r
}

// on reports whether replacement applies now: the setting is on and no
// input-method composition is running.
func (r *emojiReplacer) on() bool {
	if r.h.chat != nil && r.h.chat.input.preedit {
		return false
	}
	return r.h.Prefs().ReplaceTextWithEmojis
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
// or the text edited, meanwhile). Only the separator's line is read; the
// text before it only when a smiley matched (an open ```pre``` block).
func (r *emojiReplacer) apply(mark *gtk.TextMark) {
	if mark.Deleted() {
		return
	}
	at := r.buf.IterAtMark(mark)
	r.buf.DeleteMark(mark)
	if !r.h.Prefs().ReplaceTextWithEmojis {
		return
	}
	ls := at.Copy()
	ls.SetLineOffset(0)
	line := r.buf.Slice(ls, r.buf.IterAtOffset(at.Offset()+1), true)
	start, end, emoji, ok := emojiReplaceLine(line, len(line))
	if !ok || emojiReplacePre(r.buf.Slice(r.buf.StartIter(), ls, true)+line[:start]) {
		return
	}
	r.replace(ls.Offset(), line, start, end, emoji)
}

// trailing replaces a smiley that ends the text while the caret is at
// the end (Enter is about to send it). Main thread.
func (r *emojiReplacer) trailing() {
	end := r.buf.EndIter()
	if !r.on() || r.buf.IterAtMark(r.buf.GetInsert()).Offset() != end.Offset() {
		return
	}
	ls := end.Copy()
	ls.SetLineOffset(0)
	line := r.buf.Slice(ls, end, true)
	start, stop, emoji, ok := emojiReplaceTrailing(line)
	if !ok || emojiReplacePre(r.buf.Slice(r.buf.StartIter(), ls, true)+line[:start]) {
		return
	}
	r.replace(ls.Offset(), line, start, stop, emoji)
}

// replace swaps the byte range [start, end) of line, which begins at
// character offset base, for emoji in one user action.
func (r *emojiReplacer) replace(base int, line string, start, end int, emoji string) {
	cs, ce := emojiReplaceCharRange(line, start, end)
	r.editing = true
	r.buf.BeginUserAction()
	r.buf.Delete(r.buf.IterAtOffset(base+cs), r.buf.IterAtOffset(base+ce))
	r.buf.Insert(r.buf.IterAtOffset(base+cs), emoji)
	r.buf.EndUserAction()
	r.editing = false
}
