package backend

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestMentionJIDsGroupTokens(t *testing.T) {
	cases := map[string][]string{
		"hi @123@g.us":                nil,
		"@123@g.us along @456":        {"456@s.whatsapp.net"},
		"@123@g.us and @456@g.us":     nil,
		"mail a@123@g.us":             nil,
		"see @123@g.usx":              nil,
		"see @123@g.us_":              nil,
		"(@123@g.us), @789":           {"789@s.whatsapp.net"},
		"`@123@g.us` and @789":        {"789@s.whatsapp.net"},
		"https://x.io/@123@g.us @789": {"789@s.whatsapp.net"},
		"@123@g.us @123":              {"123@s.whatsapp.net"},
		"@123":                        {"123@s.whatsapp.net"},
	}
	for in, want := range cases {
		if got := mentionJIDs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("mentionJIDs(%q) = %v, want %v", in, got, want)
		}
	}
	// A partial suffix ("@g", not "@g.us") is not a group token; the existing
	// bare-mention boundary rule still recognises "@123".
	if got, want := mentionJIDs("see @123@g"), []string{"123@s.whatsapp.net"}; !reflect.DeepEqual(got, want) {
		t.Errorf("partial suffix: %v, want %v", got, want)
	}
}

func TestResolveMentionsGroupTokens(t *testing.T) {
	lids := map[string]string{"4242": "4242@lid", "111": "111@lid"}
	got := resolveMentions("hi @4242@g.us and @4242 and @111@g.us", lids)
	if want := []string{"4242@lid"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolveMentions = %v, want %v", got, want)
	}
	if got := resolveMentions("@4242@g.us", nil); len(got) != 0 {
		t.Fatalf("resolveMentions without LIDs = %v", got)
	}
}

func TestMentionSendSkipsGroupToken(t *testing.T) {
	f := newMentionFake(t)
	if _, err := f.b.roster(context.Background(), rosterGroup, 0); err != nil {
		t.Fatal(err)
	}
	ids, _ := f.send(t, rosterGroup, Outgoing{Text: "hi @4242@g.us"})
	if len(ids) != 0 {
		t.Fatalf("group token mentioned users %v", ids)
	}
	ids, _ = f.send(t, rosterGroup, Outgoing{Text: "hi @4242@g.us and @4242"})
	if want := []string{"4242@lid"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("mixed mentions = %v, want %v", ids, want)
	}
	// A group token must not add a derived mention alongside an explicit one.
	ids, _ = f.send(t, rosterGroup, Outgoing{Text: "hi @4242@g.us", Mentions: []string{"999@s.whatsapp.net"}})
	if want := []string{"999@s.whatsapp.net"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("explicit mention = %v, want %v", ids, want)
	}
}

func TestPreviewTextGroupMentions(t *testing.T) {
	full := model.Entity{Type: textfmt.Mention, Offset: 3, Length: len("@123@g.us"), Data: "123@g.us"}
	legacy := model.Entity{Type: textfmt.Mention, Offset: 3, Length: len("@123"), Data: "123@g.us"}
	cases := []struct {
		name string
		m    model.Message
		want string
	}{
		{"raw token no entities", model.Message{Kind: model.KindText, Text: "hi @123@g.us"}, "hi @123"},
		{"two group tokens", model.Message{Kind: model.KindText, Text: "@123@g.us and @456@g.us"}, "@123 and @456"},
		{"stored group entity", model.Message{Kind: model.KindText, Text: "hi @123@g.us", Entities: []model.Entity{full}}, "hi @123"},
		{"legacy partial entity", model.Message{Kind: model.KindText, Text: "hi @123@g.us", Entities: []model.Entity{legacy}}, "hi @123"},
		{"user mention unchanged", model.Message{Kind: model.KindText, Text: "hi @123 and @456",
			Entities: []model.Entity{{Type: textfmt.Mention, Offset: 3, Length: 4, Data: "123@s.whatsapp.net"}}}, "hi @123 and @456"},
		{"email unchanged", model.Message{Kind: model.KindText, Text: "mail a@123@g.us"}, "mail a@123@g.us"},
		{"malformed token unchanged", model.Message{Kind: model.KindText, Text: "see @123@g.usx"}, "see @123@g.usx"},
		{"multiline trim", model.Message{Kind: model.KindText, Text: "  hi @123@g.us  \nsecond @456@g.us"}, "hi @123"},
		{"image caption", model.Message{Kind: model.KindImage, Text: "look @123@g.us"}, "📷 look @123"},
		{"video caption", model.Message{Kind: model.KindVideo, Text: "@123@g.us clip"}, "🎥 @123 clip"},
		{"poll", model.Message{Kind: model.KindPoll, Text: "Q @123@g.us"}, "📊 Q @123"},
		{"contact", model.Message{Kind: model.KindContact, Text: "@123@g.us\nmore"}, "👤 @123"},
		{"long stripped before cap", model.Message{Kind: model.KindText, Text: strings.Repeat("a", 115) + " @123@g.us"},
			strings.Repeat("a", 115) + " @123"},
		{"cap still applies after stripping", model.Message{Kind: model.KindText, Text: strings.Repeat("é", 200) + " @123@g.us"},
			strings.Repeat("é", 120) + "…"},
		{"deleted", model.Message{Kind: model.KindText, Deleted: true, Text: "hi @123@g.us"}, "This message was deleted"},
		{"deleted kind", model.Message{Kind: model.KindDeleted, Text: "@123@g.us"}, "This message was deleted"},
	}
	for _, c := range cases {
		if got := previewText(c.m); got != c.want {
			t.Errorf("%s: previewText = %q, want %q", c.name, got, c.want)
		}
	}
	// The suffix is stripped before the cap is applied: 111 runes + the raw
	// token exceeds previewRunes, but the stripped preview fits without an
	// ellipsis. Truncating first would cut inside the suffix.
	long := strings.Repeat("é", 111) + " @123@g.us"
	if got, want := previewText(model.Message{Kind: model.KindText, Text: long}),
		strings.Repeat("é", 111)+" @123"; got != want {
		t.Fatalf("straddling token preview = %q, want %q", got, want)
	}
}
