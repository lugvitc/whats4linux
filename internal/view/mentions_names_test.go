package view

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func mnNames(m map[string]string) NameFunc {
	return func(jid string) (string, bool) {
		n, ok := m[jid]
		return n, ok
	}
}

// spanText returns the text each span covers, with its mention JID or link.
func mnSpanTexts(text string, spans []AttrSpan) []string {
	var out []string
	for _, sp := range spans {
		tag := ""
		switch {
		case sp.Mention != "":
			tag = "M:" + sp.Mention
		case sp.Link != "":
			tag = "L:" + sp.Link
		case sp.Bold:
			tag = "B"
		case sp.Italic:
			tag = "I"
		}
		out = append(out, text[sp.Start:sp.End]+"|"+tag)
	}
	return out
}

func TestRichTextWithNames(t *testing.T) {
	const (
		ravi  = "919800000001@s.whatsapp.net"
		anaya = "919800000002@s.whatsapp.net"
		lid   = "4455@lid"
	)
	names := mnNames(map[string]string{ravi: "Ravi", anaya: "अनन्या शर्मा 🌸"})

	// Shorter name, longer multi-byte name, an unknown number; entities
	// before, between and after the mentions move with the text.
	markup := "*hi* @919800000001 and @919800000002, ask @4455 _now_ https://x.io"
	text, ents := textfmt.Parse(markup, []string{ravi, anaya, lid})
	got, spans := RichTextWithNames(text, ents, names)
	want := "hi @Ravi and @अनन्या शर्मा 🌸, ask @4455 now https://x.io"
	if got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	gotSpans := strings.Join(mnSpanTexts(got, spans), " / ")
	wantSpans := "hi|B / @Ravi|M:" + ravi + " / @अनन्या शर्मा 🌸|M:" + anaya + " / @4455|M:" + lid +
		" / now|I / https://x.io|L:https://x.io"
	if gotSpans != wantSpans {
		t.Fatalf("spans\n got %s\nwant %s", gotSpans, wantSpans)
	}

	// Bold around a mention grows with it; a boundary inside the mention
	// snaps to its edges.
	text = "x @919800000001 y"
	ents = []model.Entity{
		ent(textfmt.Bold, 0, len(text)),
		ent(textfmt.Mention, 2, 13, ravi),
		ent(textfmt.Italic, 5, 12), // starts inside the mention, ends at the end
		ent(textfmt.Strike, 0, 6),  // ends inside the mention
	}
	got, spans = RichTextWithNames(text, ents, names)
	if got != "x @Ravi y" {
		t.Fatalf("nested text %q", got)
	}
	for _, sp := range spans {
		if !sp.Bold {
			t.Errorf("span %+v lost bold", sp)
		}
	}
	// Italic now starts at the mention's start, strike ends at its end.
	var italicStart, strikeEnd = -1, -1
	for _, sp := range spans {
		if sp.Italic && italicStart < 0 {
			italicStart = sp.Start
		}
		if sp.Strike {
			strikeEnd = sp.End
		}
	}
	if italicStart != 2 || strikeEnd != len("x @Ravi") {
		t.Fatalf("snap: italic from %d, strike to %d (%+v)", italicStart, strikeEnd, spans)
	}
}

func TestRichTextWithNamesEdgeCases(t *testing.T) {
	const ravi = "919800000001@s.whatsapp.net"
	text := "@919800000001 hi"
	ents := []model.Entity{ent(textfmt.Mention, 0, 13, ravi)}

	// nil name: unchanged (RichText).
	if got, _ := RichTextWithNames(text, ents, nil); got != text {
		t.Fatalf("nil names %q", got)
	}
	// No mentions: unchanged.
	if got, _ := RichTextWithNames("plain *x*", nil, mnNames(nil)); got != "plain *x*" {
		t.Fatalf("no mentions %q", got)
	}
	// A mention without data keeps its text.
	if got, sp := RichTextWithNames("@123 x", []model.Entity{ent(textfmt.Mention, 0, 4)}, mnNames(nil)); got != "@123 x" || len(sp) != 1 {
		t.Fatalf("no data %q %+v", got, sp)
	}
	// Known-but-empty name and whitespace names fall back to the number;
	// newlines in names are flattened; device suffix is dropped.
	for _, tc := range []struct {
		name  string
		known bool
		jid   string
		want  string
	}{
		{"", true, ravi, "@919800000001 hi"},
		{"   ", true, ravi, "@919800000001 hi"},
		{"A\nB", true, ravi, "@A B hi"},
		{"", false, "919800000001:7@s.whatsapp.net", "@919800000001 hi"},
		{"", false, "@s.whatsapp.net", "@919800000001 hi"}, // no user part: original kept
	} {
		e := []model.Entity{ent(textfmt.Mention, 0, 13, tc.jid)}
		nf := func(string) (string, bool) { return tc.name, tc.known }
		if got, _ := RichTextWithNames(text, e, nf); got != tc.want {
			t.Errorf("name %q/%v jid %q: %q, want %q", tc.name, tc.known, tc.jid, got, tc.want)
		}
	}
	// Overlapping mentions: the second is skipped; invalid entities dropped.
	ov := []model.Entity{ent(textfmt.Mention, 0, 13, ravi), ent(textfmt.Mention, 5, 4, "1@s.whatsapp.net"),
		ent(textfmt.Bold, 50, 3)}
	if got, sp := RichTextWithNames(text, ov, mnNames(map[string]string{ravi: "R"})); got != "@R hi" || len(sp) != 1 {
		t.Fatalf("overlap %q %+v", got, sp)
	}
	// Overlong names are cut on a rune boundary.
	long := strings.Repeat("é", 300)
	got, _ := RichTextWithNames(text, ents, mnNames(map[string]string{ravi: long}))
	if !strings.HasPrefix(got, "@é") || !strings.HasSuffix(got, "… hi") || len(got) > maxMentionName+20 {
		t.Fatalf("long name %d bytes", len(got))
	}
	// Invalid UTF-8 in a name is replaced.
	got, _ = RichTextWithNames(text, ents, mnNames(map[string]string{ravi: "a\xffb"}))
	if got != "@a�b hi" {
		t.Fatalf("invalid utf8 %q", got)
	}
	// A Pre block after a mention is still trimmed with shifted offsets.
	pre := "@919800000001\n```\ncode\n```"
	ptext, pents := textfmt.Parse(pre, []string{ravi})
	got, sp := RichTextWithNames(ptext, pents, mnNames(map[string]string{ravi: "Ravi Kumar"}))
	if !strings.HasPrefix(got, "@Ravi Kumar\n") || !strings.Contains(got, "code") {
		t.Fatalf("pre %q", got)
	}
	for _, s := range sp {
		if s.Mono && got[s.Start:s.End] != "code" {
			t.Fatalf("pre span covers %q", got[s.Start:s.End])
		}
	}
}

func TestCutNameUTF8(t *testing.T) {
	if cutNameUTF8("abc", 5) != "abc" || cutNameUTF8("héllo", 2) != "h" || cutNameUTF8("héllo", 3) != "hé" {
		t.Fatal("cutNameUTF8")
	}
}

func TestBubbleRichWithNames(t *testing.T) {
	const ravi = "919800000001@s.whatsapp.net"
	names := mnNames(map[string]string{ravi: "Ravi"})
	text, ents := textfmt.Parse("hey @919800000001", []string{ravi})
	m := model.Message{Kind: model.KindText, Text: text, Entities: ents}
	if got, sp, ph := BubbleRichWithNames(m, names); got != "hey @Ravi" || ph != 0 || len(sp) != 1 || sp[0].Start != 4 {
		t.Fatalf("text %q %+v %d", got, sp, ph)
	}
	m.Kind = model.KindImage
	got, sp, ph := BubbleRichWithNames(m, names)
	if got != "📷 Photo\nhey @Ravi" || ph != len("📷 Photo") || len(sp) != 1 || got[sp[0].Start:sp[0].End] != "@Ravi" {
		t.Fatalf("caption %q %+v %d", got, sp, ph)
	}
	m.Text, m.Entities = "", nil
	if got, sp, ph := BubbleRichWithNames(m, names); got != "📷 Photo" || sp != nil || ph != len(got) {
		t.Fatalf("no caption %q", got)
	}
	m.Deleted = true
	if got, _, _ := BubbleRichWithNames(m, names); got != deletedText {
		t.Fatalf("deleted %q", got)
	}
}
