package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPinnedMessages(t *testing.T) {
	s := newTestStore(t)
	now := time.Unix(10_000, 0)
	s.now = func() time.Time { return now }
	for i, id := range []string{"a", "b", "c", "d"} {
		mustSave(t, s, msg("c", id, int64(i+1), "text "+id))
	}
	pin := func(id, sender string, at time.Time, exp time.Duration) {
		t.Helper()
		if err := s.ApplyMessagePin("c", id, sender, true, at, exp); err != nil {
			t.Fatal(err)
		}
	}
	pin("b", "x@s", now.Add(-time.Hour), 0)               // never expires
	pin("a", "y@s", now.Add(-2*time.Hour), 24*time.Hour)  // still valid
	pin("c", "y@s", now.Add(-48*time.Hour), 24*time.Hour) // expired
	pin("d", "z@s", now.Add(-time.Minute), time.Minute)   // expires exactly now: gone
	pin("b", "x@s", now.Add(-30*time.Minute), 0)          // re-pin updates the row

	got, err := s.PinnedMessages("c")
	want := []PinnedMessage{
		{MessageID: "a", SenderJID: "y@s", PinnedAt: now.Add(-2 * time.Hour), Expiry: 24 * time.Hour, Text: "text a"},
		{MessageID: "b", SenderJID: "x@s", PinnedAt: now.Add(-30 * time.Minute), Text: "text b"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("PinnedMessages = %+v, %v\nwant %+v", got, err, want)
	}
	// Unpin removes; unpinning twice or a missing message is a no-op.
	for range 2 {
		if err := s.ApplyMessagePin("c", "a", "y@s", false, now, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ApplyMessagePin("c", "nope", "y@s", false, now, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.PinnedMessages("c"); len(got) != 1 || got[0].MessageID != "b" {
		t.Fatalf("after unpin = %+v", got)
	}
	if got, err := s.PinnedMessages("empty"); err != nil || len(got) != 0 {
		t.Fatalf("empty chat = %+v, %v", got, err)
	}
	// Sub-second expiry is stored in whole seconds (rounded up).
	pin("d", "z@s", now, 1500*time.Millisecond)
	if got, _ := s.PinnedMessages("c"); len(got) != 2 || got[1].Expiry != 2*time.Second {
		t.Fatalf("rounded expiry = %+v", got)
	}
}

func TestPinErrors(t *testing.T) {
	s := newTestStore(t)
	if err := s.ApplyMessagePin("c", "nope", "x@s", true, time.Now(), 0); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("pin missing: %v", err)
	}
	for _, k := range [][3]string{{"", "1", "x"}, {"c", "", "x"}, {"c", "1", ""}} {
		if err := s.ApplyMessagePin(k[0], k[1], k[2], true, time.Now(), 0); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("pin%v: %v", k, err)
		}
	}
	// Unpin does not need a sender.
	mustSave(t, s, msg("c", "1", 1, ""))
	if err := s.ApplyMessagePin("c", "1", "", false, time.Now(), 0); err != nil {
		t.Fatalf("unpin without sender: %v", err)
	}
	if err := s.ApplyMessagePin("c", "1", "x", true, time.Now(), -time.Second); err == nil {
		t.Fatal("negative expiry must fail")
	}
	mustExec(t, s, `DROP TABLE pinned_messages`)
	if err := s.ApplyMessagePin("c", "1", "x", true, time.Now(), 0); err == nil {
		t.Fatal("pin must fail")
	}
	if err := s.ApplyMessagePin("c", "1", "x", false, time.Now(), 0); err == nil {
		t.Fatal("unpin must fail")
	}
	if _, err := s.PinnedMessages("c"); err == nil {
		t.Fatal("PinnedMessages must fail")
	}
}

func TestPinsCascadeAndMerge(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(lid, "1", 1, "t"))
	if err := s.ApplyMessagePin(lid, "1", "x@s", true, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.PinnedMessages(pn); len(got) != 1 {
		t.Fatalf("pins after merge = %+v", got)
	}
	mustExec(t, s, `DELETE FROM messages`)
	if n := count(t, s, `SELECT COUNT(*) FROM pinned_messages`); n != 0 {
		t.Fatalf("rows after delete = %d", n)
	}
}
