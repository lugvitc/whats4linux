package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestPollRoundTrip(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "p", 1, ""))
	if _, err := s.Poll("c", "p"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no poll: %v", err)
	}
	in := Poll{Name: "Lunch?", Options: []string{"pizza", "sushi", `"quoted", ünïcode`}, SelectableCount: 1, HideVoterNames: true, EndTime: time.UnixMilli(1800000000000)}
	if err := s.SavePoll("c", "p", in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Poll("c", "p")
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("Poll = %+v, %v; want %+v", got, err, in)
	}
	// Re-save replaces; nil options store as an empty list; votes passed in are ignored.
	in2 := Poll{Name: "Renamed", Votes: []PollVote{{SenderJID: "x"}}}
	if err := s.SavePoll("c", "p", in2); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Poll("c", "p")
	if got.Name != "Renamed" || got.Options == nil || len(got.Options) != 0 || got.Votes != nil {
		t.Fatalf("re-saved = %#v", got)
	}
}

func TestPollVotes(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "p", 1, ""))
	if err := s.SavePoll("c", "p", Poll{Name: "q", Options: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	t1, t2, t3 := time.UnixMilli(1000), time.UnixMilli(2000), time.UnixMilli(3000)
	mustVote := func(sender string, opts []string, at time.Time) {
		t.Helper()
		if err := s.UpsertPollVote("c", "p", sender, opts, at); err != nil {
			t.Fatal(err)
		}
	}
	mustVote("b@s", []string{"a"}, t2)
	mustVote("a@s", []string{"a", "b"}, t1)
	mustVote("b@s", []string{"b"}, t3)                   // newer vote replaces
	mustVote("a@s", []string{"b"}, t1.Add(-time.Second)) // older vote is ignored
	mustVote("c@s", nil, t1)                             // empty selection is kept as a vote with no options

	want := []PollVote{
		{SenderJID: "a@s", Options: []string{"a", "b"}, UpdatedAt: t1},
		{SenderJID: "c@s", Options: []string{}, UpdatedAt: t1},
		{SenderJID: "b@s", Options: []string{"b"}, UpdatedAt: t3},
	}
	votes, err := s.PollVotes("c", "p")
	if err != nil || !reflect.DeepEqual(votes, want) {
		t.Fatalf("PollVotes = %#v, %v; want %#v", votes, err, want)
	}
	p, _ := s.Poll("c", "p")
	if !reflect.DeepEqual(p.Votes, want) {
		t.Fatalf("Poll.Votes = %#v", p.Votes)
	}
	if err := s.DeletePollVote("c", "p", "c@s"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePollVote("c", "p", "never@s"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePollVote("c", "missing", "a@s"); err != nil {
		t.Fatal(err)
	}
	if votes, _ := s.PollVotes("c", "p"); len(votes) != 2 {
		t.Fatalf("after delete = %+v", votes)
	}
	// Votes may arrive for a poll message whose poll row is not stored yet.
	mustSave(t, s, msg("c", "q", 2, ""))
	if err := s.UpsertPollVote("c", "q", "a@s", []string{"x"}, t1); err != nil {
		t.Fatal(err)
	}
	if votes, _ := s.PollVotes("c", "q"); len(votes) != 1 {
		t.Fatalf("votes without poll row = %+v", votes)
	}
}

func TestPollErrors(t *testing.T) {
	s := newTestStore(t)
	if err := s.SavePoll("c", "nope", Poll{Name: "x"}); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("SavePoll missing: %v", err)
	}
	if err := s.UpsertPollVote("c", "nope", "a@s", nil, time.Now()); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("UpsertPollVote missing: %v", err)
	}
	for _, k := range [][3]string{{"", "1", "a"}, {"c", "", "a"}, {"c", "1", ""}} {
		if err := s.UpsertPollVote(k[0], k[1], k[2], nil, time.Now()); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("UpsertPollVote%v: %v", k, err)
		}
		if err := s.DeletePollVote(k[0], k[1], k[2]); err == nil {
			t.Fatalf("DeletePollVote%v must fail", k)
		}
	}
	if err := s.SavePoll("", "1", Poll{}); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("SavePoll validation: %v", err)
	}

	// Corrupt JSON is reported, not silently dropped.
	mustSave(t, s, msg("c", "bad", 1, ""))
	mustExec(t, s, `INSERT INTO polls (chat_jid, message_id, name, options_json) VALUES ('c', 'bad', 'n', '{')`)
	if _, err := s.Poll("c", "bad"); err == nil {
		t.Fatal("corrupt options must fail")
	}
	if _, err := s.PollsFor("c", []string{"bad"}); err == nil {
		t.Fatal("PollsFor corrupt options must fail")
	}
	mustSave(t, s, msg("c", "badv", 1, ""))
	mustExec(t, s, `INSERT INTO poll_votes (chat_jid, poll_message_id, sender_jid, options_json, updated_at) VALUES ('c', 'badv', 'a', '{', 1)`)
	if _, err := s.PollVotes("c", "badv"); err == nil {
		t.Fatal("corrupt vote must fail")
	}
	mustExec(t, s, `INSERT INTO polls (chat_jid, message_id, name, options_json) VALUES ('c', 'badv', 'n', '[]')`)
	if _, err := s.Poll("c", "badv"); err == nil {
		t.Fatal("Poll with corrupt vote must fail")
	}
	if _, err := s.PollsFor("c", []string{"badv"}); err == nil {
		t.Fatal("PollsFor with corrupt vote must fail")
	}

	mustExec(t, s, `DROP TABLE poll_votes`)
	if _, err := s.PollVotes("c", "bad"); err == nil {
		t.Fatal("PollVotes must fail")
	}
	if err := s.UpsertPollVote("c", "bad", "a", nil, time.Now()); err == nil {
		t.Fatal("UpsertPollVote must fail")
	}
	if err := s.DeletePollVote("c", "bad", "a"); err == nil {
		t.Fatal("DeletePollVote must fail")
	}
	mustExec(t, s, `DROP TABLE polls`)
	if err := s.SavePoll("c", "bad", Poll{}); err == nil {
		t.Fatal("SavePoll must fail")
	}
	if _, err := s.Poll("c", "bad"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Poll: %v", err)
	}
	if _, err := s.PollsFor("c", []string{"bad"}); err == nil {
		t.Fatal("PollsFor must fail")
	}
}

func TestPollsFor(t *testing.T) {
	s := newTestStore(t)
	var ids []string
	for i := range 700 {
		id := fmt.Sprintf("m%03d", i)
		ids = append(ids, id)
		mustSave(t, s, msg("c", id, int64(i), ""))
	}
	for _, id := range []string{"m000", "m699"} {
		if err := s.SavePoll("c", id, Poll{Name: id, Options: []string{"a"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertPollVote("c", "m699", "v@s", []string{"a"}, time.UnixMilli(5)); err != nil {
		t.Fatal(err)
	}
	got, err := s.PollsFor("c", ids)
	if err != nil || len(got) != 2 || got["m000"].Name != "m000" || got["m000"].Votes != nil ||
		len(got["m699"].Votes) != 1 {
		t.Fatalf("PollsFor = %+v, %v", got, err)
	}
	if got, err := s.PollsFor("c", nil); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v, %v", got, err)
	}
}

func TestPollsCascadeAndMerge(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(lid, "p", 1, ""))
	if err := s.SavePoll(lid, "p", Poll{Name: "q", Options: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPollVote(lid, "p", "v@s", []string{"a"}, time.UnixMilli(1)); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	p, err := s.Poll(pn, "p")
	if err != nil || len(p.Votes) != 1 {
		t.Fatalf("poll after merge = %+v, %v", p, err)
	}
	mustExec(t, s, `DELETE FROM messages`)
	if n := count(t, s, `SELECT (SELECT COUNT(*) FROM polls) + (SELECT COUNT(*) FROM poll_votes)`); n != 0 {
		t.Fatalf("rows after delete = %d", n)
	}
}

// Real account (2026-12-12): a poll card's time changed 23:08 -> 23:10. A
// vote (or its withdrawal) never touches the poll message's time.
func TestPollVoteKeepsMessageTime(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "p", 100, ""))
	if err := s.SavePoll("c", "p", Poll{Name: "q", Options: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPollVote("c", "p", "v@s.whatsapp.net", []string{"a"}, time.Unix(220, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPollVote("c", "p", "v@s.whatsapp.net", nil, time.Unix(330, 0)); err != nil {
		t.Fatal(err)
	}
	m, err := s.Message("c", "p")
	if err != nil || m.At.Unix() != 100 {
		t.Fatalf("poll message at %v (%v), want 100", m.At.Unix(), err)
	}
}
