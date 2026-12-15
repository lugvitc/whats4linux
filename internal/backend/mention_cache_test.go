package backend

import (
	"context"
	"errors"
	"go.mau.fi/whatsmeow/types"
	"os"
	"testing"
	"time"
)

func TestMentionSnapshot(t *testing.T) {
	f := newMentionFake(t)
	ctx := context.Background()
	b := f.b
	ms, err := b.GroupMembers(ctx, rosterGroup)
	if err != nil || len(ms) != 4 {
		t.Fatalf("members %v %v", ms, err)
	}
	path := b.mentionPath(rosterGroup)
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("private snapshot %v %v", st, err)
	}
	if _, err = b.GroupMembers(ctx, rosterGroup); err != nil || f.fetches.Load() != 1 {
		t.Fatalf("repeat: %d fetches, error %v", f.fetches.Load(), err)
	}
	// A fresh session with the same account and disk cache.
	next := newMentionFake(t)
	next.b.paths.mentions = b.paths.mentions
	if got := next.b.CachedGroupMembers(ctx, rosterGroup); len(got) != len(ms) || next.fetches.Load() != 0 {
		t.Fatalf("cold local suggestions: %+v", got)
	}
	if _, ok := next.b.cachedRoster(rosterGroup); ok {
		t.Fatal("disk data used as authoritative membership")
	}
	if got := next.b.CachedGroupMembers(ctx, "1234@g.us"); len(got) > 0 {
		t.Fatal("cross-group suggestions")
	}
	next.clk.add(25 * time.Hour)
	if got := next.b.CachedGroupMembers(ctx, rosterGroup); len(got) > 0 {
		t.Fatal("expired suggestions")
	}
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := next.b.CachedGroupMembers(ctx, rosterGroup); len(got) > 0 {
		t.Fatal("invalid snapshot")
	}
}

func TestMentionSnapshotLIDDuringRefresh(t *testing.T) {
	f := newMentionFake(t)
	b := f.b
	ctx := context.Background()
	if _, err := b.GroupMembers(ctx, rosterGroup); err != nil {
		t.Fatal(err)
	}
	next := newMentionFake(t)
	next.b.paths.mentions = b.paths.mentions
	next.setInfo(func() (*types.GroupInfo, error) { return nil, errors.New("offline") })
	if got := next.b.CachedGroupMembers(ctx, rosterGroup); len(got) == 0 {
		t.Fatal("no offline contacts")
	}
	got, _ := next.send(t, rosterGroup, Outgoing{Text: "Hi @4242"})
	if len(got) != 1 || got[0] != "4242@lid" {
		t.Fatalf("wrong outgoing mention %v", got)
	}
	next.b.tasks.Wait()
	next.b.markGroupLeft(next.b.cur(), rosterGroup)
	if _, err := os.Stat(b.mentionPath(rosterGroup)); !os.IsNotExist(err) {
		t.Fatalf("snapshot survived leaving group: %v", err)
	}
}
