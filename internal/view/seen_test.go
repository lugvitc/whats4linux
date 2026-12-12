package view

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// I4: counting follows "focused AND open".
func TestSeenChatCounting(t *testing.T) {
	if SeenChat("a@s.whatsapp.net", true) != "a@s.whatsapp.net" || SeenChat("a@s.whatsapp.net", false) != "" || SeenChat("", true) != "" {
		t.Fatal("SeenChat")
	}
	m := model.Message{ChatID: "a@s.whatsapp.net", ID: "1", At: time.Unix(100, 0), Text: "hi"}
	chats := []model.Chat{{ID: "a@s.whatsapp.net"}}
	if got := ApplyNewMessage(chats, m, SeenChat("a@s.whatsapp.net", true), ""); got[0].Unread != 0 {
		t.Fatalf("focused+open counted: %d", got[0].Unread)
	}
	if got := ApplyNewMessage(chats, m, SeenChat("a@s.whatsapp.net", false), ""); got[0].Unread != 1 {
		t.Fatalf("unfocused+open not counted: %d", got[0].Unread)
	}
	if got := ApplyNewMessage(chats, m, SeenChat("b@s.whatsapp.net", true), ""); got[0].Unread != 1 {
		t.Fatalf("other chat not counted: %d", got[0].Unread)
	}
}
