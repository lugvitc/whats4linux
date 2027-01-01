package view

import (
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestMentionGroup(t *testing.T) {
	for _, jid := range []string{"123@g.us", "12036336714014632@g.us", "919800000001-1500000000@g.us"} {
		if !MentionGroup(jid) {
			t.Errorf("MentionGroup(%q) = false", jid)
		}
	}
	for _, jid := range []string{"", "123@s.whatsapp.net", "123@lid", "123:5@g.us", "123.0:2@g.us",
		"@g.us", "abc@g.us", "123@g.usx", "g.us", "123@hosted.lid"} {
		if MentionGroup(jid) {
			t.Errorf("MentionGroup(%q) = true", jid)
		}
	}
	// MentionUser stays user-only.
	if got := MentionUser("123@g.us"); got != "" {
		t.Fatalf("MentionUser(group) = %q", got)
	}
}

func TestRichTextWithNamesGroupMention(t *testing.T) {
	const (
		group = "12036336714014632@g.us"
		ravi  = "919800000001@s.whatsapp.net"
	)
	groupTok := "@" + group
	names := mnNames(map[string]string{group: "casual@LUGVITC", ravi: "Ravi"})
	markup := "*hi* " + groupTok + " and @919800000001 _now_"
	text, ents := textfmt.Parse(markup, []string{group, ravi})

	got, spans := RichTextWithNames(text, ents, names)
	if want := "hi @casual@LUGVITC and @Ravi now"; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	if strings.Contains(got, "@g.us") {
		t.Fatalf("group suffix leaked: %q", got)
	}
	gotSpans := strings.Join(mnSpanTexts(got, spans), " / ")
	wantSpans := "hi|B / @casual@LUGVITC|M:" + group + " / @Ravi|M:" + ravi + " / now|I"
	if gotSpans != wantSpans {
		t.Fatalf("spans\n got %s\nwant %s", gotSpans, wantSpans)
	}
	found := false
	for _, sp := range spans {
		if sp.Mention == group {
			found = true
			if got[sp.Start:sp.End] != "@casual@LUGVITC" {
				t.Fatalf("group span covers %q", got[sp.Start:sp.End])
			}
		}
	}
	if !found {
		t.Fatalf("no group mention span: %+v", spans)
	}

	// Unknown group name falls back to the group's digits, never the suffix;
	// the following user mention and italic still shift correctly.
	got, spans = RichTextWithNames(text, ents, mnNames(nil))
	if want := "hi @12036336714014632 and @919800000001 now"; got != want {
		t.Fatalf("fallback %q, want %q", got, want)
	}
	if strings.Contains(got, "@g.us") {
		t.Fatalf("group suffix leaked in fallback: %q", got)
	}
	for _, sp := range spans {
		if sp.Mention == group && got[sp.Start:sp.End] != "@12036336714014632" {
			t.Fatalf("group fallback span covers %q", got[sp.Start:sp.End])
		}
	}
}

func TestGroupMentionStandaloneAndNilNames(t *testing.T) {
	const group = "12036336714014632@g.us"
	groupTok := "@" + group
	text, ents := textfmt.Parse(groupTok+" hi", nil)
	if text != groupTok+" hi" || len(ents) != 1 || ents[0].Data != group {
		t.Fatalf("standalone parse: %q %+v", text, ents)
	}
	for _, tc := range []struct {
		name string
		nf   NameFunc
		want string
	}{
		{"resolved", mnNames(map[string]string{group: "LUGVITC"}), "@LUGVITC hi"},
		{"unknown", mnNames(nil), "@12036336714014632 hi"},
		{"nil NameFunc", nil, "@12036336714014632 hi"},
	} {
		got, spans := RichTextWithNames(text, ents, tc.nf)
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if strings.Contains(got, "@g.us") {
			t.Errorf("%s: group suffix leaked: %q", tc.name, got)
		}
		if len(spans) != 1 || spans[0].Mention != group || got[spans[0].Start:spans[0].End] != strings.TrimSuffix(tc.want, " hi") {
			t.Errorf("%s: spans %+v in %q", tc.name, spans, got)
		}
	}
	// Previews also drop the suffix when no name resolver is available.
	c := model.Chat{ID: "g@g.us", Kind: model.ChatGroup, LastMessage: text, LastEntities: ents, LastSender: "Kavya"}
	for _, tc := range []struct {
		name string
		nf   NameFunc
		want string
	}{
		{"preview resolved", mnNames(map[string]string{group: "LUGVITC"}), "Kavya: @LUGVITC hi"},
		{"preview raw fallback", nil, "Kavya: @12036336714014632 hi"},
	} {
		got, _ := PreviewRichWithNames(c, tc.nf)
		if got != tc.want || strings.Contains(got, "@g.us") {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestGroupMentionNameSanitized(t *testing.T) {
	const group = "777@g.us"
	text, ents := textfmt.Parse("@"+group+" hi", []string{group})
	for _, tc := range []struct {
		name  string
		known bool
		want  string
	}{
		{"Group Name", true, "@Group Name hi"},
		{"", true, "@777 hi"},
		{"   ", true, "@777 hi"},
		{"A\nB", true, "@A B hi"},
		{"A\rB", true, "@A B hi"},
		{"a\xffb", true, "@a\uFFFDb hi"},
		{"\u202Eabc", true, "@abc hi"},
		{"שלום", true, "@\u2068שלום\u2069 hi"},
	} {
		nf := func(string) (string, bool) { return tc.name, tc.known }
		got, spans := RichTextWithNames(text, ents, nf)
		if got != tc.want {
			t.Errorf("name %q: %q, want %q", tc.name, got, tc.want)
		}
		if strings.Contains(got, "@g.us") {
			t.Errorf("name %q: group suffix leaked: %q", tc.name, got)
		}
		wantMention := strings.TrimSuffix(tc.want, " hi")
		if len(spans) != 1 || spans[0].Start != 0 || spans[0].End != len(wantMention) ||
			got[spans[0].Start:spans[0].End] != wantMention || spans[0].Mention != group {
			t.Errorf("name %q: spans %+v in %q", tc.name, spans, got)
		}
	}
	long := strings.Repeat("é", 300)
	got, spans := RichTextWithNames(text, ents, mnNames(map[string]string{group: long}))
	wantMention := strings.TrimSuffix(got, " hi")
	if !strings.HasPrefix(got, "@é") || !strings.HasSuffix(got, "… hi") || len(wantMention) > 1+maxMentionName+len("…") {
		t.Fatalf("long name %d bytes: %q", len(got), got)
	}
	if strings.Contains(got, "@g.us") {
		t.Fatalf("long name leaked suffix: %q", got)
	}
	if len(spans) != 1 || spans[0].Mention != group || got[spans[0].Start:spans[0].End] != wantMention {
		t.Fatalf("long name spans %+v in %q", spans, got)
	}
}

func TestGroupMentionSpanOffsets(t *testing.T) {
	text := "x @123@g.us and @456"
	ents := []model.Entity{
		ent(textfmt.Mention, 2, len("@123@g.us"), "123@g.us"),
		ent(textfmt.Mention, 2+len("@123@g.us")+len(" and "), 4, "456@lid"),
	}
	names := mnNames(map[string]string{"123@g.us": "G", "456@lid": "B"})
	got, spans := RichTextWithNames(text, ents, names)
	if got != "x @G and @B" {
		t.Fatalf("text %q", got)
	}
	spansEqual(t, spans, []AttrSpan{
		{Start: 2, End: 4, Mention: "123@g.us"},
		{Start: 9, End: 11, Mention: "456@lid"},
	})

	text = "x @123@g.us y"
	ents = []model.Entity{
		ent(textfmt.Mention, 2, len("@123@g.us"), "123@g.us"),
		ent(textfmt.Italic, 2+len("@123@g.us")+1, 1),
	}
	got, spans = RichTextWithNames(text, ents, mnNames(map[string]string{"123@g.us": "Group"}))
	if got != "x @Group y" {
		t.Fatalf("following entity text %q", got)
	}
	spansEqual(t, spans, []AttrSpan{
		{Start: 2, End: 8, Mention: "123@g.us"},
		{Start: 9, End: 10, Italic: true},
	})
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

func TestLegacyShortGroupMentionEntity(t *testing.T) {
	const group = "123@g.us"
	text := "@123@g.us hi"
	ents := []model.Entity{
		ent(textfmt.Mention, 0, len("@123"), group),
		ent(textfmt.Italic, len("@123@g.us "), len("hi")),
	}
	names := mnNames(map[string]string{group: "Group Name"})

	got, spans := RichTextWithNames(text, ents, names)
	if got != "@Group Name hi" || strings.Contains(got, "@g.us") {
		t.Fatalf("resolved %q", got)
	}
	spansEqual(t, spans, []AttrSpan{
		{Start: 0, End: len("@Group Name"), Mention: group},
		{Start: len("@Group Name "), End: len("@Group Name hi"), Italic: true},
	})

	for _, tc := range []struct {
		name string
		nf   NameFunc
		want string
	}{
		{"nil names", nil, "@123 hi"},
		{"unknown name", mnNames(nil), "@123 hi"},
	} {
		got, spans = RichTextWithNames(text, ents, tc.nf)
		if got != tc.want || strings.Contains(got, "@g.us") {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		spansEqual(t, spans, []AttrSpan{
			{Start: 0, End: len("@123"), Mention: group},
			{Start: len("@123 "), End: len("@123 hi"), Italic: true},
		})
	}
}

func TestLegacyShortGroupMentionGuards(t *testing.T) {
	const group = "123@g.us"
	names := mnNames(map[string]string{group: "Group", "123@s.whatsapp.net": "User"})
	for _, tc := range []struct {
		name     string
		text     string
		ents     []model.Entity
		want     string
		wantMent string
		wantMLen int
	}{
		{
			name: "malformed suffix letter", text: "@123@g.usx hi",
			ents: []model.Entity{ent(textfmt.Mention, 0, 4, group)},
			want: "@Group@g.usx hi", wantMent: group, wantMLen: len("@Group"),
		},
		{
			name: "underscore after the suffix", text: "@123@g.us_ hi",
			ents: []model.Entity{ent(textfmt.Mention, 0, 4, group)},
			want: "@Group_ hi", wantMent: group, wantMLen: len("@Group"),
		},
		{
			name: "the text names another group", text: "@456@g.us hi",
			ents: []model.Entity{ent(textfmt.Mention, 0, 4, group)},
			want: "@456 hi", wantMent: "456@g.us", wantMLen: len("@456"),
		},
		{
			name: "stored as a person", text: "@123@g.us hi",
			ents: []model.Entity{ent(textfmt.Mention, 0, 4, "123@s.whatsapp.net")},
			want: "@Group hi", wantMent: group, wantMLen: len("@Group"),
		},
		{
			name: "already full token", text: "@123@g.us hi",
			ents: []model.Entity{ent(textfmt.Mention, 0, len("@123@g.us"), group)},
			want: "@Group hi", wantMent: group, wantMLen: len("@Group"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, spans := RichTextWithNames(tc.text, tc.ents, names)
			if got != tc.want {
				t.Fatalf("text %q, want %q", got, tc.want)
			}
			spansEqual(t, spans, []AttrSpan{{Start: 0, End: tc.wantMLen, Mention: tc.wantMent}})
		})
	}
}

func TestGroupMentionSynthesisWithoutEntity(t *testing.T) {
	const group = "123@g.us"
	text := "hi @123@g.us and @456 now"
	ents := []model.Entity{
		ent(textfmt.Bold, 0, len("hi")),
		ent(textfmt.Italic, strings.Index(text, "now"), len("now")),
	}
	names := mnNames(map[string]string{group: "Group"})
	m := model.Message{Kind: model.KindText, Text: text, Entities: ents}
	want := "hi @Group and @456 now"
	wantSpans := []AttrSpan{
		{Start: 0, End: len("hi"), Bold: true},
		{Start: len("hi "), End: len("hi @Group"), Mention: group},
		{Start: len("hi @Group and @456 "), End: len(want), Italic: true},
	}

	got, spans, ph := BubbleRichWithNames(m, names)
	if got != want || ph != 0 || strings.Contains(got, "@g.us") {
		t.Fatalf("bubble %q ph=%d", got, ph)
	}
	spansEqual(t, spans, wantSpans)
	if direct, directSpans := RichTextWithNames(text, ents, names); direct != want || !reflect.DeepEqual(directSpans, wantSpans) {
		t.Fatalf("direct %q %+v", direct, directSpans)
	}
	m.Kind = model.KindImage
	if capText, capSpans := CaptionRichWithNames(m, names); capText != want || !reflect.DeepEqual(capSpans, wantSpans) {
		t.Fatalf("caption %q %+v", capText, capSpans)
	}
	m.Kind = model.KindText

	c := model.Chat{Kind: model.ChatGroup, LastSender: "Kavya", LastMessage: text, LastEntities: ents}
	if pv, _ := PreviewRichWithNames(c, names); pv != "Kavya: "+want || strings.Contains(pv, "@g.us") {
		t.Fatalf("preview %q", pv)
	}

	// Without a resolver (or for an unknown group) the digits remain, but the
	// suffix is still consumed and following entities move with it.
	for _, nf := range []NameFunc{nil, mnNames(nil)} {
		got, spans, _ = BubbleRichWithNames(model.Message{Kind: model.KindText, Text: text, Entities: ents}, nf)
		if wantRaw := "hi @123 and @456 now"; got != wantRaw || strings.Contains(got, "@g.us") {
			t.Fatalf("fallback %q, want %q", got, wantRaw)
		}
		spansEqual(t, spans, []AttrSpan{
			{Start: 0, End: len("hi"), Bold: true},
			{Start: len("hi "), End: len("hi @123"), Mention: group},
			{Start: len("hi @123 and @456 "), End: len("hi @123 and @456 now"), Italic: true},
		})
	}

	// Only what is shown changes: the message keeps what is stored.
	if len(m.Entities) != 2 || m.Entities[0] != ents[0] || m.Entities[1] != ents[1] || m.Text != text {
		t.Fatalf("message changed: %q %+v", m.Text, m.Entities)
	}
	if q := QuoteOf(m); q.Text != text || len(q.Entities) != 2 {
		t.Fatalf("quote to send %q %+v", q.Text, q.Entities)
	}
}

func TestGroupMentionSynthesisRespectsFormatting(t *testing.T) {
	const group = "123@g.us"
	names := mnNames(map[string]string{group: "Group"})
	token := "@123@g.us"

	for _, typ := range []textfmt.EntityType{textfmt.Code, textfmt.Pre} {
		text := "a " + token + " b"
		ents := []model.Entity{ent(typ, 2, len(token))}
		got, spans := RichTextWithNames(text, ents, names)
		if got != text {
			t.Errorf("type %d changed text: %q", typ, got)
		}
		spansEqual(t, spans, []AttrSpan{{Start: 2, End: 2 + len(token), Mono: true}})
	}

	link := "https://x.io/" + token
	text := link + " ok"
	ents := []model.Entity{ent(textfmt.URL, 0, len(link), link)}
	got, spans := RichTextWithNames(text, ents, names)
	if got != text {
		t.Errorf("existing URL changed text: %q", got)
	}
	spansEqual(t, spans, []AttrSpan{{Start: 0, End: len(link), Link: link}})

	m := model.Message{Kind: model.KindText, Text: "see " + link + " ok"}
	got, spans, _ = BubbleRichWithNames(m, names)
	if got != m.Text {
		t.Fatalf("discovered URL changed text: %q", got)
	}
	spansEqual(t, spans, []AttrSpan{{Start: len("see "), End: len("see ") + len(link), Link: link}})

	c := model.Chat{LastMessage: m.Text}
	if pv, _ := PreviewRichWithNames(c, names); pv != m.Text {
		t.Errorf("preview transformed URL token: %q", pv)
	}

	// Formatting around a missing mention is kept and combines with it.
	text = token + " hi"
	got, spans = RichTextWithNames(text, []model.Entity{ent(textfmt.Bold, 0, len(token))}, names)
	if got != "@Group hi" {
		t.Fatalf("bold mention %q", got)
	}
	spansEqual(t, spans, []AttrSpan{{Start: 0, End: len("@Group"), Bold: true, Mention: group}})
}

func TestGroupMentionSynthesisBoundaries(t *testing.T) {
	const group = "123@g.us"
	names := mnNames(map[string]string{group: "Group"})
	for _, text := range []string{
		"x@123@g.us",
		"1@123@g.us",
		"@123@g.usx",
		"@123@g.us2",
		"@x@g.us",
		"@123:5@g.us",
	} {
		got, spans := RichTextWithNames(text, nil, names)
		if got != text || len(spans) != 0 {
			t.Errorf("%q: got %q spans %+v", text, got, spans)
		}
	}
	text := "@1@g.us and @2@g.us"
	got, spans := RichTextWithNames(text, nil, mnNames(map[string]string{"1@g.us": "One", "2@g.us": "Two"}))
	if got != "@One and @Two" {
		t.Fatalf("multiple tokens %q", got)
	}
	spansEqual(t, spans, []AttrSpan{
		{Start: 0, End: len("@One"), Mention: "1@g.us"},
		{Start: len("@One and "), End: len("@One and @Two"), Mention: "2@g.us"},
	})
}

func TestHasMentionText(t *testing.T) {
	const group = "123@g.us"
	if !HasMentionText("hi @123@g.us", nil) || !HasMentionText("@123@g.us", []model.Entity{ent(textfmt.Bold, 0, len("@123"))}) {
		t.Fatal("missed group mention in raw text")
	}
	if !HasMentionText("hi @456", []model.Entity{ent(textfmt.Mention, 3, 4, "456@s.whatsapp.net")}) {
		t.Fatal("missed stored user mention")
	}
	if HasMentionText("hi @456", nil) || HasMentionText("x@123@g.us", nil) || HasMentionText("hi @123@g.us", []model.Entity{ent(textfmt.Code, 3, len("@123@g.us"))}) {
		t.Fatal("false mention")
	}
	if HasMentionText("see https://x.io/@123@g.us", nil) {
		t.Fatal("group token inside URL reported as mention")
	}
}

func TestMalformedGroupMentionJID(t *testing.T) {
	text := "@abc@g.us hi"
	ents := []model.Entity{ent(textfmt.Mention, 0, len("@abc@g.us"), "abc@g.us")}
	got, spans := RichTextWithNames(text, ents, nil)
	if got != text {
		t.Fatalf("malformed entity shortened %q", got)
	}
	spansEqual(t, spans, []AttrSpan{{Start: 0, End: len("@abc@g.us"), Mention: "abc@g.us"}})
}

// Messages in scripts without spaces, old group IDs and rows an earlier
// version stored with a person over the digits all name the group.
func TestGroupMentionShown(t *testing.T) {
	const group, old, person = "123@g.us", "919800000001-1500000000@g.us", "123@lid"
	names := mnNames(map[string]string{group: "Book club", old: "Family", person: "Asha"})
	wrong := []model.Entity{ent(textfmt.Mention, 0, 4, person), ent(textfmt.Mention, 9, 4, person)}
	for _, tc := range []struct {
		text, want, unnamed string
		ents                []model.Entity
	}{
		{"请@123@g.us看", "请@Book club看", "请@123看", nil},
		{"🎉🎉 @123@g.us.", "🎉🎉 @Book club.", "🎉🎉 @123.", nil},
		{"שלום @123@g.us שלום", "שלום @Book club שלום", "שלום @123 שלום", nil},
		{"hi @919800000001-1500000000@g.us", "hi @Family", "hi @919800000001-1500000000", nil},
		{"@123 and @123@g.us", "@Asha and @Book club", "@123 and @123", wrong},
	} {
		if got, _ := RichTextWithNames(tc.text, tc.ents, names); got != tc.want {
			t.Errorf("%q shows %q, want %q", tc.text, got, tc.want)
		}
		if got, _ := RichTextWithNames(tc.text, tc.ents, nil); got != tc.unnamed {
			t.Errorf("%q without names shows %q, want %q", tc.text, got, tc.unnamed)
		}
	}
}

// The sender decides how many mentions, links and code spans a message has,
// and rows are bound on the main thread: neither step may compare each one
// with all others (minutes here).
func TestMentionsMany(t *testing.T) {
	const n = 200000
	start := time.Now()
	var ents []model.Entity
	var reps []mentionRepl
	for i := range n {
		ents = append(ents, ent(textfmt.Code, 10*i, 5))
		reps = append(reps, mentionRepl{a: 10 * i, b: 10*i + 5, n: 2, at: 7 * i})
	}
	hit := overlapping(ents)
	for i := range n {
		if !hit(ent(textfmt.Mention, 10*i+4, 3)) || hit(ent(textfmt.Mention, 10*i+5, 5)) {
			t.Fatalf("overlap with span %d is wrong", i)
		}
		if got := mapMentionOffset(reps, 10*i+7, false); got != 7*i+4 {
			t.Fatalf("offset after mention %d is %d, want %d", i, got, 7*i+4)
		}
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("%d spans took %v", n, d)
	}
}
