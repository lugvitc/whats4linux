package view

import (
	"strings"
	"testing"
)

func TestEmojiQuery(t *testing.T) {
	cases := []struct {
		text   string
		cursor int
		query  string
		start  int
		ok     bool
	}{
		{"hi :hea", 7, "hea", 3, true},
		{":heart_eyes:", 11, "heart_eyes", 0, true}, // caret before the closing colon
		{":heart_eyes:", 12, "", 0, false},          // a closed token is not a query
		{"a :+1", 5, "+1", 2, true},
		{"12:30", 5, "30", 2, false},     // a time
		{"https://x", 9, "", 0, false},   // a URL
		{"(", 1, "", 0, false},           // no colon
		{":", 1, "", 0, false},           // empty query
		{"x:y", 3, "y", 1, false},        // colon glued to a word
		{"(:smile", 7, "smile", 1, true}, // after an opening bracket
		{"\n:wave", 6, "wave", 1, true},  // after a newline
		{"hi :", 4, "", 0, false},        // nothing typed yet
	}
	for _, c := range cases {
		q, s, ok := EmojiQuery(c.text, c.cursor)
		if ok != c.ok || (ok && (q != c.query || s != c.start)) {
			t.Errorf("EmojiQuery(%q, %d) = %q, %d, %v; want %q, %d, %v", c.text, c.cursor, q, s, ok, c.query, c.start, c.ok)
		}
	}
	// Out-of-range cursors are clamped, never panicking.
	for _, cur := range []int{-5, 0, 100} {
		EmojiQuery(":smile", cur)
	}
	// The scan is bounded: a long run of letters after ':' is not a token.
	long := ":" + strings.Repeat("a", MaxEmojiQuery+5)
	if _, _, ok := EmojiQuery(long, len([]rune(long))); ok {
		t.Error("over-long query accepted")
	}
}
