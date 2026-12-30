package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/view"
)

func TestNewAttrListCache(t *testing.T) {
	spans := []view.AttrSpan{
		{Start: 0, End: 2, Bold: true, Italic: true, Strike: true, Mono: true},
		{Start: 3, End: 5, Link: "https://x.io"},
		{Start: 6, End: 8, Mention: "1@s.whatsapp.net"},
		{Start: 9, End: 10, Quote: true},
	}
	st := textStyle{phLen: 4, noHyphens: true}

	// First call builds a new list.
	l1 := newAttrList(spans, st)
	if l1 == nil {
		t.Fatal("newAttrList returned nil for spans with style")
	}
	if len(attrListCache) != 1 {
		t.Fatalf("attrListCache has %d entries, want 1", len(attrListCache))
	}

	// Second call with identical input returns the cached list (same pointer).
	l2 := newAttrList(spans, st)
	if l2 != l1 {
		t.Fatal("newAttrList returned a different list for identical input; cache miss")
	}

	// A different style must not hit the cache.
	l3 := newAttrList(spans, textStyle{dark: true})
	if l3 == l1 {
		t.Fatal("newAttrList returned cached list for different style")
	}

	// Different spans must not hit the cache.
	l4 := newAttrList(spans[:1], st)
	if l4 == l1 {
		t.Fatal("newAttrList returned cached list for different spans")
	}
}
