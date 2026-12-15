package gtkui

import (
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestKeyLink(t *testing.T) {
	text, ents := textfmt.Parse("héllo https://a.example then https://b.example", nil)
	spans := view.PangoAttrs(text, ents)
	aStart := strings.Index(text, "https://a")
	aChars := len([]rune(text[:aStart]))
	// Cursor (in characters) on the first link.
	if got := keyLink(text, spans, aChars+2); got != "https://a.example" {
		t.Fatalf("cursor on link: %q", got)
	}
	// Cursor elsewhere with two links: nothing.
	if got := keyLink(text, spans, 0); got != "" {
		t.Fatalf("two links, cursor off: %q", got)
	}
	// One link: Enter anywhere opens it.
	one, oneEnts := textfmt.Parse("only https://one.example here", nil)
	if got := keyLink(one, view.PangoAttrs(one, oneEnts), 0); got != "https://one.example" {
		t.Fatalf("single link: %q", got)
	}
	if keyLink("plain", nil, 3) != "" {
		t.Fatal("no links")
	}
}

func TestCharToByte(t *testing.T) {
	for _, tc := range []struct {
		s     string
		chars int
		want  int
	}{
		{"héllo", 0, 0}, {"héllo", 2, 3}, {"héllo", 5, 6}, {"héllo", 99, 6}, {"héllo", -1, 0}, {"", 3, 0},
	} {
		if got := charToByte(tc.s, tc.chars); got != tc.want {
			t.Errorf("charToByte(%q, %d) = %d, want %d", tc.s, tc.chars, got, tc.want)
		}
	}
}

func TestLinkMenuItems(t *testing.T) {
	if linkMenuItems(nil) != nil {
		t.Fatal("items without links")
	}
	one := []view.AttrSpan{{Start: 0, End: 3, Link: "https://x.io"}, {Start: 5, End: 8, Link: "https://x.io"}}
	if got := linkMenuItems(one); len(got) != 1 || got[0] != (linkMenuItem{"Open link", "https://x.io"}) {
		t.Fatalf("one link %+v", got)
	}
	var many []view.AttrSpan
	for i := range 7 {
		l := "http://site" + string(rune('a'+i)) + ".example/" + strings.Repeat("p", 60)
		many = append(many, view.AttrSpan{Start: i * 2, End: i*2 + 1, Link: l})
	}
	got := linkMenuItems(many)
	if len(got) != maxMenuLinks {
		t.Fatalf("%d items", len(got))
	}
	if !strings.HasPrefix(got[0].label, "Open sitea.example/") || !strings.HasSuffix(got[0].label, "…") ||
		len([]rune(strings.TrimPrefix(got[0].label, "Open "))) != menuLinkChars || got[0].link != many[0].Link {
		t.Fatalf("item %+v", got[0])
	}
	if !slices.Equal(uniqueLinks(append(one, many[0])), []string{"https://x.io", many[0].Link}) {
		t.Fatal("uniqueLinks")
	}
	if shortLink("https://a.io") != "a.io" || shortLink("ftp://a.io") != "ftp://a.io" || shortLink("https://") != "https://" {
		t.Fatal("shortLink")
	}
}

func TestHistorySyncText(t *testing.T) {
	for p, want := range map[int]string{-1: "", 0: "", 1: "Syncing chat history… 1%", 99: "Syncing chat history… 99%", 100: "", 150: ""} {
		if got := historySyncText(p); got != want {
			t.Errorf("historySyncText(%d) = %q", p, got)
		}
	}
}

func TestMentionTargets(t *testing.T) {
	text, ents := textfmt.Parse("👋 @123 and @456", []string{"123@s.whatsapp.net", "456@lid"})
	shown, spans := view.RichTextWithNames(text, ents, func(string) (string, bool) { return "Sam Lee", true })
	for _, tc := range []struct {
		offset int
		want   string
	}{{0, ""}, {strings.Index(shown, "Lee"), "123@s.whatsapp.net"}, {strings.Index(shown, "and"), ""}, {strings.LastIndex(shown, "Sam"), "456@lid"}} {
		target := targetAt(spans, tc.offset)
		if target.jid != tc.want || target.url != "" {
			t.Errorf("target %d in %q: %+v", tc.offset, shown, target)
		}
	}
}
