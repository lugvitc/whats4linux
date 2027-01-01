package textfmt

import (
	"strings"
	"testing"
)

// Each text has its token between brackets; none means there is no token.
func TestMentionToken(t *testing.T) {
	for _, tc := range []struct {
		in    string
		group bool
	}{
		{"[@123]", false},
		{"[@123@g.us]", true},
		{"[@123@g.us].", true},
		{"see [@123@g.us], [@456].", true},
		{"([@123@g.us])", true},
		{"*[@123@g.us]*", true},
		{"_[@123@g.us]_", true},
		{"~[@123@g.us]~", true},
		{"[@123@g.us]\nnext", true},
		{"🎉[@123@g.us]🎉", true},
		{"[@123@g.us] [@456@g.us]", true},
		// Old groups: the creator's number and a time.
		{"[@919800000001-1500000000@g.us]", true},
		{"[@919800000001]-1500000000", false},
		{"[@919800000001]-@g.us", false},
		// Written without spaces.
		{"请[@123@g.us]看", true},
		{"דברו[@123@g.us]כאן", true},
		{"ใน[@123@g.us]นะ", true},
		// A person's token has no ending of its own.
		{"请@123", false},
		{"@123看", false},
		{"[@123]@g", false},
		{"[@123]@g.US", false},
		{"[@" + strings.Repeat("9", 70000) + "@g.us]", true},
		// Addresses, longer words, nothing to mention.
		{"a@123@g.us", false},
		{"1@123@g.us", false},
		{"@123@g.us2", false},
		{"@123@g.usx", false},
		{"@919800000001-1500000000@g.usx", false},
		{"@abc@g.us", false},
		{"@-123@g.us", false},
		{"@@g.us", false},
		{"123@g.us", false},
		{"@", false},
		{"", false},
	} {
		in := strings.NewReplacer("[", "", "]", "").Replace(tc.in)
		var marked strings.Builder
		groups := 0
		for i := 0; i < len(in); i++ {
			end, group := MentionToken(in, i)
			if end == 0 {
				marked.WriteByte(in[i])
				continue
			}
			if group {
				groups++
			}
			marked.WriteString("[" + in[i:end] + "]")
			i = end - 1
		}
		if got := marked.String(); got != tc.in {
			t.Errorf("tokens %.80q, want %.80q", got, tc.in)
		}
		if (groups > 0) != tc.group {
			t.Errorf("%.80q: %d groups, want group %v", tc.in, groups, tc.group)
		}
	}
	for _, at := range []int{-1, 4, 5} {
		if end, _ := MentionToken("@123", at); end != 0 {
			t.Errorf("token at %d ends at %d", at, end)
		}
	}
}

// A message may mention a person and a group with the same digits.
func TestParseOldGroupAndPerson(t *testing.T) {
	const person, group = "919800000001@s.whatsapp.net", "919800000001-1500000000@g.us"
	runParseCases(t, []parseCase{
		{name: "creator is not mentioned", in: "@" + group, mentions: []string{person},
			text: "@" + group, ents: []Entity{ent(Mention, 0, len(group)+1, group)}},
		{name: "creator and group", in: "@919800000001 @" + group, mentions: []string{person},
			text: "@919800000001 @" + group, ents: []Entity{
				ent(Mention, 0, 13, person), ent(Mention, 14, len(group)+1, group)}},
		{name: "broken group is no person", in: "@123@g.us2", mentions: []string{"123@lid"}, text: "@123@g.us2"},
	})
}

func TestMentionedPeople(t *testing.T) {
	for in, want := range map[string]string{
		"":                         "",
		"@":                        "",
		"no one at a@12":           "",
		"@1 @2, *@1* and _@3_":     "1 2 3",
		"@1@g.us @1 @2@g.us":       "1",
		"@1-5@g.us @2-5@g.usx":     "",
		"🎉@1 请@2@g.us看 @3\n@4":     "1 3 4",
		"@12a @12é @a @3@g @4@lid": "3 4",
	} {
		if got := strings.Join(MentionedPeople(in), " "); got != want {
			t.Errorf("people in %q: %q, want %q", in, got, want)
		}
	}
}
