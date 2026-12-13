package backend

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// TestCommunityMemberCountCached: the announcement group's info (a heavy
// request: participants, LID mappings) is asked at most once per
// communityMembersTTL; a failed request keeps the last count and is not
// retried before communityMembersRetry; another session starts empty.
func TestCommunityMemberCountCached(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	now := t0
	b.now = func() time.Time { return now }
	var size atomic.Int32
	var fail atomic.Bool
	fk.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.User != "a" {
			return groupInfo(j.String(), "Club", types.EmptyJID, true, false), nil
		}
		if fail.Load() {
			return nil, errors.New("rate limited")
		}
		gi := groupInfo("a@g.us", "", jid("p@g.us"), false, true)
		gi.ParticipantCount = int(size.Load())
		return gi, nil
	}
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid("a@g.us"), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}}}, nil
	}
	annQueries := func() int { return fk.count("GetGroupInfo") }
	members := func() int {
		t.Helper()
		d, err := b.CommunityDetails(ctx, "p@g.us")
		if err != nil {
			t.Fatal(err)
		}
		return d.MemberCount
	}
	size.Store(120)
	if n := members(); n != 120 || annQueries() != 2 { // parent + announcement
		t.Fatalf("first: %d (%d info queries)", n, annQueries())
	}
	// Within the TTL: no announcement query, the cached count.
	size.Store(130)
	now = now.Add(communityMembersTTL - time.Second)
	if n := members(); n != 120 || annQueries() != 3 {
		t.Fatalf("cached: %d (%d info queries)", n, annQueries())
	}
	// Expired: asked again.
	now = now.Add(2 * time.Second)
	if n := members(); n != 130 || annQueries() != 5 {
		t.Fatalf("expired: %d (%d info queries)", n, annQueries())
	}
	// A failure keeps the count and backs off for communityMembersRetry.
	now = now.Add(communityMembersTTL + time.Second)
	fail.Store(true)
	if n := members(); n != 130 || annQueries() != 7 {
		t.Fatalf("failed: %d (%d info queries)", n, annQueries())
	}
	now = now.Add(communityMembersRetry - time.Second)
	if n := members(); n != 130 || annQueries() != 8 {
		t.Fatalf("backing off: %d (%d info queries)", n, annQueries())
	}
	now = now.Add(2 * time.Second)
	fail.Store(false)
	size.Store(140)
	if n := members(); n != 140 || annQueries() != 10 {
		t.Fatalf("retried: %d (%d info queries)", n, annQueries())
	}
	// No session: nothing kept.
	c := communityMembersOf(noSession)
	c.put("p@g.us", 5, now)
	if n, fresh := communityMembersOf(nil).get("p@g.us", now); n != 0 || fresh {
		t.Fatalf("nil session %d %v", n, fresh)
	}
	if n, fresh := c.get("x@g.us", now); n != 0 || fresh {
		t.Fatalf("unknown %d %v", n, fresh)
	}
}
