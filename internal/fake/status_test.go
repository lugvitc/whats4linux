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

// MarkStatusViewed records its calls; StatusUpdates reports the viewed
// updates of each group.
func TestStatusMarkViewed(t *testing.T) {
	b := newTB(t, Options{Scenario: "m5", Seed: 1, MediaDir: t.TempDir()})
	ctx := context.Background()
	if err := b.MarkStatusViewed(ctx, M5StatusIDs[2], "m5-st-two-a"); err != nil {
		t.Fatal(err)
	}
	if got := b.StatusViewCalls(); len(got) != 1 || got[0] != (StatusViewCall{Poster: M5StatusIDs[2], ID: "m5-st-two-a"}) {
		t.Fatalf("calls %+v", got)
	}
	gs, err := b.StatusUpdates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		want := 0
		if g.SenderID == M5StatusIDs[2] {
			want = 1
		}
		if len(g.Viewed) != want || (want == 1 && g.Viewed[0] != "m5-st-two-a") {
			t.Fatalf("%s viewed %v", g.SenderID, g.Viewed)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.MarkStatusViewed(cctx, "", "x"); err == nil {
		t.Fatal("cancelled context")
	}
	_ = b.Close()
	if err := b.MarkStatusViewed(ctx, "", "x"); err == nil {
		t.Fatal("closed")
	}
	if len(b.StatusViewCalls()) != 1 {
		t.Fatal("failed calls recorded")
	}
}
