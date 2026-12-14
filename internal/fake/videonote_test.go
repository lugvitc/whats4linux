package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestApplyLastVideoNoteRevokedAndKinds(t *testing.T) {
	c := model.Chat{LastVideoNote: true}
	applyLast(&c, model.Message{Kind: model.KindVideo, Deleted: true, Media: &model.Media{VideoNote: true}})
	if c.LastVideoNote || c.LastKind != model.KindVideo {
		// LastKind mirrors m.Kind in the fake; only the media flags follow the
		// displayed (revoked) message
		t.Fatalf("revoked note: %+v", c)
	}
	applyLast(&c, model.Message{Kind: model.KindText, Media: &model.Media{VideoNote: true}})
	if c.LastVideoNote {
		t.Fatal("text flagged as note")
	}
}

func TestRefreshSummaryEmptyClearsVideoNote(t *testing.T) {
	b := newMB(t, "m3")
	b.mu.Lock()
	b.chats[M3DirectID].LastVideoNote = true
	b.msgs[M3DirectID] = nil
	b.refreshSummaryLocked(M3DirectID)
	got := b.chats[M3DirectID].LastVideoNote
	b.mu.Unlock()
	if got {
		t.Fatal("empty summary kept the video-note flag")
	}
}
