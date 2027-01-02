package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/view"
)

func TestSpanStyleKeyCoversAllAttributes(t *testing.T) {
	base := []view.AttrSpan{{Start: 0, End: 4}}
	st := textStyle{}
	k0 := spanStyleKey(base, st)

	cases := []struct {
		name  string
		spans []view.AttrSpan
		style textStyle
	}{
		{"bold", []view.AttrSpan{{Start: 0, End: 4, Bold: true}}, st},
		{"italic", []view.AttrSpan{{Start: 0, End: 4, Italic: true}}, st},
		{"strike", []view.AttrSpan{{Start: 0, End: 4, Strike: true}}, st},
		{"mono", []view.AttrSpan{{Start: 0, End: 4, Mono: true}}, st},
		{"link", []view.AttrSpan{{Start: 0, End: 4, Link: "https://x.io"}}, st},
		{"mention", []view.AttrSpan{{Start: 0, End: 4, Mention: "1@s.whatsapp.net"}}, st},
		{"quote", []view.AttrSpan{{Start: 0, End: 4, Quote: true}}, st},
		{"dark", base, textStyle{dark: true}},
		{"nohyphens", base, textStyle{noHyphens: true}},
		{"phlen", base, textStyle{phLen: 3}},
	}
	for _, c := range cases {
		if k := spanStyleKey(c.spans, c.style); k == k0 {
			t.Errorf("spanStyleKey did not change for %s", c.name)
		}
	}
}

// TestNewAttrListCacheFieldCollision is the regression for the key omitting
// Link/Mention/Quote: a plain span and a link span with identical offsets
// must not share a cached attribute list.
func TestNewAttrListCacheFieldCollision(t *testing.T) {
	plain := []view.AttrSpan{{Start: 0, End: 4}}
	linked := []view.AttrSpan{{Start: 0, End: 4, Link: "https://x.io"}}
	st := textStyle{}

	a := newAttrList(plain, st)
	b := newAttrList(plain, st)
	if a != b {
		t.Fatal("identical spans did not hit the cache")
	}
	linkList := newAttrList(linked, st)
	if linkList == a {
		t.Fatal("link span reused the plain span's attribute list (key collision)")
	}
}
