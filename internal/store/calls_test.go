package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestCallHistoryVideo(t *testing.T) {
	s := newTestStore(t)
	t0 := time.Unix(1000, 0)
	if err := s.CallStarted("v1", "a@s", "a@s", "incoming", "ringing", t0, true); err != nil {
		t.Fatal(err)
	}
	if err := s.CallStarted("v2", "a@s", "a@s", "outgoing", "calling", t0.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if err := s.CallEnded("v1", "missed", "timeout", t0.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	all, err := s.Calls("", 10)
	if err != nil || len(all) != 2 || all[0].ID != "v2" || all[0].Video || !all[1].Video {
		t.Fatalf("calls = %+v, %v", all, err)
	}
	if err := s.SetCallVideo("v2", true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Calls("", 1); err != nil || !got[0].Video {
		t.Fatalf("upgraded = %+v, %v", got, err)
	}
	if err := s.SetCallVideo("missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetCallVideo missing: %v", err)
	}
	if err := s.SetCallVideo("", true); err == nil {
		t.Fatal("SetCallVideo empty id must fail")
	}
	// Restarting the same ID replaces its video flag too.
	if err := s.CallStarted("v1", "a@s", "a@s", "incoming", "ringing", t0.Add(2*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Calls("a@s", 1)
	if err != nil || len(got) != 1 || got[0].Video || !got[0].EndedAt.IsZero() {
		t.Fatalf("restarted = %+v, %v", got, err)
	}
}

func TestCallHistory(t *testing.T) {
	s := newTestStore(t)
	t0 := time.Unix(1000, 0)
	start := func(id, peer, chat string, at time.Time) {
		t.Helper()
		if err := s.CallStarted(id, peer, chat, "incoming", "ringing", at, false); err != nil {
			t.Fatal(err)
		}
	}
	start("c1", "a@s", "a@s", t0)
	start("c2", "b@s", "g@g.us", t0.Add(time.Minute))
	start("c3", "a@s", "a@s", t0.Add(2*time.Minute))
	if err := s.CallEnded("c1", "ended", "hangup", t0.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}

	all, err := s.Calls("", 10)
	if err != nil || len(all) != 3 || all[0].ID != "c3" || all[2].ID != "c1" {
		t.Fatalf("Calls = %+v, %v", all, err)
	}
	want := Call{ID: "c1", PeerJID: "a@s", ChatJID: "a@s", Direction: "incoming", State: "ended",
		Reason: "hangup", StartedAt: t0, EndedAt: t0.Add(30 * time.Second)}
	if !reflect.DeepEqual(all[2], want) {
		t.Fatalf("c1 = %+v\nwant %+v", all[2], want)
	}
	if !all[0].EndedAt.IsZero() || all[0].Reason != "" {
		t.Fatalf("ongoing call = %+v", all[0])
	}
	chat, err := s.Calls("a@s", 10)
	if err != nil || len(chat) != 2 || chat[0].ID != "c3" {
		t.Fatalf("chat calls = %+v, %v", chat, err)
	}
	// Restarting a call ID resets it (old INSERT OR REPLACE semantics).
	start("c1", "a@s", "a@s", t0.Add(time.Hour))
	got, _ := s.Calls("", 1)
	if len(got) != 1 || got[0].ID != "c1" || got[0].State != "ringing" || !got[0].EndedAt.IsZero() {
		t.Fatalf("restarted = %+v", got)
	}
}

func TestCallsLimit(t *testing.T) {
	s := newTestStore(t)
	for i := range maxPage + 5 {
		if err := s.CallStarted(fmt.Sprint(i), "p", "c", "outgoing", "calling", time.Unix(int64(i), 0), false); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ limit, want int }{{0, 1}, {-5, 1}, {3, 3}, {10_000, maxPage}} {
		got, err := s.Calls("", tc.limit)
		if err != nil || len(got) != tc.want {
			t.Fatalf("limit %d: %d, %v", tc.limit, len(got), err)
		}
	}
}

func TestCallErrors(t *testing.T) {
	s := newTestStore(t)
	if err := s.CallEnded("nope", "ended", "", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CallEnded unknown: %v", err)
	}
	if err := s.CallStarted("", "p", "c", "in", "s", time.Now(), false); err == nil {
		t.Fatal("empty id must fail")
	}
	if err := s.CallEnded("", "s", "", time.Now()); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("CallEnded empty id: %v", err)
	}
	mustExec(t, s, `DROP TABLE call_history`)
	if err := s.CallStarted("x", "p", "c", "in", "s", time.Now(), false); err == nil {
		t.Fatal("CallStarted must fail")
	}
	if err := s.CallEnded("x", "s", "", time.Now()); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("CallEnded: %v", err)
	}
	if _, err := s.Calls("", 1); err == nil {
		t.Fatal("Calls must fail")
	}
}

func TestCallLogEdits(t *testing.T) {
	s := newTestStore(t)
	for _, id := range []string{"first", "second", "live"} {
		if err := s.CallStarted(id, "user", "user", "incoming", "ringing", time.Now(), false); err != nil {
			t.Fatal(err)
		}
		if id != "live" {
			if err := s.CallEnded(id, "ended", "hangup", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.DeleteCalls(nil, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCalls([]string{"second", "live"}, false); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Calls("", 10); err != nil || len(got) != 2 {
		t.Fatalf("%v: %v", got, err)
	}
	if err := s.SetCallFavorite("user", true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCalls(nil, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Calls("", 10); err != nil || len(got) != 1 || got[0].ID != "live" {
		t.Fatalf("%v: %v", got, err)
	}
	if got, err := s.CallFavorites(); err != nil || len(got) != 1 || got[0] != "user" {
		t.Fatalf("%v: %v", got, err)
	}
	if err := s.SetCallFavorite("user", false); err != nil {
		t.Fatal(err)
	}
	if got, err := s.CallFavorites(); err != nil || len(got) != 0 {
		t.Fatalf("%v: %v", got, err)
	}
}
