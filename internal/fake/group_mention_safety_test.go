package fake

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestFakeMentionGroupTokens(t *testing.T) {
	cases := map[string][]string{
		"@123@g.us":                nil,
		"hi @123@g.us and @456":    {"456@s.whatsapp.net"},
		"a@123@g.us":               nil,
		"x@2":                      nil,
		"@1 @1 @ @a @2abc":         {"1@s.whatsapp.net"},
		"@123@g.usx @123@g.us_ @7": {"7@s.whatsapp.net"},
		"@123":                     {"123@s.whatsapp.net"},
		"@919800000001-15@g.us":    nil,
	}
	for in, want := range cases {
		if got := mentionJIDs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("mentionJIDs(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestFakeSendGroupMentionNotPhoneMention(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{StatusStep: 1 << 40})
	m, err := b.SendText(ctx, GroupChatID, "hi @123@g.us and @919800100101")
	if err != nil {
		t.Fatal(err)
	}
	if m.Text != "hi @123@g.us and @919800100101" {
		t.Fatalf("text = %q", m.Text)
	}
	var got []string
	for _, e := range m.Entities {
		if e.Type != textfmt.Mention || strings.HasSuffix(e.Data, "@g.us") {
			// textfmt may synthesize a group Mention entity (Data "<digits>@g.us")
			// for the group token; only user mentions come from mentionJIDs.
			continue
		}
		got = append(got, e.Data)
	}
	if want := []string{"919800100101@s.whatsapp.net"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("mentions = %v, want %v (entities %+v)", got, want, m.Entities)
	}
	// The group-like token must not resolve to a LID member either.
	b2 := newMB(t, "m3")
	lid := "237128834596345"
	m2, err := b2.SendText(ctx, M3GroupID, "@"+lid+"@g.us")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range m2.Entities {
		if e.Type == textfmt.Mention && !strings.HasSuffix(e.Data, "@g.us") {
			t.Fatalf("group token became non-group mention %+v", e)
		}
	}
}
