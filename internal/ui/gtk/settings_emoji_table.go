package gtkui

// "Replace text with emojis" (React ChatsSettingsScreen.tsx; on by
// default as in React): typing a separator after a text smiley turns the
// smiley into its emoji. Pure helpers; settings_emoji.go applies them to
// the composer.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// emojiReplaceTable maps text smileys to emoji.
var emojiReplaceTable = map[string]string{
	":)": "🙂", ":-)": "🙂", ":(": "🙁", ":-(": "🙁", ":D": "😀", ":-D": "😀", ";)": "😉", ";-)": "😉",
	":P": "😛", ":-P": "😛", ":p": "😛", ":O": "😮", ":o": "😮", ":*": "😘", ":'(": "😢", ":|": "😐",
	"<3": "❤️", "</3": "💔", "(y)": "👍", "(n)": "👎",
}

// emojiReplaceSeparator reports whether s, the text just typed, ends a
// smiley: one space, newline, '.', ',', '!' or '?'.
func emojiReplaceSeparator(s string) bool {
	return len(s) == 1 && strings.ContainsRune(" \n.,!?", rune(s[0]))
}

// emojiReplaceAt inspects text (UTF-8) with the cursor (a byte offset)
// just after a typed separator: when the token before the separator is a
// table key preceded by the start of the text or whitespace (so never
// inside a word, a URL or a mention) and not inside `code` or a ```pre```
// block, it returns the token's byte range and its emoji.
func emojiReplaceAt(text string, cursor int) (start, end int, emoji string, ok bool) {
	if cursor <= 0 || cursor > len(text) {
		return 0, 0, "", false
	}
	ls := strings.LastIndexByte(text[:cursor-1], '\n') + 1
	start, end, emoji, ok = emojiReplaceLine(text[ls:cursor], cursor-ls)
	if !ok || emojiReplacePre(text[:ls+start]) {
		return 0, 0, "", false
	}
	return ls + start, ls + end, emoji, true
}

// emojiReplaceLine is emojiReplaceAt within one line (the text from the
// start of the cursor's line): the token rule and inline `code`. A
// ```pre``` block opened on an earlier line is the caller's check
// (emojiReplacePre over the text before the token).
func emojiReplaceLine(line string, cursor int) (start, end int, emoji string, ok bool) {
	if cursor <= 0 || cursor > len(line) || !emojiReplaceSeparator(line[cursor-1:cursor]) {
		return 0, 0, "", false
	}
	end = cursor - 1
	start = end
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(line[:start])
		if unicode.IsSpace(r) {
			break
		}
		start -= size
	}
	emoji, found := emojiReplaceTable[line[start:end]]
	if !found || emojiReplaceInline(line[strings.LastIndexByte(line[:start], '\n')+1:start]) {
		return 0, 0, "", false
	}
	return start, end, emoji, true
}

// emojiReplaceTrailing is emojiReplaceAt for a smiley that ends text (the
// composer is sent with it: no separator follows).
func emojiReplaceTrailing(text string) (start, end int, emoji string, ok bool) {
	return emojiReplaceAt(text+" ", len(text)+1)
}

// emojiReplaceInCode reports whether text ending at prefix's end is
// inside a ```pre``` block or an inline `code` span.
func emojiReplaceInCode(prefix string) bool {
	return emojiReplacePre(prefix) || emojiReplaceInline(prefix[strings.LastIndexByte(prefix, '\n')+1:])
}

// emojiReplacePre reports an odd number of ``` fences in prefix: the
// text after it is inside a ```pre``` block.
func emojiReplacePre(prefix string) bool { return strings.Count(prefix, "```")%2 == 1 }

// emojiReplaceInline reports an odd number of backticks other than
// fences in line (the start of a line): the text after it is inside an
// inline `code` span.
func emojiReplaceInline(line string) bool {
	return strings.Count(strings.ReplaceAll(line, "```", ""), "`")%2 == 1
}

// emojiReplaceCharRange converts the byte range [start, end) of text to
// character (rune) offsets, as GtkTextBuffer counts them.
func emojiReplaceCharRange(text string, start, end int) (int, int) {
	s := utf8.RuneCountInString(text[:start])
	return s, s + utf8.RuneCountInString(text[start:end])
}
