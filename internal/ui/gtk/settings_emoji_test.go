package gtkui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEmojiReplaceTable(t *testing.T) {
	if len(emojiReplaceTable) != 20 {
		t.Fatalf("%d entries", len(emojiReplaceTable))
	}
	for k, v := range emojiReplaceTable {
		if k == "" || strings.ContainsAny(k, " \t\n") || !utf8.ValidString(v) || v == "" {
			t.Errorf("bad entry %q -> %q", k, v)
		}
	}
}

func TestEmojiReplaceAt(t *testing.T) {
	// Every table entry, at the start of the text, after a space and after
	// a newline, with every separator.
	for key, want := range emojiReplaceTable {
		for _, sep := range []string{" ", "\n", ".", ",", "!", "?"} {
			for _, pre := range []string{"", "hi ", "line\n", "a\tb\t"} {
				text := pre + key + sep
				start, end, got, ok := emojiReplaceAt(text, len(text))
				if !ok || got != want || start != len(pre) || end != len(pre)+len(key) {
					t.Errorf("%q: (%d,%d,%q,%v), want (%d,%d,%q,true)", text, start, end, got, ok, len(pre), len(pre)+len(key), want)
				}
			}
		}
	}
	for _, c := range []struct {
		name, text string
		cursor     int // -1 = len(text)
		start, end int
		emoji      string
		ok         bool
	}{
		{"inside a word", "abc:) ", -1, 0, 0, "", false},
		{"followed by a word char", ":)x ", -1, 0, 0, "", false},
		{"inside backticks", "say `:) ", -1, 0, 0, "", false},
		{"after closed backticks", "say `x` :) ", -1, 8, 10, "🙂", true},
		{"inside a pre block", "```\n:) ", -1, 0, 0, "", false},
		{"after a pre block", "```x```\n:) ", -1, 8, 10, "🙂", true},
		{"pre fence then inline", "```a``` `:) ", -1, 0, 0, "", false},
		{"in a URL path", "https://x.y/:) ", -1, 0, 0, "", false},
		{"URL then smiley", "https://x.y :) ", -1, 12, 14, "🙂", true},
		{"mention-like", "@:) ", -1, 0, 0, "", false},
		{"multibyte before", "héllo 😀 <3 ", -1, 12, 14, "❤️", true},
		{"after nbsp", "x\u00a0:) ", -1, 3, 5, "🙂", true},
		{"cursor at 0", ":) ", 0, 0, 0, "", false},
		{"cursor negative", ":) ", -5, 0, 0, "", false},
		{"cursor past end", ":) ", 9, 0, 0, "", false},
		{"cursor mid-text", ":) xyz", 3, 0, 2, "🙂", true},
		{"not after a separator", ":)a", -1, 0, 0, "", false},
		{"separator alone", " ", -1, 0, 0, "", false},
		{"two separators", ":)  ", -1, 0, 0, "", false},
		{"empty", "", -1, 0, 0, "", false},
		{"tab is not a trigger", ":)\t", -1, 0, 0, "", false},
		{"heart break before heart", "</3 ", -1, 0, 3, "💔", true},
		{"case sensitive :d", ":d ", -1, 0, 0, "", false},
		{"invalid UTF-8 before", "\xff :) ", -1, 2, 4, "🙂", true},
		{"invalid UTF-8 token", "\xff:) ", -1, 0, 0, "", false},
		{"already an emoji", "🙂 ", -1, 0, 0, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			cur := c.cursor
			if cur == -1 {
				cur = len(c.text)
			}
			s, e, emoji, ok := emojiReplaceAt(c.text, cur)
			if ok != c.ok || (ok && (s != c.start || e != c.end || emoji != c.emoji)) {
				t.Fatalf("(%d,%d,%q,%v), want (%d,%d,%q,%v)", s, e, emoji, ok, c.start, c.end, c.emoji, c.ok)
			}
		})
	}
}

func TestEmojiReplaceInCode(t *testing.T) {
	for _, c := range []struct {
		prefix string
		want   bool
	}{
		{"", false}, {"`", true}, {"``", false}, {"```", true}, {"```\n``` ", false},
		{"a `b` c `", true}, {"```\nx\n", true}, {"`\n", false}, {"x\n`", true},
	} {
		if got := emojiReplaceInCode(c.prefix); got != c.want {
			t.Errorf("emojiReplaceInCode(%q) = %v, want %v", c.prefix, got, c.want)
		}
	}
}

func TestEmojiReplaceSeparator(t *testing.T) {
	for _, s := range []string{" ", "\n", ".", ",", "!", "?"} {
		if !emojiReplaceSeparator(s) {
			t.Errorf("%q not a separator", s)
		}
	}
	for _, s := range []string{"", "a", "\t", "  ", ":", ")", "。", "\u00a0", ". "} {
		if emojiReplaceSeparator(s) {
			t.Errorf("%q is a separator", s)
		}
	}
}

func TestEmojiReplaceCharRange(t *testing.T) {
	text := "é😀 :) "
	s, e, _, ok := emojiReplaceAt(text, len(text))
	if !ok {
		t.Fatal("no match")
	}
	cs, ce := emojiReplaceCharRange(text, s, e)
	if cs != 3 || ce != 5 {
		t.Fatalf("chars (%d,%d)", cs, ce)
	}
}

func TestEmojiReplaceLine(t *testing.T) {
	for _, c := range []struct {
		line       string
		start, end int
		ok         bool
	}{
		{"a :) ", 2, 4, true},
		{":)\n", 0, 2, true},
		{"x `:) ", 0, 0, false},
		{"```a``` :) ", 8, 10, true},
		{"```a``` `:) ", 0, 0, false},
		{"", 0, 0, false},
	} {
		s, e, _, ok := emojiReplaceLine(c.line, len(c.line))
		if ok != c.ok || (ok && (s != c.start || e != c.end)) {
			t.Errorf("emojiReplaceLine(%q) = (%d,%d,%v), want (%d,%d,%v)", c.line, s, e, ok, c.start, c.end, c.ok)
		}
	}
	if _, _, _, ok := emojiReplaceLine(":) ", 9); ok {
		t.Error("cursor past end")
	}
}

func TestEmojiReplaceTrailing(t *testing.T) {
	for _, c := range []struct {
		text       string
		start, end int
		emoji      string
		ok         bool
	}{
		{"ok :)", 3, 5, "🙂", true},
		{"(y)", 0, 3, "👍", true},
		{"line\n<3", 5, 7, "❤️", true},
		{"ok:)", 0, 0, "", false},
		{"`ok :)", 0, 0, "", false},
		{"```\nok :)", 0, 0, "", false},
		{"https://x.y/:)", 0, 0, "", false},
		{"@:)", 0, 0, "", false},
		{":) ", 0, 0, "", false}, // a separator already follows
		{"", 0, 0, "", false},
	} {
		s, e, emoji, ok := emojiReplaceTrailing(c.text)
		if ok != c.ok || (ok && (s != c.start || e != c.end || emoji != c.emoji)) {
			t.Errorf("emojiReplaceTrailing(%q) = (%d,%d,%q,%v), want (%d,%d,%q,%v)", c.text, s, e, emoji, ok, c.start, c.end, c.emoji, c.ok)
		}
	}
}
