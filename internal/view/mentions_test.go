package view

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func pn(user string) string { return user + "@s.whatsapp.net" }

func jids(ms []Member) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.JID
	}
	return out
}

var family = []Member{
	{JID: pn("919800100100"), Name: "Dad"},
	{JID: pn("919800100101"), Name: "Meera Aunty"},
	{JID: pn("919800100102"), Name: "Rohit Bhaiya"},
	{JID: pn("919800100103"), Name: "Sneha"},
	{JID: pn("919800100104"), Name: "Dadi 🙏"},
	{JID: pn("919800100105"), Name: "अनन्या शर्मा"},
	{JID: pn("905321234567"), Name: "İsmail Işık"},
	{JID: pn("14155550123"), Phone: "+1 415-555-0123"}, // no push name
	{JID: pn("919876543210"), Name: "Aarav Mehta", Self: true},
	{JID: "123456789@lid", Name: "Hidden Number"}, // LID-only: mentioned by its LID digits
	{JID: pn("4930123456"), Name: "Rahul (Accountant)"},
}

func TestMentionCandidates(t *testing.T) {
	cases := []struct {
		name  string
		query string
		limit int
		want  []string
	}{
		{"empty query lists everyone mentionable, in order, up to the limit", "", 8,
			[]string{pn("919800100100"), pn("919800100101"), pn("919800100102"), pn("919800100103"), pn("919800100104"), pn("919800100105"), pn("905321234567"), pn("14155550123")}},
		{"word prefix before substring, stable", "da", 8,
			[]string{pn("919800100100"), pn("919800100104")}},
		{"prefix of a later word", "aun", 8, []string{pn("919800100101")}},
		{"case-insensitive", "SNE", 8, []string{pn("919800100103")}},
		{"substring after prefixes", "ha", 8,
			[]string{pn("919800100102"), pn("919800100103")}},
		{"prefix tier wins over substring tier", "r", 8,
			[]string{pn("919800100102"), pn("4930123456"), pn("919800100101"), "123456789@lid"}},
		{"word inside punctuation", "acc", 8, []string{pn("4930123456")}},
		{"emoji", "🙏", 8, []string{pn("919800100104")}},
		{"devanagari word prefix", "शर्", 8, []string{pn("919800100105")}},
		{"devanagari first word", "अनन्या", 8, []string{pn("919800100105")}},
		{"turkish dotted capital I", "ism", 8, []string{pn("905321234567")}},
		{"turkish dotless i", "ışı", 8, []string{pn("905321234567")}},
		{"number of member without a name", "1415", 8, []string{pn("14155550123")}},
		{"number with plus", "+1415", 8, []string{pn("14155550123")}},
		{"number substring after names", "0101", 8, []string{pn("919800100101")}},
		{"self excluded by name", "aarav", 8, nil},
		{"self excluded by number", "919876543210", 8, nil},
		{"lid member suggested by name", "hidden", 8, []string{"123456789@lid"}},
		{"lid digits are not a phone number", "23456789", 8, nil},
		{"limit", "", 3, []string{pn("919800100100"), pn("919800100101"), pn("919800100102")}},
		{"default limit", "", 0, jids(MentionCandidates(family, "", MaxMentionCandidates))},
		{"no match", "zzz", 8, nil},
		{"digits match names first then numbers", "9", 2, []string{pn("919800100100"), pn("919800100101")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := jids(MentionCandidates(family, tc.query, tc.limit))
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("MentionCandidates(%q) = %v, want %v", tc.query, got, tc.want)
			}
		})
	}
	if n := len(MentionCandidates(family, "", 0)); n != MaxMentionCandidates {
		t.Fatalf("default limit gave %d", n)
	}
}

func TestMentionCandidatesEdges(t *testing.T) {
	if got := MentionCandidates(nil, "a", 8); len(got) != 0 {
		t.Fatalf("nil members: %v", got)
	}
	dup := []Member{{JID: pn("1"), Name: "A"}, {JID: pn("1"), Name: "A again"}, {JID: pn("1:5"), Name: "A device"}}
	if got := MentionCandidates(dup, "", 8); len(got) != 1 || got[0].Name != "A" {
		t.Fatalf("duplicates not collapsed: %v", got)
	}
	bad := []Member{{JID: ""}, {JID: "abc@s.whatsapp.net"}, {JID: "120363@g.us", Name: "group"}, {JID: "@s.whatsapp.net"}}
	if got := MentionCandidates(bad, "", 8); len(got) != 0 {
		t.Fatalf("invalid members kept: %v", got)
	}
	// A long query (pasted text) matches nothing and does not blow up.
	if got := MentionCandidates(family, strings.Repeat("a", 10000), 8); len(got) != 0 {
		t.Fatalf("long query: %v", got)
	}
	// Invalid UTF-8 in names or the query does not crash.
	odd := []Member{{JID: pn("77"), Name: "bad\xffname"}}
	if got := MentionCandidates(odd, "bad", 8); len(got) != 1 {
		t.Fatalf("invalid utf-8 name: %v", got)
	}
	_ = MentionCandidates(odd, "\xff", 8)
	// The input slice is not modified.
	before := slices.Clone(family)
	MentionCandidates(family, "r", 8)
	if !slices.Equal(before, family) {
		t.Fatal("members mutated")
	}
}

func TestMemberLabelAndUser(t *testing.T) {
	cases := []struct {
		m           Member
		label, user string
	}{
		{Member{JID: pn("1555"), Name: "Ann"}, "Ann", "1555"},
		{Member{JID: pn("1555"), Phone: "+1 555"}, "+1 555", "1555"},
		{Member{JID: pn("1555")}, "+1555", "1555"},
		{Member{JID: pn("1555:12")}, "+1555", "1555"},
		{Member{JID: "1555.0:3@s.whatsapp.net"}, "+1555", "1555"},
		{Member{JID: "1555@lid", Name: "L"}, "L", "1555"},
		{Member{JID: "1555@lid"}, "Unknown", "1555"},
		{Member{JID: "1555:4@lid"}, "Unknown", "1555"},
		{Member{JID: "15x@lid"}, "15x@lid", ""},
		{Member{JID: "120363@g.us"}, "120363@g.us", ""},
		{Member{JID: "1555"}, "1555", ""},
		{Member{Name: "  spaced  "}, "spaced", ""},
	}
	for _, tc := range cases {
		if got := tc.m.Label(); got != tc.label {
			t.Errorf("%+v Label = %q, want %q", tc.m, got, tc.label)
		}
		if got := tc.m.User(); got != tc.user {
			t.Errorf("%+v User = %q, want %q", tc.m, got, tc.user)
		}
	}
}

func TestJIDUser(t *testing.T) {
	for in, want := range map[string]string{
		pn("919876543210"):              "919876543210",
		"919876543210:7@s.whatsapp.net": "919876543210",
		"9198.1:7@s.whatsapp.net":       "9198",
		"12@lid":                        "",
		"12@g.us":                       "",
		"":                              "",
		"@s.whatsapp.net":               "",
		"12a@s.whatsapp.net":            "",
		"12":                            "",
	} {
		if got := JIDUser(in); got != want {
			t.Errorf("JIDUser(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMentionQuery(t *testing.T) {
	cases := []struct {
		text   string
		cursor int
		query  string
		start  int
		ok     bool
	}{
		{"@", 1, "", 0, true},
		{"hi @me", 6, "me", 3, true},
		{"hi @me", 5, "m", 3, true},
		{"hi @me there", 12, "", 0, false},
		{"hi @me there", 6, "me", 3, true},
		{"mail@me", 7, "", 0, false},      // glued to a word: an e-mail, not a mention
		{"1@me", 4, "", 0, false},         // glued to a digit
		{"(@me", 4, "me", 1, true},        // punctuation before is fine
		{"\n@me", 4, "me", 1, true},       // start of a new line
		{"नमस्ते @अन", 10, "अन", 7, true}, // rune offsets, not bytes
		{"😀 @d", 4, "d", 2, true},
		{"@a@b", 4, "", 0, false},
		{"no mention", 3, "", 0, false},
		{"", 0, "", 0, false},
		{"@x", 99, "x", 0, true}, // cursor clamped
		{"@x", -3, "", 0, false},
		{"@" + strings.Repeat("a", maxMentionQuery+1), maxMentionQuery + 2, "", 0, false},
		{"@" + strings.Repeat("a", maxMentionQuery), maxMentionQuery + 1, strings.Repeat("a", maxMentionQuery), 0, true},
	}
	for _, tc := range cases {
		q, start, ok := MentionQuery(tc.text, tc.cursor)
		if q != tc.query || start != tc.start || ok != tc.ok {
			t.Errorf("MentionQuery(%q, %d) = %q, %d, %v; want %q, %d, %v", tc.text, tc.cursor, q, start, ok, tc.query, tc.start, tc.ok)
		}
	}
}

func TestInsertMention(t *testing.T) {
	meera := Member{JID: pn("919800100101"), Name: "Meera Aunty"}
	cases := []struct {
		name    string
		text    string
		cursor  int
		want    string
		cursor2 int
	}{
		{"bare at", "@", 1, "@919800100101 ", 14},
		{"end of text", "hi @mee", 7, "hi @919800100101 ", 17},
		{"cursor in middle of text", "hi @mee how are you", 7, "hi @919800100101 how are you", 17},
		{"cursor in middle of the token replaces the whole token", "hi @meera, ok", 6, "hi @919800100101, ok", 16},
		{"multi-byte before cursor", "नमस्ते 😀 @मी", 11, "नमस्ते 😀 @919800100101 ", 23},
		{"emoji right after the token", "@m😀", 2, "@919800100101 😀", 14},
		{"no token inserts at the cursor", "hello ", 6, "hello @919800100101 ", 20},
		{"no token in the middle of a word adds a separating space", "hello", 5, "hello @919800100101 ", 20},
		{"cursor clamped", "@m", 50, "@919800100101 ", 14},
		{"negative cursor", "x", -1, "@919800100101 x", 14},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, cur := InsertMention(tc.text, tc.cursor, meera)
			if got != tc.want || cur != tc.cursor2 {
				t.Fatalf("InsertMention(%q, %d) = %q, %d; want %q, %d", tc.text, tc.cursor, got, cur, tc.want, tc.cursor2)
			}
			if cur > utf8.RuneCountInString(got) {
				t.Fatalf("cursor %d past end of %q", cur, got)
			}
			// The inserted token is a mention to textfmt (and so to the
			// backend's MentionedJID derivation).
			_, ents := textfmt.Parse(got, []string{meera.JID})
			found := false
			for _, e := range ents {
				if e.Type == textfmt.Mention && e.Data == meera.JID {
					found = true
				}
			}
			if !found {
				t.Fatalf("%q: no mention entity for %s (%v)", got, meera.JID, ents)
			}
		})
	}
	// A member without phone digits cannot be mentioned: text unchanged.
	lid := Member{JID: "123@lid", Name: "x"}
	if got, cur := InsertMention("hi @x", 5, lid); got != "hi @123 " || cur != 8 {
		t.Fatalf("lid member: %q %d", got, cur)
	}
	group := Member{JID: "123@g.us", Name: "x"}
	if got, cur := InsertMention("hi @x", 5, group); got != "hi @x" || cur != 5 {
		t.Fatalf("unmentionable member: %q %d", got, cur)
	}
}

func TestMentionUser(t *testing.T) {
	for in, want := range map[string]string{
		pn("919876543210"):              "919876543210",
		"919876543210:7@s.whatsapp.net": "919876543210",
		"123456789@lid":                 "123456789",
		"123456789:12@lid":              "123456789",
		"12.0:3@lid":                    "12",
		"12a@lid":                       "",
		"@lid":                          "",
		"12@g.us":                       "",
		"12@hosted.lid":                 "",
		"":                              "",
		"no-at":                         "",
	} {
		if got := MentionUser(in); got != want {
			t.Errorf("MentionUser(%q) = %q, want %q", in, got, want)
		}
	}
	// JIDUser stays phone-number only.
	if got := JIDUser("123@lid"); got != "" {
		t.Fatalf("JIDUser(lid) = %q", got)
	}
}

func TestMemberNumber(t *testing.T) {
	cases := map[Member]string{
		{JID: pn("1555"), Phone: "+1 555"}: "+1 555",
		{JID: pn("1555")}:                  "+1555",
		{JID: "1555@lid"}:                  "",
		{JID: "1555@lid", Phone: "+1 555"}: "+1 555",
		{}:                                 "",
	}
	for m, want := range cases {
		if got := m.Number(); got != want {
			t.Errorf("%+v Number = %q, want %q", m, got, want)
		}
	}
}

func TestMentionCandidatesLID(t *testing.T) {
	members := []Member{
		{JID: pn("919800100100"), Name: "Dad"},
		{JID: "4455@lid"},                                     // unnamed LID-only member
		{JID: "4456@lid", Name: "Priya"},                      // named LID-only member
		{JID: "778@lid", Name: "Me (LID)", Self: true},        // self by LID
		{JID: "4455:2@lid", Name: "duplicate device entry"},   // same mention digits
		{JID: "120363@g.us", Name: "a group is not a member"}, // never mentionable
	}
	got := MentionCandidates(members, "", 8)
	if want := []string{pn("919800100100"), "4455@lid", "4456@lid"}; !slices.Equal(jids(got), want) {
		t.Fatalf("empty query: %v, want %v", jids(got), want)
	}
	if got[1].Label() != "Unknown" || got[2].Label() != "Priya" {
		t.Fatalf("labels %q %q", got[1].Label(), got[2].Label())
	}
	if got := MentionCandidates(members, "pri", 8); len(got) != 1 || got[0].JID != "4456@lid" {
		t.Fatalf("by name: %v", got)
	}
	if got := MentionCandidates(members, "me", 8); len(got) != 0 {
		t.Fatalf("self suggested: %v", got)
	}
	if got := MentionCandidates(members, "4455", 8); len(got) != 0 {
		t.Fatalf("LID digits matched as a number: %v", got)
	}
}

func TestInsertMentionLID(t *testing.T) {
	m := Member{JID: "4455@lid"}
	got, cur := InsertMention("hey @", 5, m)
	if got != "hey @4455 " || cur != 10 {
		t.Fatalf("InsertMention = %q %d", got, cur)
	}
	// Mid-word with a device suffix: the digits only, spaced off the word.
	got, cur = InsertMention("hey", 3, Member{JID: "4455:9@lid"})
	if got != "hey @4455 " || cur != 10 {
		t.Fatalf("no token: %q %d", got, cur)
	}
}

func TestParseMarkup(t *testing.T) {
	members := []Member{{JID: "111@s.whatsapp.net", Name: "Ann"}, {JID: "222:3@lid", Name: "Bob"}, {JID: "333@lid"}, {JID: "333@s.whatsapp.net"}, {JID: "x@newsletter"}}
	mentions := func(markup string, members []Member) (text string, jids []string) {
		text, ents := ParseMarkup(markup, members)
		for _, e := range ents {
			if e.Type == textfmt.Mention {
				jids = append(jids, e.Data)
			}
		}
		return text, jids
	}
	for _, c := range []struct {
		markup, text string
		jids         []string
	}{
		{"", "", nil},
		{"plain", "plain", nil},
		{"*b* @111 @222", "b @111 @222", []string{"111@s.whatsapp.net", "222@lid"}},
		{"@333 @444", "@333 @444", []string{"333@s.whatsapp.net", "444@s.whatsapp.net"}}, // a number of its own; not a member
		{"a@111 @11x @ @", "a@111 @11x @ @", nil},
		{"@all", "@all", nil}, // not allowed here
	} {
		if text, jids := mentions(c.markup, members); text != c.text || !slices.Equal(jids, c.jids) {
			t.Errorf("%q: %q %v, want %q %v", c.markup, text, jids, c.text, c.jids)
		}
	}
	if _, jids := mentions("hi @all", append([]Member{{All: true}}, members...)); len(jids) != 1 {
		t.Errorf("@all in a group that allows it: %v", jids)
	}
	if _, ents := ParseMarkup("_i_", nil); len(ents) != 1 || ents[0].Type != textfmt.Italic {
		t.Errorf("formatting without members: %v", ents)
	}
}
