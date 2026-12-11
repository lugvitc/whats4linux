package view

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestPlaceholderPreviewBubble(t *testing.T) {
	ph := map[model.MessageKind]string{
		model.KindImage: "📷 Photo", model.KindVideo: "🎥 Video", model.KindAudio: "🎵 Audio",
		model.KindDocument: "📄 Document", model.KindSticker: "Sticker", model.KindPoll: "📊 Poll",
		model.KindLocation: "📍 Location", model.KindContact: "👤 Contact",
		model.KindDeleted: "🚫 This message was deleted", model.KindUnsupported: "Unsupported message",
		model.KindText: "", model.MessageKind(99): "",
	}
	for k, want := range ph {
		if got := Placeholder(k, ""); got != want {
			t.Errorf("Placeholder(%d)=%q want %q", k, got, want)
		}
	}
	if got := Placeholder(model.KindDocument, "a.pdf"); got != "📄 a.pdf" {
		t.Errorf("doc name: %q", got)
	}

	pv := []struct {
		name string
		c    model.Chat
		want string
	}{
		{"text", model.Chat{LastMessage: "hello"}, "hello"},
		{"multiline", model.Chat{LastMessage: "a\nb\r\nc"}, "a b c"},
		{"caption", model.Chat{LastKind: model.KindImage, LastMessage: "sunset"}, "📷 Photo: sunset"},
		{"no caption", model.Chat{LastKind: model.KindImage}, "📷 Photo"},
		{"group", model.Chat{Kind: model.ChatGroup, LastSender: "Bob", LastMessage: "hi"}, "Bob: hi"},
		{"group from me", model.Chat{Kind: model.ChatGroup, LastSender: "Bob", LastFromMe: true, LastMessage: "hi"}, "hi"},
		{"group no sender", model.Chat{Kind: model.ChatGroup, LastMessage: "hi"}, "hi"},
		{"group media", model.Chat{Kind: model.ChatGroup, LastSender: "Bob", LastKind: model.KindAudio}, "Bob: 🎵 Audio"},
		{"direct ignores sender", model.Chat{LastSender: "Bob", LastMessage: "hi"}, "hi"},
		{"empty", model.Chat{}, ""},
	}
	for _, c := range pv {
		if got := PreviewText(c.c); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}

	bt := []struct {
		m    model.Message
		want string
	}{
		{model.Message{Kind: model.KindText, Text: "a\nb"}, "a\nb"},
		{model.Message{Kind: model.KindImage, Text: "cap"}, "📷 Photo\ncap"},
		{model.Message{Kind: model.KindImage}, "📷 Photo"},
		{model.Message{Kind: model.KindDocument, FileName: "x.txt", Text: "see"}, "📄 x.txt\nsee"},
		{model.Message{Kind: model.KindDeleted}, "🚫 This message was deleted"},
	}
	for _, c := range bt {
		if got := BubbleText(c.m); got != c.want {
			t.Errorf("BubbleText(%+v)=%q want %q", c.m, got, c.want)
		}
	}
}
