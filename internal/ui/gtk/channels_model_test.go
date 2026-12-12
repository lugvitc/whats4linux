package gtkui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func chatIDs(cs []model.Chat) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func TestChannelRows(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	chats := []model.Chat{
		{ID: "c@newsletter", Name: "City Weather ⛅", LastAt: t0.Add(-time.Hour), Kind: model.ChatNewsletter},
		{ID: "a@newsletter", Name: "Tech Daily 📰", LastAt: t0, Kind: model.ChatNewsletter},
		{ID: "b@newsletter", Name: "Indie Music", LastAt: t0.Add(-time.Hour), Kind: model.ChatNewsletter},
		{ID: "e@newsletter", Name: "Indie Music", LastAt: t0.Add(-time.Hour), Kind: model.ChatNewsletter},
		{ID: "d@newsletter", Name: "हिन्दी समाचार", Kind: model.ChatNewsletter},
		{ID: "0@newsletter", Name: "Indie Music", LastAt: t0.Add(-time.Hour), Kind: model.ChatNewsletter},
	}
	orig := slices.Clone(chats)
	cases := []struct {
		q    string
		want []string
	}{
		{"", []string{"a@newsletter", "c@newsletter", "0@newsletter", "b@newsletter", "e@newsletter", "d@newsletter"}},
		{"  ", []string{"a@newsletter", "c@newsletter", "0@newsletter", "b@newsletter", "e@newsletter", "d@newsletter"}},
		{"INDIE", []string{"0@newsletter", "b@newsletter", "e@newsletter"}},
		{" tech ", []string{"a@newsletter"}},
		{"📰", []string{"a@newsletter"}},
		{"समाचार", []string{"d@newsletter"}},
		{"nothing", []string{}},
		{strings.Repeat("q", 10<<10), []string{}},
	}
	for _, tc := range cases {
		got := channelRows(chats, tc.q)
		if got == nil {
			t.Fatalf("%q: nil", tc.q)
		}
		if !slices.Equal(chatIDs(got), tc.want) {
			t.Errorf("channelRows(%q) = %v, want %v", tc.q, chatIDs(got), tc.want)
		}
	}
	if !slices.EqualFunc(chats, orig, func(a, b model.Chat) bool { return a.ID == b.ID && a.Name == b.Name }) {
		t.Fatal("input mutated")
	}
	if got := channelRows(nil, ""); got == nil || len(got) != 0 {
		t.Fatalf("nil input: %v", got)
	}
}

func TestChannelHelpers(t *testing.T) {
	for id, want := range map[string]bool{
		"1@newsletter": true, "1@g.us": false, "": false, "status@broadcast": false, "x@s.whatsapp.net": false,
	} {
		if isChannelID(id) != want {
			t.Errorf("isChannelID(%q) != %v", id, want)
		}
	}
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	chats := []model.Chat{{ID: "a@newsletter", Name: "A", Kind: model.ChatNewsletter, LastAt: t0}}
	up := upsertChannel(chats, model.Chat{ID: "a@newsletter", Name: "A2", Kind: model.ChatNewsletter})
	if len(up) != 1 || up[0].Name != "A2" || chats[0].Name != "A" {
		t.Fatalf("upsert replace: %+v (input %+v)", up, chats)
	}
	up = upsertChannel(chats, model.Chat{ID: "b@newsletter", Name: "B"})
	if len(up) != 2 || up[1].ID != "b@newsletter" || len(chats) != 1 {
		t.Fatalf("upsert append: %+v", up)
	}
	if up := upsertChannel(nil, model.Chat{ID: "x@newsletter"}); len(up) != 1 {
		t.Fatalf("upsert nil: %+v", up)
	}

	m := model.Message{ID: "m1", ChatID: "a@newsletter", Text: "news", At: t0.Add(time.Minute), SenderName: "A"}
	out, ok := applyChannelMessage(chats, m, "")
	if !ok || len(out) != 1 || out[0].LastMessage != "news" || out[0].Unread != 1 || !out[0].LastAt.Equal(m.At) {
		t.Fatalf("apply: ok=%v %+v", ok, out)
	}
	if chats[0].Unread != 0 || chats[0].LastMessage != "" {
		t.Fatal("apply mutated the input")
	}
	if out, _ := applyChannelMessage(chats, m, "a@newsletter"); out[0].Unread != 0 {
		t.Fatalf("open channel counted unread: %+v", out[0])
	}
	if out, ok := applyChannelMessage(chats, model.Message{ChatID: "zz@newsletter"}, ""); ok || len(out) != 1 {
		t.Fatalf("unknown channel: ok=%v %+v", ok, out)
	}
}
