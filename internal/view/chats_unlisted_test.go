package view

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestListedChatID(t *testing.T) {
	cases := map[string]bool{
		"":                              false,
		"status@broadcast":              false,
		"123456789@broadcast":           false,
		"120363000000000000@newsletter": false,
		"STATUS@BROADCAST":              false,
		"a@s.whatsapp.net":              true,
		"123@lid":                       true,
		"g@g.us":                        true,
		"bot@bot":                       true,
	}
	for id, want := range cases {
		if got := ListedChatID(id); got != want {
			t.Errorf("ListedChatID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestListedChat(t *testing.T) {
	cases := []struct {
		c    model.Chat
		want bool
	}{
		{model.Chat{ID: "a@s.whatsapp.net"}, true},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, true},
		{model.Chat{ID: "status@broadcast", Kind: model.ChatBroadcast}, false},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatNewsletter}, false},
		{model.Chat{ID: "x@s.whatsapp.net", Kind: model.ChatBroadcast}, false},
		{model.Chat{ID: "y@s.whatsapp.net", Kind: model.ChatNewsletter}, false},
		{model.Chat{ID: "status@broadcast"}, false},
	}
	for _, tc := range cases {
		if got := ListedChat(tc.c); got != tc.want {
			t.Errorf("ListedChat(%+v) = %v, want %v", tc.c, got, tc.want)
		}
	}
}
