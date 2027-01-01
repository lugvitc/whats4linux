package gtkui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestRichTextGroupMentionColors(t *testing.T) {
	spans := []view.AttrSpan{
		{Start: 0, End: 4, Mention: "123@s.whatsapp.net"},
		{Start: 5, End: 10, Mention: "12036336714014632@g.us"},
		{Start: 11, End: 20, Link: "https://x.io"},
	}
	got := attrSpecs(spans, textStyle{})
	want := []attrSpec{
		{kind: attrForeground, start: 0, end: 4, color: "#027eb5"},
		{kind: attrForeground, start: 5, end: 10, color: "#087843"},
		{kind: attrForeground, start: 11, end: 20, color: "#087843"},
		{kind: attrUnderline, start: 11, end: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("light specs\n got %+v\nwant %+v", got, want)
	}
	if got[1].color != linkColorLight {
		t.Fatalf("group mention color %q, want link green %q", got[1].color, linkColorLight)
	}
	got = attrSpecs(spans, textStyle{dark: true})
	want = []attrSpec{
		{kind: attrForeground, start: 0, end: 4, color: "#53bdeb"},
		{kind: attrForeground, start: 5, end: 10, color: "#21c063"},
		{kind: attrForeground, start: 11, end: 20, color: "#21c063"},
		{kind: attrUnderline, start: 11, end: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dark specs\n got %+v\nwant %+v", got, want)
	}
	if got[1].color != linkColorDark {
		t.Fatalf("dark group mention color %q, want link green %q", got[1].color, linkColorDark)
	}
}

func TestGroupMentionTargets(t *testing.T) {
	const (
		group = "123@g.us"
		user  = "456@s.whatsapp.net"
	)
	text, ents := textfmt.Parse("👋 @123@g.us and @456", []string{user})
	names := func(jid string) (string, bool) {
		switch jid {
		case group:
			return "Group Chat", true
		case user:
			return "Sam Lee", true
		}
		return "", false
	}
	shown, spans := view.RichTextWithNames(text, ents, names)
	if want := "👋 @Group Chat and @Sam Lee"; shown != want {
		t.Fatalf("shown %q, want %q", shown, want)
	}
	for _, tc := range []struct {
		part string
		want textTarget
	}{
		{"Group", textTarget{}},
		{"Chat", textTarget{}},
		{"Sam", textTarget{jid: user}},
		{"Lee", textTarget{jid: user}},
		{"and", textTarget{}},
	} {
		if got := targetAt(spans, strings.Index(shown, tc.part)); got != tc.want {
			t.Errorf("target at %q in %q = %+v, want %+v", tc.part, shown, got, tc.want)
		}
	}

	// Unknown group names still show digits without the suffix and are not
	// clickable profile targets.
	text, ents = textfmt.Parse("@777@g.us", nil)
	shown, spans = view.RichTextWithNames(text, ents, nil)
	if shown != "@777" || strings.Contains(shown, "@g.us") {
		t.Fatalf("fallback shown %q", shown)
	}
	if got := targetAt(spans, 0); got != (textTarget{}) {
		t.Fatalf("fallback group target %+v", got)
	}
}
