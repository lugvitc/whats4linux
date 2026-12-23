package gtkui

import (
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

// The composer side of the ":" emoji suggestions (emojipopup.go). Only
// typing opens the list: it takes Enter, Tab, Up and Down, which moving the
// caret over a ":word", a restored draft, a paste or an undo must leave to
// the text and to Send.

func (k *composer) trackEmoji() {
	k.buf.NotifyProperty("cursor-position", func() {
		if k.quiet == 0 && k.emojiPop.visible() {
			k.refreshEmoji()
		}
	})
	// These edits have run by now, as if typed.
	k.buf.ConnectAfter("undo", k.dismissEmoji)
	k.buf.ConnectAfter("redo", k.dismissEmoji)
	k.buf.ConnectPasteDone(func(*gdk.Clipboard) { k.dismissEmoji() })
}

// emojiToken is the query of the ":query" token at the caret and the offset
// of its ':'.
func (k *composer) emojiToken() (query string, start int, ok bool) {
	caret := k.buf.IterAtMark(k.buf.GetInsert())
	from := caret.Copy()
	from.BackwardChars(view.EmojiQueryContext)
	query, ok = view.EmojiQuery(k.buf.Text(from, caret, false))
	return query, caret.Offset() - utf8.RuneCountInString(query) - 1, ok
}

// refreshEmoji shows, updates or hides the suggestions for the token at the
// caret.
func (k *composer) refreshEmoji() {
	query, start, ok := k.emojiToken()
	if !ok {
		k.emojiClosed = -1
	}
	if !ok || start == k.emojiClosed {
		k.emojiPop.hide()
		return
	}
	if k.emojiPop.visible() && query == k.emojiQuery && start == k.emojiStart {
		return // the caret move of the edit just handled
	}
	items := emojiSuggestions(k.c.host(), query)
	if len(items) == 0 || emojiReplaceInCode(k.buf.Text(k.buf.StartIter(), k.buf.IterAtOffset(start), false)) {
		k.emojiPop.hide()
		return
	}
	k.emojiQuery, k.emojiStart = query, start
	k.emojiPop.show(items, k.caretRect(start))
}

// dismissEmoji closes the suggestions and keeps them closed while the caret
// stays in the same token.
func (k *composer) dismissEmoji() {
	if _, start, ok := k.emojiToken(); ok {
		k.emojiClosed = start
	}
	k.emojiPop.hide()
}

// insertEmoji replaces the token at the caret, the rest of its word and its
// closing colon included, with s, in one undo step.
func (k *composer) insertEmoji(s emojiSuggestion) {
	_, start, ok := k.emojiToken()
	if !ok {
		return
	}
	end := k.buf.IterAtMark(k.buf.GetInsert())
	for view.IsEmojiQueryRune(rune(end.Char())) { // 0 at the end of the text
		end.ForwardChar()
	}
	if end.Char() == ':' {
		next := end.Copy()
		next.ForwardChar()
		if !view.IsEmojiQueryRune(rune(next.Char())) { // ":joy:tada": it starts the next token
			end = next
		}
	}
	k.quiet++
	k.buf.BeginUserAction()
	k.buf.Delete(k.buf.IterAtOffset(start), end)
	k.buf.Insert(k.buf.IterAtOffset(start), s.seq)
	k.buf.EndUserAction()
	k.quiet--
	emojiState(k.c.host()).Use(s.seq)
	k.sync()
	k.typing.keystroke(k.presenceChat())
	k.focus()
}
