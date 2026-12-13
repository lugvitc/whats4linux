package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// applyLast fills the chat-list media fields like the store does.
func TestApplyLastMediaFields(t *testing.T) {
	var c model.Chat
	applyLast(&c, model.Message{Kind: model.KindDocument, FileName: "a.pdf"})
	if c.LastFileName != "a.pdf" || c.LastGIF {
		t.Fatalf("doc %+v", c)
	}
	applyLast(&c, model.Message{Kind: model.KindVideo, Media: &model.Media{GIF: true}})
	if c.LastFileName != "" || !c.LastGIF {
		t.Fatalf("gif %+v", c)
	}
	applyLast(&c, model.Message{Kind: model.KindText, Text: "hi"})
	if c.LastFileName != "" || c.LastGIF {
		t.Fatalf("text %+v", c)
	}
}
