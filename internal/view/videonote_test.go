package view

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestPreviewVideoNote(t *testing.T) {
	c := model.Chat{Kind: model.ChatDirect, LastKind: model.KindVideo, LastVideoNote: true}
	if got := PreviewText(c); got != "🎥 Video note" {
		t.Fatalf("%q", got)
	}
	c.Kind, c.LastSender = model.ChatGroup, "Ann"
	if got := PreviewText(c); got != "Ann: 🎥 Video note" {
		t.Fatalf("group %q", got)
	}
	// The flag only matters for videos; a plain video keeps its label.
	c.LastVideoNote = false
	if got := PreviewText(c); got != "Ann: 🎥 Video" {
		t.Fatalf("video %q", got)
	}
	c.LastKind, c.LastVideoNote, c.LastMessage = model.KindImage, true, "cap"
	if got := PreviewText(c); got != "Ann: 📷 Photo: cap" {
		t.Fatalf("image %q", got)
	}
}
