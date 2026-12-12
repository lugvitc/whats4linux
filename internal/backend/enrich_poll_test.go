package backend

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// m6pTestCountPolls counts PollsFor batches for the rest of the test.
func m6pTestCountPolls(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	orig := pollsForSeam
	pollsForSeam = func(st *store.Store, chatID string, ids []string) (map[string]store.Poll, error) {
		n.Add(1)
		return orig(st, chatID, ids)
	}
	t.Cleanup(func() { pollsForSeam = orig })
	return &n
}

func TestEnrichPollsBatch(t *testing.T) {
	b, _, _ := m6pTestPaired(t)
	var ids []string
	for _, q := range []string{"one", "two", "three"} {
		m, err := b.SendPoll(context.Background(), group, model.NewPoll{Question: q, Options: []string{"a", "b"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	if err := b.st().UpsertPollVote(group, ids[1], b.ownJID(), []string{"b"}, t0); err != nil {
		t.Fatal(err)
	}
	n := m6pTestCountPolls(t)
	kept := &model.Poll{Question: "kept"}
	msgs := []model.Message{
		{ID: ids[0], Kind: model.KindPoll},
		{ID: "text", Kind: model.KindText, Text: "hi"},
		{ID: ids[1], Kind: model.KindPoll},
		{ID: ids[2], Kind: model.KindPoll, Poll: kept},
		{ID: "unstored", Kind: model.KindPoll},
		{ID: ids[2], Kind: model.KindText}, // a poll ID on a non-poll message stays untouched
	}
	enrichPolls(b, group, msgs)
	if got := n.Load(); got != 1 {
		t.Fatalf("%d PollsFor queries, want 1", got)
	}
	if msgs[0].Poll == nil || msgs[0].Poll.Question != "one" || len(msgs[0].Poll.Votes) != 0 {
		t.Fatalf("poll 0 %+v", msgs[0].Poll)
	}
	if v := msgs[2].Poll.Votes; len(v) != 1 || !v[0].FromMe || v[0].Options[0] != "b" {
		t.Fatalf("poll 1 votes %+v", v)
	}
	if msgs[1].Poll != nil || msgs[3].Poll != kept || msgs[4].Poll != nil || msgs[5].Poll != nil {
		t.Fatalf("untouched messages changed: %+v", msgs)
	}

	// Nothing to enrich: no query at all.
	enrichPolls(b, group, []model.Message{{Kind: model.KindText}, {Kind: model.KindPoll, Poll: kept}})
	enrichPolls(b, group, nil)
	if got := n.Load(); got != 1 {
		t.Fatalf("%d queries after no-op batches", got)
	}

	// A store error leaves the polls nil.
	breakStore(t, b)
	fresh := []model.Message{{ID: ids[0], Kind: model.KindPoll}}
	enrichPolls(b, group, fresh)
	if fresh[0].Poll != nil {
		t.Fatal("poll attached despite a store error")
	}
}

func TestEnrichPollsNoStore(t *testing.T) {
	b := &Backend{}
	b.sess.Store(&session{})
	msgs := []model.Message{{ID: "p", Kind: model.KindPoll}}
	enrichPolls(b, group, msgs)
	if msgs[0].Poll != nil {
		t.Fatal("poll without a store")
	}
}

func TestEnrichPollsRegistered(t *testing.T) {
	enrichMu.RLock()
	defer enrichMu.RUnlock()
	if enrichers["poll"] == nil || enrichers["contact"] == nil {
		t.Fatal("poll/contact enrichers not registered")
	}
}
