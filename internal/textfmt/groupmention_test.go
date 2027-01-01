package textfmt

import (
	"reflect"
	"strings"
	"testing"
)

const (
	groupID  = "12036336714014632@g.us"
	groupTok = "@" + groupID
)

func TestParseGroupMentions(t *testing.T) {
	pn := "919800000001@s.whatsapp.net"
	prefix := "123456789012345"
	colGID, colPN, colLID := prefix+"@g.us", prefix+"@s.whatsapp.net", prefix+"@lid"
	colTok, colBare := "@"+colGID, "@"+prefix
	runParseCases(t, []parseCase{
		{name: "group token with metadata", in: "hi " + groupTok, mentions: []string{groupID},
			text: "hi " + groupTok, ents: []Entity{ent(Mention, 3, len(groupTok), groupID)}},
		{name: "standalone group token", in: groupTok,
			text: groupTok, ents: []Entity{ent(Mention, 0, len(groupTok), groupID)}},
		{name: "standalone with unrelated metadata", in: "ok " + groupTok, mentions: []string{pn},
			text: "ok " + groupTok, ents: []Entity{ent(Mention, 3, len(groupTok), groupID)}},
		{name: "mixed user and group", in: "@123 and " + groupTok, mentions: []string{"123@lid", groupID},
			text: "@123 and " + groupTok, ents: []Entity{
				ent(Mention, 0, 4, "123@lid"),
				ent(Mention, 9, len(groupTok), groupID),
			}},
		{name: "same prefix group and phone", in: colTok + " " + colBare, mentions: []string{colGID, colPN},
			text: colTok + " " + colBare, ents: []Entity{
				ent(Mention, 0, len(colTok), colGID),
				ent(Mention, len(colTok)+1, len(colBare), colPN),
			}},
		{name: "same prefix group and lid", in: colTok + " " + colBare, mentions: []string{colGID, colLID},
			text: colTok + " " + colBare, ents: []Entity{
				ent(Mention, 0, len(colTok), colGID),
				ent(Mention, len(colTok)+1, len(colBare), colLID),
			}},
		{name: "group jid is not a bare mention", in: colBare, mentions: []string{colGID}, text: colBare},
		{name: "bold group mention", in: "*" + groupTok + "*",
			text: groupTok, ents: []Entity{ent(Bold, 0, len(groupTok)), ent(Mention, 0, len(groupTok), groupID)}},
		{name: "bold italic group mention", in: "*_" + groupTok + "_*",
			text: groupTok, ents: []Entity{ent(Bold, 0, len(groupTok)), ent(Italic, 0, len(groupTok)), ent(Mention, 0, len(groupTok), groupID)}},
		{name: "punctuation around group", in: "(" + groupTok + ")", text: "(" + groupTok + ")",
			ents: []Entity{ent(Mention, 1, len(groupTok), groupID)}},
		{name: "group before newline", in: groupTok + "\nnext", text: groupTok + "\nnext",
			ents: []Entity{ent(Mention, 0, len(groupTok), groupID)}},
		{name: "group in sentence", in: "hi " + groupTok + ", ok", text: "hi " + groupTok + ", ok",
			ents: []Entity{ent(Mention, 3, len(groupTok), groupID)}},
		{name: "emoji before group", in: "🎉" + groupTok, text: "🎉" + groupTok,
			ents: []Entity{ent(Mention, 4, len(groupTok), groupID)}},
		{name: "code group mention", in: "`" + groupTok + "`", text: groupTok,
			ents: []Entity{ent(Code, 0, len(groupTok))}},
		{name: "pre group mention", in: "```" + groupTok + "```", text: groupTok,
			ents: []Entity{ent(Pre, 0, len(groupTok))}},
		{name: "url group mention", in: "see https://x.io/" + groupTok + " ok",
			text: "see https://x.io/" + groupTok + " ok",
			ents: []Entity{ent(URL, 4, len("https://x.io/")+len(groupTok), "https://x.io/"+groupTok)}},
		{name: "group mention after url", in: "https://x.io " + groupTok, text: "https://x.io " + groupTok,
			ents: []Entity{ent(URL, 0, 12, "https://x.io"), ent(Mention, 13, len(groupTok), groupID)}},
	})
}

func TestParseGroupMentionBoundaries(t *testing.T) {
	for _, next := range []string{"", " ", ".", ",", "!", "?", ")", "]", "\n", "\nnext"} {
		in := "hi " + groupTok + next
		_, ents := Parse(in, []string{groupID})
		want := []Entity{ent(Mention, 3, len(groupTok), groupID)}
		if !reflect.DeepEqual(ents, want) {
			t.Errorf("terminator %q: ents = %+v, want %+v", next, ents, want)
		}
	}
	for _, prev := range []string{"x", "1"} {
		in := prev + groupTok
		if _, ents := Parse(in, []string{groupID}); len(ents) != 0 {
			t.Errorf("preceded by %q: %+v", prev, ents)
		}
	}
	// Only letters and digits are forbidden before a mention.
	if _, ents := Parse("_"+groupTok, []string{groupID}); len(ents) != 1 || ents[0].Data != groupID {
		t.Errorf("underscore prefix: %+v", ents)
	}
}

func TestParseMalformedGroupMentions(t *testing.T) {
	for _, in := range []string{
		"@123@g",
		"@123@g.",
		"@123@g.u",
		"@123@g.usx",
		"@123@g.us2",
		"@123@G.US",
		"@123:5@g.us",
		"@x@g.us",
		"@123 " + "@g.us",
		"x@123@g.us",
		"1@123@g.us",
	} {
		_, ents := Parse(in, []string{"123@g.us", groupID})
		for _, e := range ents {
			if e.Type == Mention {
				t.Errorf("malformed %q parsed as mention %+v", in, e)
			}
		}
	}
}

func TestGroupMentionWithAll(t *testing.T) {
	in := "@all and " + groupTok
	text, ents := ParseWithAll(in, []string{groupID}, true)
	want := []Entity{
		ent(Mention, 0, 4),
		ent(Mention, 9, len(groupTok), groupID),
	}
	if text != in || !reflect.DeepEqual(ents, want) {
		t.Fatalf("ParseWithAll(%q) = %q %+v, want %+v", in, text, ents, want)
	}
	if !strings.Contains(text, groupTok) {
		t.Fatal("token text changed")
	}
	// Without the group-wide flag @all stays plain text.
	text, ents = ParseWithAll(groupTok+" @all", []string{groupID}, false)
	want = []Entity{ent(Mention, 0, len(groupTok), groupID)}
	if !reflect.DeepEqual(ents, want) {
		t.Fatalf("unflagged @all: %q %+v", text, ents)
	}
}

func TestHasMentionAllWithGroupMentions(t *testing.T) {
	for _, in := range []string{
		"@all and " + groupTok,
		"Hi @all! " + groupTok,
		"*@all* " + groupTok,
		"@all @123@g.us",
	} {
		if !HasMentionAll(in) {
			t.Errorf("missed @all in %q", in)
		}
	}
	for _, in := range []string{
		groupTok,
		"@allison " + groupTok,
		"`@all` " + groupTok,
		"```@all``` " + groupTok,
		"https://x.io/@all " + groupTok,
		"foo@all " + groupTok,
		"@all_name " + groupTok,
	} {
		if HasMentionAll(in) {
			t.Errorf("false @all in %q with group mention", in)
		}
	}
}

func TestParseBareMentionTrailingUnderscore(t *testing.T) {
	text, ents := Parse("@1234_", []string{"1234@lid"})
	want := []Entity{ent(Mention, 0, len("@1234"), "1234@lid")}
	if text != "@1234_" || !reflect.DeepEqual(ents, want) {
		t.Fatalf("Parse(@1234_) = %q %+v, want %+v", text, ents, want)
	}
	// The same rule as for a person, so the suffix never shows.
	want = []Entity{ent(Mention, 0, len("@1234@g.us"), "1234@g.us")}
	if _, ents := Parse("@1234@g.us_", nil); !reflect.DeepEqual(ents, want) {
		t.Fatalf("group token before an underscore: %+v, want %+v", ents, want)
	}
}
