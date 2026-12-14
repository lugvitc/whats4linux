package model

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// Kinds, formats and flows are stored (store/business.go): append only.
func TestCardActionKinds(t *testing.T) {
	kinds := []CardActionKind{ActionUnsupported, ActionReply, ActionURL, ActionCall, ActionCopy}
	for i, k := range kinds {
		if int(k) != i || !k.Valid() {
			t.Fatalf("kind %d = %d valid=%v", i, k, k.Valid())
		}
	}
	for _, k := range []CardActionKind{-1, ActionCopy + 1} {
		if k.Valid() {
			t.Fatalf("kind %d valid", k)
		}
	}
	formats := []CardFormat{CardButtons, CardTemplate, CardList, CardInteractive}
	for i, f := range formats {
		if int(f) != i || !f.Valid() {
			t.Fatalf("format %d = %d valid=%v", i, f, f.Valid())
		}
	}
	for _, f := range []CardFormat{-1, CardInteractive + 1} {
		if f.Valid() {
			t.Fatalf("format %d valid", f)
		}
	}
	if FlowQuickReply != "quick_reply" || FlowSingleSelect != "single_select" {
		t.Fatal("flow names are WhatsApp's native flow names")
	}
}

func TestCardURL(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"https://example.com/a?b=1&c=2", "https://example.com/a?b=1&c=2", true},
		{"http://example.com", "http://example.com", true},
		{"HTTPS://Example.com/x", "https://Example.com/x", true},
		{"javascript:alert(1)", "", false},
		{"JavaScript://example.com/%0aalert(1)", "", false},
		{"file:///etc/passwd", "", false},
		{"https:///nohost", "", false},
		{"https://", "", false},
		{"//example.com/x", "", false},
		{"example.com", "", false},
		{"tel:+123", "", false},
		{"data:text/html,<script>", "", false},
		{"https://user:pw@example.com", "", false},
		{"https://example.com/\nx", "", false},
		{"https://example.com/\x7f", "", false},
		{"https://exa mple.com", "", false},
		{"https://example.com/" + strings.Repeat("a", MaxCardField), "", false},
		{"", "", false},
		{"https://[::1", "", false},
	}
	for _, c := range cases {
		got, ok := CardURL(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("CardURL(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestCardPhone(t *testing.T) {
	for _, ok := range []string{"+91 98450 12345", "(555) 010-1234", "123", "+1-202-555-0101"} {
		if !CardPhone(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "12", "+()- ", "+1 555 x", "1\n2\n3", "tel:123", "+" + strings.Repeat("1", 32),
		"١٢٣", "12+3", " 123"} {
		if CardPhone(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSanitizeCardActions(t *testing.T) {
	in := BusinessCard{Format: CardInteractive, Footer: "foot", Actions: []CardAction{
		{Kind: ActionReply, Label: "Yes", ID: "yes", Flow: FlowQuickReply},                   // 0 kept
		{Kind: ActionReply, Label: "No id"},                                                  // 1 no ID
		{Kind: ActionReply, ID: "x"},                                                         // 2 no label
		{Kind: ActionURL, Label: "Site", Value: "javascript:alert(1)"},                       // 3 unsafe
		{Kind: ActionURL, Label: "Site", Value: "https://Example.com/a", ID: "drop"},         // 4 kept, ID dropped
		{Kind: ActionCall, Label: "Call", Value: "+1 555 0100"},                              // 5 kept
		{Kind: ActionCall, Label: "Call", Value: "sip:x"},                                    // 6 bad phone
		{Kind: ActionCopy, Label: "Code", Value: "SAVE10"},                                   // 7 kept
		{Kind: ActionCopy, Label: "Code"},                                                    // 8 empty code
		{Kind: ActionCopy, Label: "Code", Value: "a\x00b"},                                   // 9 control char
		{Kind: CardActionKind(42), Label: "Future", ID: "f", Value: "v"},                     // 10 unknown kind
		{Kind: ActionUnsupported, Label: "Phone", ID: "i", Value: "v", Flow: FlowQuickReply}, // 11 cleared
		{Kind: ActionReply, Label: "Odd flow", ID: "o", Flow: "galaxy_message"},              // 12 unknown flow
		{Kind: ActionReply, Label: "Bad id", ID: "a\xffb"},                                   // 13 invalid UTF-8 ID
		{Kind: ActionReply, Label: "Long id", ID: strings.Repeat("i", MaxCardActionID+1)},    // 14 oversized ID
		{Kind: ActionReply, Label: "Max id", ID: strings.Repeat("i", MaxCardActionID)},       // 15 kept
		{Kind: ActionURL, Label: "URL", Value: "https://x.io/\xff"},                          // 16 invalid byte escaped
	}}
	got := SanitizeCard(in)
	want := []CardActionKind{ActionReply, ActionUnsupported, ActionUnsupported, ActionUnsupported, ActionURL,
		ActionCall, ActionUnsupported, ActionCopy, ActionUnsupported, ActionUnsupported, ActionUnsupported,
		ActionUnsupported, ActionUnsupported, ActionUnsupported, ActionUnsupported, ActionReply, ActionURL}
	if len(got.Actions) != len(want) {
		t.Fatalf("%d actions", len(got.Actions))
	}
	for i, k := range want {
		a := got.Actions[i]
		if a.Kind != k {
			t.Errorf("action %d kind %d, want %d (%+v)", i, a.Kind, k, a)
		}
		if a.Kind == ActionUnsupported && (a.ID != "" || a.Value != "" || a.Flow != "") {
			t.Errorf("unsupported action %d keeps data: %+v", i, a)
		}
	}
	if got.Actions[4].ID != "" || got.Actions[4].Value != "https://Example.com/a" {
		t.Fatalf("url action %+v", got.Actions[4])
	}
	if got.Actions[16].Value != "https://x.io/%FF" {
		t.Fatalf("invalid byte in a URL is percent-encoded: %q", got.Actions[16].Value)
	}
	if got.Actions[13].Label != "Bad id" || got.Actions[10].Label != "Future" {
		t.Fatal("labels of unsupported actions are kept for display")
	}
	if in.Actions[3].Kind != ActionURL || in.Actions[11].ID != "i" {
		t.Fatal("SanitizeCard modified its input")
	}
	if !reflect.DeepEqual(SanitizeCard(got), got) {
		t.Fatal("SanitizeCard is not idempotent")
	}
}

func TestSanitizeCardCaps(t *testing.T) {
	long := strings.Repeat("é", MaxCardField) // 2 bytes per rune
	actions := make([]CardAction, MaxCardActions+5)
	for i := range actions {
		actions[i] = CardAction{Kind: ActionReply, Label: long, ID: "id", Description: long, Section: long + "\xff"}
	}
	got := SanitizeCard(BusinessCard{Format: CardList, Footer: "bad \xff" + long, Actions: actions})
	if len(got.Actions) != MaxCardActions {
		t.Fatalf("%d actions kept, want %d", len(got.Actions), MaxCardActions)
	}
	check := func(what, s string) {
		t.Helper()
		if len(s) > MaxCardField || !utf8.ValidString(s) {
			t.Fatalf("%s: %d bytes, valid=%v", what, len(s), utf8.ValidString(s))
		}
	}
	check("footer", got.Footer)
	if !strings.HasPrefix(got.Footer, "bad �") {
		t.Fatalf("footer %q", got.Footer[:10])
	}
	for _, a := range got.Actions {
		check("label", a.Label)
		check("description", a.Description)
		check("section", a.Section)
		if a.Kind != ActionReply {
			t.Fatal("a long label is cut, not rejected")
		}
	}
	// Unknown formats are kept (the reply refuses them) but never panic.
	if f := SanitizeCard(BusinessCard{Format: 9}).Format; f != 9 {
		t.Fatalf("format %d", f)
	}
	if got := SanitizeCard(BusinessCard{}); got.Actions != nil || got.Footer != "" {
		t.Fatalf("empty card %+v", got)
	}
}

func TestReplyAction(t *testing.T) {
	card := &BusinessCard{Format: CardList, Actions: []CardAction{
		{Kind: ActionReply, Label: "Annual", ID: "annual", Description: "save 20%"},
		{Kind: ActionURL, Label: "Site", Value: "https://example.com"},
		{Kind: ActionReply, Label: "", ID: "x"},
	}}
	a, err := card.ReplyAction(0, "annual")
	if err != nil || a.ID != "annual" {
		t.Fatalf("%+v %v", a, err)
	}
	for _, c := range []struct {
		i  int
		id string
	}{{-1, "annual"}, {3, "annual"}, {0, "monthly"}, {0, ""}, {1, ""}, {2, "x"}} {
		if _, err := card.ReplyAction(c.i, c.id); !errors.Is(err, ErrInvalid) {
			t.Errorf("ReplyAction(%d, %q) = %v", c.i, c.id, err)
		}
	}
	var none *BusinessCard
	if _, err := none.ReplyAction(0, "annual"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil card: %v", err)
	}
	if _, err := (&BusinessCard{Format: 9, Actions: card.Actions}).ReplyAction(0, "annual"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown format: %v", err)
	}
}

func TestCheckBusinessReply(t *testing.T) {
	if err := CheckBusinessReply("c@s.whatsapp.net", "ID1", 0, "yes"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		chat, id string
		i        int
		action   string
	}{
		{"", "ID1", 0, "yes"},
		{"c", "", 0, "yes"},
		{"c", "ID1", -1, "yes"},
		{"c", "ID1", MaxCardActions, "yes"},
		{"c", "ID1", 0, ""},
		{"c", "ID1", 0, strings.Repeat("a", MaxCardActionID+1)},
		{"c", "ID1", 0, "a\xff"},
		{strings.Repeat("c", 1025), "ID1", 0, "yes"},
		{"c", strings.Repeat("i", 257), 0, "yes"},
	} {
		if err := CheckBusinessReply(c.chat, c.id, c.i, c.action); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestReplyText(t *testing.T) {
	a := CardAction{Kind: ActionReply, Label: "Annual", ID: "annual", Description: " save 20% "}
	if got := ReplyText(CardList, a); got != "Annual\nsave 20%" {
		t.Fatalf("list %q", got)
	}
	for _, f := range []CardFormat{CardButtons, CardTemplate, CardInteractive} {
		if got := ReplyText(f, a); got != "Annual" {
			t.Fatalf("format %d: %q", f, got)
		}
	}
	a.Description = "  "
	if got := ReplyText(CardList, a); got != "Annual" {
		t.Fatalf("blank description %q", got)
	}
}

func TestCardEqual(t *testing.T) {
	a := &BusinessCard{Format: CardButtons, Footer: "f", Actions: []CardAction{{Kind: ActionReply, Label: "L", ID: "1"}}}
	b := &BusinessCard{Format: CardButtons, Footer: "f", Actions: []CardAction{{Kind: ActionReply, Label: "L", ID: "1"}}}
	if !a.Equal(b) || !b.Equal(a) || !a.Equal(a) {
		t.Fatal("equal cards differ")
	}
	var nilCard *BusinessCard
	if !nilCard.Equal(nil) || a.Equal(nil) || nilCard.Equal(a) {
		t.Fatal("nil handling")
	}
	for i, f := range []func(c *BusinessCard){
		func(c *BusinessCard) { c.Format = CardList },
		func(c *BusinessCard) { c.Footer = "g" },
		func(c *BusinessCard) { c.Title = "t" },
		func(c *BusinessCard) { c.Actions = nil },
		func(c *BusinessCard) { c.Actions = []CardAction{{Kind: ActionReply, Label: "L", ID: "2"}} },
	} {
		c := *b
		f(&c)
		if a.Equal(&c) {
			t.Errorf("change %d not seen", i)
		}
	}
	// Messages: Card is an aux pointer (identity).
	m := Message{ID: "1", Card: a}
	if !m.AuxSame(Message{Card: a}) || m.AuxSame(Message{Card: b}) || m.AuxSame(Message{}) {
		t.Fatal("AuxSame ignores Card")
	}
}

func TestBusinessReplyAction(t *testing.T) {
	card := &BusinessCard{Format: CardButtons, Actions: []CardAction{{Kind: ActionReply, Label: "Yes", ID: "y"}}}
	m := Message{ID: "1", Card: card}
	if a, err := BusinessReplyAction(m, 0, "y"); err != nil || a.ID != "y" {
		t.Fatalf("%+v %v", a, err)
	}
	for name, c := range map[string]struct {
		m    Message
		want error
	}{
		"own":           {Message{ID: "1", FromMe: true, Card: card}, ErrNotAllowed},
		"deleted":       {Message{ID: "1", Deleted: true, Card: card}, ErrNotAllowed},
		"kind deleted":  {Message{ID: "1", Kind: KindDeleted, Card: card}, ErrNotAllowed},
		"no card":       {Message{ID: "1"}, ErrInvalid},
		"edited, card":  {Message{ID: "1", Edited: true, Card: card}, ErrInvalid},
		"wrong id/kind": {Message{ID: "1", Card: &BusinessCard{Actions: []CardAction{{Kind: ActionURL, Label: "x", Value: "https://x.io"}}}}, ErrInvalid},
	} {
		if _, err := BusinessReplyAction(c.m, 0, "y"); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestCardDisplayText(t *testing.T) {
	for _, tc := range []struct {
		in        string
		multiline bool
		want      string
	}{
		{"  Plain  ", false, "Plain"},
		{"a\nb\tc\rd", false, "a b c d"},
		{"a\nb", true, "a\nb"},
		{"a\r\nb", true, "a \nb"},
		{"a b c", false, "a b c"},
		{"a b", true, "a b"},
		{"‮evil‬ ⁦x⁩‎‏؜", false, "evil x"},
		{"‪‫‭⁧⁨ok", false, "ok"},
		{"bell\x07 nul\x00 c1\u0085", false, "bell nul c1"},
		{"bad \xff utf8", false, "bad � utf8"},
		{"👨‍👩‍👧 family", false, "👨‍👩‍👧 family"}, // joiners stay
		{"<b>bold</b> &amp;", false, "<b>bold</b> &amp;"},
		{"‮", false, ""},
		{"", false, ""},
	} {
		if got := CardDisplayText(tc.in, tc.multiline); got != tc.want {
			t.Errorf("CardDisplayText(%q, %v) = %q, want %q", tc.in, tc.multiline, got, tc.want)
		}
		if got := CardDisplayText(CardDisplayText(tc.in, tc.multiline), tc.multiline); got != CardDisplayText(tc.in, tc.multiline) {
			t.Errorf("CardDisplayText(%q) not idempotent: %q", tc.in, got)
		}
	}
	// A long text is cut to MaxCardField on a rune boundary, then trimmed.
	long := strings.Repeat("é", MaxCardField) + "x"
	if got := CardDisplayText(long, false); len(got) > MaxCardField || !utf8.ValidString(got) {
		t.Fatalf("long text: %d bytes", len(got))
	}
	spaced := strings.Repeat("a", MaxCardField-1) + "  tail"
	if got := CardDisplayText(spaced, false); got != strings.Repeat("a", MaxCardField-1) {
		t.Fatalf("a cut ending in a space is trimmed: %q", got[len(got)-3:])
	}
}

// TestReplyTextMatchesButton pins M1: the text a reply sends is exactly
// the button text the card shows, for labels and descriptions holding
// bidi overrides, isolates, LRM/RLM, newlines and tabs.
func TestReplyTextMatchesButton(t *testing.T) {
	labels := []string{"‮evil‬", "⁦iso⁩late", "‏r‎l", "two\nlines", "tab\there", " ‮ Yes ‏\n"}
	for _, l := range labels {
		raw := BusinessCard{Format: CardList, Actions: []CardAction{
			{Kind: ActionReply, Label: l, ID: "id", Description: "d‮\n" + l, Section: "s⁦\nx"},
		}}
		for _, f := range []CardFormat{CardButtons, CardTemplate, CardList, CardInteractive} {
			raw.Format = f
			c := SanitizeCard(raw)
			a := c.Actions[0]
			if !a.Replyable() {
				t.Fatalf("%q: not replyable: %+v", l, a)
			}
			shown := CardDisplayText(a.Label, false)
			if a.Label != shown {
				t.Errorf("%q: stored label %q, shown %q", l, a.Label, shown)
			}
			if strings.ContainsAny(a.Label+a.Description+a.Section, "\n\t‮‬⁦⁩‎‏") {
				t.Errorf("%q: controls kept: %+v", l, a)
			}
			want := shown
			if f == CardList {
				want += "\n" + CardDisplayText(a.Description, false)
			}
			if got := ReplyText(f, a); got != want {
				t.Errorf("%q format %d: reply %q, want %q", l, f, got, want)
			}
		}
	}
	// ReplyText folds an unsanitized action the same way (defence in depth).
	a := CardAction{Kind: ActionReply, ID: "x", Label: "‮A\nB", Description: "\tC⁩"}
	if got := ReplyText(CardList, a); got != "A B\nC" {
		t.Fatalf("unsanitized reply %q", got)
	}
	// A label made only of controls leaves the action unsupported.
	c := SanitizeCard(BusinessCard{Format: CardButtons, Actions: []CardAction{{Kind: ActionReply, Label: "‮‏\n", ID: "x"}}})
	if c.Actions[0].Kind != ActionUnsupported || c.Actions[0].Label != "" {
		t.Fatalf("control-only label %+v", c.Actions[0])
	}
}

func TestBusinessReplyChat(t *testing.T) {
	for _, ok := range []string{"1@s.whatsapp.net", "1@lid", "120363@g.us", "1:2@s.whatsapp.net"} {
		if err := BusinessReplyChat(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"1@newsletter", "status@broadcast", "1700@broadcast", "1@bot", "1@g.us.x", "@g.us", "g.us", "", "1@"} {
		if err := BusinessReplyChat(bad); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
