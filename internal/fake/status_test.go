package fake

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The m5 status updates are stored as status@broadcast messages, so the
// UI's FetchMedia/MediaThumbnail calls find them (as with the real
// backend).
func TestStatusMediaFetchable(t *testing.T) {
	b := newTB(t, Options{Scenario: "m5", Seed: 1, MediaDir: t.TempDir()})
	ctx := context.Background()
	md, err := b.FetchMedia(ctx, model.StatusBroadcastJID, "m5-st-image")
	if err != nil || md.State != model.MediaReady || md.LocalPath == "" {
		t.Fatalf("FetchMedia %+v %v", md, err)
	}
	if p, err := b.MediaThumbnail(ctx, model.StatusBroadcastJID, "m5-st-image"); err != nil || p == "" {
		t.Fatalf("MediaThumbnail %q %v", p, err)
	}
	if _, err := b.FetchMedia(ctx, model.StatusBroadcastJID, "m5-st-text"); err == nil {
		t.Fatal("a text status has no media")
	}
	gs, err := b.StatusUpdates(ctx)
	if err != nil || len(gs) != 3 {
		t.Fatalf("StatusUpdates %d %v", len(gs), err)
	}
	// status@broadcast is not a chat of the list.
	chats, err := b.ListChats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if c.ID == model.StatusBroadcastJID {
			t.Fatal("status@broadcast listed as a chat")
		}
	}
}
