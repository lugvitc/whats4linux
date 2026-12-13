package view

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func tlIDs(msgs []model.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.ID
	}
	return out
}

// A busy group: 100 messages stamped in the same second (plus a few in the
// seconds around it) are stored, then reach the timeline (carrying the
// store's arrival sequence, as the backend publishes them) in random order.
// The live timeline must list them exactly as the store pages them (ts,
// then seq), so a later refetch does not reorder what the user sees.
func TestBurstOrdering(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	const chat = "120363000000000001@g.us"
	kind := model.ChatGroup
	if err := s.UpsertChat(store.ChatPatch{JID: chat, Kind: &kind}); err != nil {
		t.Fatal(err)
	}
	base := time.Unix(1_800_000_000, 0)
	var msgs []model.Message
	for i := range 100 {
		// IDs as WhatsApp makes them: random hex, unrelated to arrival.
		id := fmt.Sprintf("3EB0%08X", uint32(i*2654435761))
		msgs = append(msgs, model.Message{ID: id, ChatID: chat, SenderID: fmt.Sprintf("91%010d@s.whatsapp.net", i%7),
			At: base, Kind: model.KindText, Text: fmt.Sprintf("m%d", i), Status: model.StatusRead})
	}
	for i := range 6 {
		msgs = append(msgs, model.Message{ID: fmt.Sprintf("Z%d", i), ChatID: chat, SenderID: "1@s.whatsapp.net",
			At: base.Add(time.Duration(i-3) * time.Second), Kind: model.KindText, Text: "edge"})
	}
	for _, m := range msgs {
		if err := s.SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := s.Messages(chat, 200, nil)
	if err != nil || len(stored) != len(msgs) {
		t.Fatalf("stored %d %v", len(stored), err)
	}

	rng := rand.New(rand.NewPCG(7, 11))
	for round := range 5 {
		arrival := slices.Clone(stored)
		rng.Shuffle(len(arrival), func(i, j int) { arrival[i], arrival[j] = arrival[j], arrival[i] })
		var live []model.Message
		for _, m := range arrival {
			live = AppendNew(live, m)
		}
		if got, want := tlIDs(live), tlIDs(stored); !slices.Equal(got, want) {
			t.Fatalf("round %d: live order differs from store paging order\n got %v\nwant %v", round, got, want)
		}
		// Rows follow the same order.
		var rowIDs []string
		for _, r := range BuildRows(live, base) {
			if r.Kind == RowMessage {
				rowIDs = append(rowIDs, r.Msg.ID)
			}
		}
		if !slices.Equal(rowIDs, tlIDs(stored)) {
			t.Fatalf("round %d: rows out of order", round)
		}
	}
}

func TestAppendNewReplacesAndReorders(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	cur := []model.Message{
		{ID: "a", At: t0, Status: model.StatusRead},
		{ID: "b", At: t0.Add(time.Second), Status: model.StatusPending, Text: "x"},
		{ID: "c", At: t0.Add(2 * time.Second)},
	}
	// Same ID with a newer time moves to its new place; status never goes back.
	out := AppendNew(cur, model.Message{ID: "b", At: t0.Add(3 * time.Second), Status: model.StatusSent, Text: "y"})
	if got := tlIDs(out); !slices.Equal(got, []string{"a", "c", "b"}) || out[2].Status != model.StatusSent || out[2].Text != "y" {
		t.Fatalf("moved %v %+v", got, out[2])
	}
	out = AppendNew(out, model.Message{ID: "b", At: t0.Add(3 * time.Second), Status: model.StatusPending})
	if out[2].Status != model.StatusSent {
		t.Fatalf("status went back: %v", out[2].Status)
	}
	// Older than everything goes first; cur untouched.
	out = AppendNew(cur, model.Message{ID: "0", At: t0.Add(-time.Second)})
	if got := tlIDs(out); !slices.Equal(got, []string{"0", "a", "b", "c"}) {
		t.Fatalf("prepend %v", got)
	}
	if got := tlIDs(cur); !slices.Equal(got, []string{"a", "b", "c"}) || cur[1].Text != "x" {
		t.Fatalf("input modified %v", got)
	}
}

func TestReplaceMessage(t *testing.T) {
	cur := []model.Message{{ID: "a", Text: "old", Status: model.StatusRead}, {ID: "b"}}
	out, ok := ReplaceMessage(cur, model.Message{ID: "a", Text: "new", Edited: true, Status: model.StatusSent})
	if !ok || out[0].Text != "new" || !out[0].Edited || out[0].Status != model.StatusRead {
		t.Fatalf("replace %+v %v", out[0], ok)
	}
	if cur[0].Text != "old" {
		t.Fatal("input modified")
	}
	out, ok = ReplaceMessage(cur, model.Message{ID: "a", Status: model.StatusPlayed})
	if !ok || out[0].Status != model.StatusPlayed {
		t.Fatalf("status advance %+v", out[0])
	}
	if out, ok := ReplaceMessage(cur, model.Message{ID: "zz"}); ok || len(out) != 2 {
		t.Fatal("unknown id replaced")
	}
}

func TestMarkDeleted(t *testing.T) {
	cur := []model.Message{{ID: "a", Text: "x"}, {ID: "b", Deleted: true}, {ID: "c"}}
	out, ok := MarkDeleted(cur, []string{"a", "b", "zz"})
	if !ok || !out[0].Deleted || !out[1].Deleted || out[2].Deleted {
		t.Fatalf("mark %+v %v", out, ok)
	}
	if cur[0].Deleted {
		t.Fatal("input modified")
	}
	if _, ok := MarkDeleted(cur, []string{"b", "zz"}); ok {
		t.Fatal("already deleted / unknown reported a change")
	}
	if _, ok := MarkDeleted(nil, nil); ok {
		t.Fatal("empty reported a change")
	}
}

// An edit from the backend comes from store.Message, which has no sender
// name: the loaded one is kept (else a group bubble shows "~ Unknown").
func TestReplaceMessageKeepsSenderName(t *testing.T) {
	cur := []model.Message{{ID: "a", SenderID: "1@s.whatsapp.net", SenderName: "Dad", Text: "old"}}
	out, ok := ReplaceMessage(cur, model.Message{ID: "a", Text: "new", Edited: true})
	if !ok || out[0].SenderName != "Dad" || out[0].SenderID != "1@s.whatsapp.net" || out[0].Text != "new" {
		t.Fatalf("edit %+v", out[0])
	}
	out, _ = ReplaceMessage(cur, model.Message{ID: "a", SenderID: "2@s.whatsapp.net", SenderName: "Mom"})
	if out[0].SenderName != "Mom" || out[0].SenderID != "2@s.whatsapp.net" {
		t.Fatalf("non-empty names replaced %+v", out[0])
	}
	if got := AppendNew(cur, model.Message{ID: "a", Text: "x"}); got[0].SenderName != "Dad" {
		t.Fatalf("AppendNew dropped the name %+v", got[0])
	}
}

func TestMergeMessages(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	cur := []model.Message{
		{ID: "a", At: t0, SenderName: "Dad", Status: model.StatusRead},
		{ID: "c", At: t0.Add(2 * time.Second), Text: "old"},
	}
	page := []model.Message{
		{ID: "c", At: t0.Add(2 * time.Second), Text: "edited"},
		{ID: "b", At: t0.Add(time.Second)},
		{ID: "a", At: t0, Status: model.StatusSent},
		{ID: "d", At: t0.Add(2 * time.Second)},
	}
	out := MergeMessages(cur, page)
	if got := tlIDs(out); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("order %v", got)
	}
	if out[0].Status != model.StatusRead || out[0].SenderName != "Dad" || out[2].Text != "edited" {
		t.Fatalf("merged %+v", out)
	}
	if cur[1].Text != "old" || len(cur) != 2 {
		t.Fatal("input modified")
	}
	if len(MergeMessages(nil, nil)) != 0 {
		t.Fatal("empty merge")
	}
}

// A copy with another time (an own message moved to the server's time) is
// re-placed in timeline order; a zero time keeps the old one and the place.
func TestReplaceMessageRetime(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 16, 9, 0, 0, time.UTC)
	cur := []model.Message{{ID: "a", At: t0}, {ID: "own", At: t0.Add(time.Second), Seq: 7}, {ID: "b", At: t0.Add(time.Minute)}}
	out, ok := ReplaceMessage(cur, model.Message{ID: "own", At: t0.Add(2 * time.Minute), Status: model.StatusSent})
	if !ok || len(out) != 3 || out[2].ID != "own" || !out[2].At.Equal(t0.Add(2*time.Minute)) || out[2].Seq != 7 {
		t.Fatalf("retime %+v %v", out, ok)
	}
	if cur[1].ID != "own" || !cur[1].At.Equal(t0.Add(time.Second)) {
		t.Fatal("input modified")
	}
	out, ok = ReplaceMessage(cur, model.Message{ID: "own", Text: "x"})
	if !ok || out[1].ID != "own" || !out[1].At.Equal(t0.Add(time.Second)) || out[1].Text != "x" {
		t.Fatalf("zero time %+v %v", out, ok)
	}
}

// The store keeps whole seconds: a copy whose time differs from the
// entry's only below the second (the stored copy of a row shown with a
// sub-second stamp) is no retime. It is merged in place and the entry
// keeps its time, so its place in the order does not change.
func TestReplaceMessageSubSecondIsNoRetime(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 16, 9, 8, 0, time.UTC)
	cur := []model.Message{
		{ID: "own", At: t0.Add(734 * time.Millisecond), Seq: 7},
		{ID: "in", At: t0.Add(900 * time.Millisecond), Seq: 8},
	}
	out, ok := ReplaceMessage(cur, model.Message{ID: "own", At: t0, Starred: true, Status: model.StatusSent})
	if !ok || len(out) != 2 || out[0].ID != "own" || !out[0].Starred || !out[0].At.Equal(cur[0].At) || out[0].Seq != 7 {
		t.Fatalf("sub-second update %+v %v", out, ok)
	}
	// A different second is still a retime.
	out, ok = ReplaceMessage(cur, model.Message{ID: "own", At: t0.Add(2 * time.Second)})
	if !ok || out[1].ID != "own" || !out[1].At.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("whole-second retime %+v %v", out, ok)
	}
}
