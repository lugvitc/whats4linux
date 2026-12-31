package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

func TestCleanGroupName(t *testing.T) {
	const gj = "120363000000000001@g.us"
	for _, tc := range []struct {
		name, raw, jid, want string
	}{
		{"plain", "  Team  ", gj, "Team"},
		{"unicode", "Family 🎉", gj, "Family 🎉"},
		{"digits with words", "123 Main St", gj, "123 Main St"},
		{"blank", " \t\n", gj, ""},
		{"invisible", "\u200b\u3164", gj, ""},
		{"invalid utf8", "\xffBad", gj, ""},
		{"phone with punctuation", "+91 98765 - ()", gj, ""},
		{"phone", "+91 98765 43210", gj, ""},
		{"raw jid", gj, gj, ""},
		{"raw jid case", "TEAM@G.US", gj, ""},
		{"user suffix", "Team@s.whatsapp.net", gj, ""},
		{"lid suffix", "User@lid", gj, ""},
		{"newsletter suffix", "Channel@newsletter", gj, ""},
		{"broadcast suffix", "Status@broadcast", gj, ""},
		{"group user part", "120363000000000001", gj, ""},
		{"group user part mixed case", "ABCdef", "abcDEF@g.us", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanGroupName(tc.raw, tc.jid); got != tc.want {
				t.Fatalf("cleanGroupName(%q, %q) = %q, want %q", tc.raw, tc.jid, got, tc.want)
			}
		})
	}
}

func TestGroupNameStoredNoNetwork(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.storeGroup(group, "  Stored Team  ", types.EmptyJID, false, false)
	got, err := b.GroupName(context.Background(), group)
	if err != nil || got != "Stored Team" {
		t.Fatalf("GroupName = %q, %v", got, err)
	}
	if g.count("GetGroupInfo") != 0 || g.count("GetSubGroups") != 0 {
		t.Fatalf("stored lookup used network: group=%d sub=%d", g.count("GetGroupInfo"), g.count("GetSubGroups"))
	}
}

func TestGroupNameStoredInvalidFallsThrough(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.storeGroup(group, "+91 98765 43210", types.EmptyJID, false, false)
	g.groupInfo = groupWith("Real Name")
	got, err := b.GroupName(context.Background(), group)
	if err != nil || got != "Real Name" {
		t.Fatalf("GroupName = %q, %v", got, err)
	}
	if g.count("GetGroupInfo") != 1 {
		t.Fatalf("GetGroupInfo calls = %d, want 1", g.count("GetGroupInfo"))
	}
}

func TestGroupNameFromGroupDetails(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = groupWith("Group Display")
	got, err := b.GroupName(context.Background(), group)
	if err != nil || got != "Group Display" {
		t.Fatalf("GroupName = %q, %v", got, err)
	}
	if g.count("GetGroupInfo") != 1 {
		t.Fatalf("GetGroupInfo calls = %d, want 1", g.count("GetGroupInfo"))
	}
	// The result is cached: a second call does not fetch again.
	got, err = b.GroupName(context.Background(), group)
	if err != nil || got != "Group Display" || g.count("GetGroupInfo") != 1 {
		t.Fatalf("cached GroupName = %q, %v calls=%d", got, err, g.count("GetGroupInfo"))
	}
}

func TestGroupNamePositiveCacheAndRename(t *testing.T) {
	b, g, clk := newGroupFake(t)
	g.groupInfo = groupWith("Initial")
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "Initial" {
		t.Fatalf("GroupName = %q, %v", got, err)
	}
	b.storeGroup(group, "Renamed", types.EmptyJID, false, false)
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "Initial" {
		t.Fatalf("cached GroupName = %q, %v", got, err)
	}
	clk.add(groupNameTTL)
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "Renamed" {
		t.Fatalf("after TTL GroupName = %q, %v", got, err)
	}
	// A clock going backwards does not serve the entry.
	b.storeGroup(group, "Renamed Again", types.EmptyJID, false, false)
	clk.add(-time.Hour)
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "Renamed Again" {
		t.Fatalf("clock back GroupName = %q, %v", got, err)
	}
	if g.count("GetGroupInfo") != 1 {
		t.Fatalf("GetGroupInfo calls = %d, want 1", g.count("GetGroupInfo"))
	}
}

func TestGroupNameNegativeCacheTTL(t *testing.T) {
	b, g, clk := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, whatsmeow.ErrGroupNotFound
	}
	for i := range 2 {
		got, err := b.GroupName(context.Background(), group)
		if err != nil || got != "" {
			t.Fatalf("call %d GroupName = %q, %v", i, got, err)
		}
	}
	if g.count("GetGroupInfo") != 1 {
		t.Fatalf("GetGroupInfo calls = %d, want 1 (negative cache)", g.count("GetGroupInfo"))
	}
	clk.add(groupNameTTL - time.Second)
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "" || g.count("GetGroupInfo") != 1 {
		t.Fatalf("before TTL GroupName = %q, %v calls=%d", got, err, g.count("GetGroupInfo"))
	}
	clk.add(time.Second)
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "" || g.count("GetGroupInfo") != 2 {
		t.Fatalf("at TTL GroupName = %q, %v calls=%d", got, err, g.count("GetGroupInfo"))
	}
	clk.add(-time.Hour)
	if got, err := b.GroupName(context.Background(), group); err != nil || got != "" || g.count("GetGroupInfo") != 3 {
		t.Fatalf("clock back GroupName = %q, %v calls=%d", got, err, g.count("GetGroupInfo"))
	}
}

func TestGroupNameCommunityFallback(t *testing.T) {
	const parent = "p-1@g.us"
	for _, tc := range []struct {
		name   string
		target string
		subs   []*types.GroupLinkTarget
		want   string
	}{
		{
			"linked group", "c-1@g.us",
			[]*types.GroupLinkTarget{{JID: jid("c-1@g.us"), GroupName: types.GroupName{Name: "Open Group"}}},
			"Open Group",
		},
		{
			"announcement", "a-1@g.us",
			[]*types.GroupLinkTarget{{JID: jid("a-1@g.us"), GroupName: types.GroupName{Name: "News Desk"},
				GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}}},
			"News Desk",
		},
		{
			"announcement default label", "a-2@g.us",
			[]*types.GroupLinkTarget{{JID: jid("a-2@g.us"), GroupName: types.GroupName{Name: "Club"},
				GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}}},
			"Announcements",
		},
		{
			"invalid name ignored", "c-2@g.us",
			[]*types.GroupLinkTarget{{JID: jid("c-2@g.us"), GroupName: types.GroupName{Name: "+123 456"}}},
			"",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, g, _ := newGroupFake(t)
			b.storeGroup(parent, "Club", types.EmptyJID, true, false)
			g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
				return nil, whatsmeow.ErrGroupNotFound
			}
			g.subGroups = func(_ context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
				if j.String() != parent {
					t.Errorf("GetSubGroups(%s), want %s", j, parent)
				}
				return tc.subs, nil
			}
			got, err := b.GroupName(context.Background(), tc.target)
			if err != nil || got != tc.want {
				t.Fatalf("GroupName = %q, %v, want %q", got, err, tc.want)
			}
			if g.count("GetSubGroups") != 1 {
				t.Fatalf("GetSubGroups calls = %d, want 1", g.count("GetSubGroups"))
			}
		})
	}
}

func TestGroupNameCommunityFallbackTransientGroupDetails(t *testing.T) {
	const parent = "p-1@g.us"
	const target = "c-1@g.us"
	b, g, _ := newGroupFake(t)
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	boom := errors.New("rate limited")
	g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.String() == target {
			return nil, boom
		}
		return nil, whatsmeow.ErrGroupNotFound
	}
	g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid(target), GroupName: types.GroupName{Name: "From Community"}}}, nil
	}
	got, err := b.GroupName(context.Background(), target)
	if err != nil || got != "From Community" {
		t.Fatalf("GroupName = %q, %v", got, err)
	}
}

func TestGroupNameCommunityFallbackLazy(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.storeGroup("p-2@g.us", "Two", types.EmptyJID, true, false)
	b.storeGroup("p-1@g.us", "One", types.EmptyJID, true, false)
	var mu sync.Mutex
	var queried []string
	g.subGroups = func(_ context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
		mu.Lock()
		queried = append(queried, j.String())
		mu.Unlock()
		switch j.String() {
		case "p-1@g.us":
			return []*types.GroupLinkTarget{
				{JID: jid("1001@g.us"), GroupName: types.GroupName{Name: "Alpha"}},
			}, nil
		case "p-2@g.us":
			return []*types.GroupLinkTarget{
				{JID: jid("1002@g.us"), GroupName: types.GroupName{Name: "Beta"}},
			}, nil
		}
		return nil, nil
	}
	got, err := b.GroupName(context.Background(), "1001@g.us")
	if err != nil || got != "Alpha" {
		t.Fatalf("first GroupName = %q, %v", got, err)
	}
	if g.count("GetSubGroups") != 1 {
		t.Fatalf("first GetSubGroups calls = %d, want 1 (lazy)", g.count("GetSubGroups"))
	}
	got, err = b.GroupName(context.Background(), "1002@g.us")
	if err != nil || got != "Beta" {
		t.Fatalf("second GroupName = %q, %v", got, err)
	}
	if g.count("GetSubGroups") != 2 {
		t.Fatalf("second GetSubGroups calls = %d, want 2 total (p-1 cached)", g.count("GetSubGroups"))
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(queried, []string{"p-1@g.us", "p-2@g.us"}) {
		t.Fatalf("community query order = %v", queried)
	}
}

func TestCommunityDetailsLiveAndFallbackContract(t *testing.T) {
	const parent = "p-1@g.us"
	const ann = "a-1@g.us"

	t.Run("live", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
			gi := groupInfo(j.String(), "Live Community", types.EmptyJID, true, false)
			gi.GroupTopic = types.GroupTopic{Topic: "About"}
			return gi, nil
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return []*types.GroupLinkTarget{{
				JID:               jid(ann),
				GroupName:         types.GroupName{Name: "Live Community"},
				GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true},
			}}, nil
		}
		d, live, cause, err := b.communityDetails(context.Background(), parent)
		if err != nil || !live || cause != nil {
			t.Fatalf("live=%v cause=%v err=%v, want live answer", live, cause, err)
		}
		if d.Name != "Live Community" || d.Topic != "About" {
			t.Fatalf("details = %+v", d)
		}
		if d.Announcement == nil || d.Announcement.JID != ann || d.Announcement.Name != announcementsGroupLabel {
			t.Fatalf("announcement = %+v", d.Announcement)
		}
	})

	t.Run("offline fallback is not live", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup(parent, "Stored Community", types.EmptyJID, true, false)
		b.storeGroup(ann, "", jid(parent), false, true)
		g.setConnected(false)
		offline := whatsmeow.ErrNotConnected
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, offline }
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) { return nil, offline }
		d, live, cause, err := b.communityDetails(context.Background(), parent)
		if err != nil || live || !errors.Is(cause, offline) {
			t.Fatalf("live=%v cause=%v err=%v, want stored fallback with offline cause", live, cause, err)
		}
		if d.Name != "Stored Community" {
			t.Fatalf("fallback details = %+v", d)
		}
		if d.Announcement == nil || d.Announcement.Name != announcementsGroupLabel {
			t.Fatalf("fallback announcement = %+v", d.Announcement)
		}
		pub, err := b.CommunityDetails(context.Background(), parent)
		if err != nil || pub.Name != "Stored Community" {
			t.Fatalf("public fallback = %+v, %v", pub, err)
		}
	})

	t.Run("cancellation is a hard error", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup(parent, "Stored Community", types.EmptyJID, true, false)
		started := make(chan struct{})
		g.subGroups = func(c context.Context, _ types.JID) ([]*types.GroupLinkTarget, error) {
			close(started)
			<-c.Done()
			return nil, c.Err()
		}
		type result struct {
			d     CommunityDetails
			live  bool
			cause error
			err   error
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan result, 1)
		go func() {
			d, live, cause, err := b.communityDetails(ctx, parent)
			done <- result{d, live, cause, err}
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("community fetch did not start")
		}
		cancel()
		select {
		case r := <-done:
			if r.live || r.cause != nil || !errors.Is(r.err, context.Canceled) {
				t.Fatalf("live=%v cause=%v err=%v, want hard cancellation", r.live, r.cause, r.err)
			}
			if r.d.Name != "" {
				t.Fatalf("cancelled details = %+v", r.d)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cancelled community fetch did not return")
		}
	})

	t.Run("closed and ended sessions are hard errors", func(t *testing.T) {
		b, _, _ := newGroupFake(t)
		b.storeGroup(parent, "Stored Community", types.EmptyJID, true, false)
		_ = b.Close()
		_, live, cause, err := b.communityDetails(context.Background(), parent)
		if live || cause != nil || !errors.Is(err, ErrClosed) || !errors.Is(err, model.ErrClosed) {
			t.Fatalf("closed: live=%v cause=%v err=%v", live, cause, err)
		}

		b2, _, _ := newGroupFake(t)
		b2.storeGroup(parent, "Stored Community", types.EmptyJID, true, false)
		b2.cur().end()
		_, live, cause, err = b2.communityDetails(context.Background(), parent)
		if live || cause != nil || !errors.Is(err, errSessionEnded) || !errors.Is(err, model.ErrSessionEnded) {
			t.Fatalf("ended session: live=%v cause=%v err=%v", live, cause, err)
		}
	})
}

func TestGroupNameCommunityCandidates(t *testing.T) {
	b, _, _ := newGroupFake(t)
	b.storeGroup("p-2@g.us", "Two", types.EmptyJID, true, false)
	b.storeGroup("p-1@g.us", "One", types.EmptyJID, true, false)
	b.storeGroup("child@g.us", "Child", jid("p-1@g.us"), false, false)
	b.storeGroup("other@g.us", "Other", jid("p-2@g.us"), false, false)
	b.storeGroup("orphan@g.us", "Orphan", jid(dm), false, false)
	got, err := b.groupNameCommunityCandidates()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"p-1@g.us", "p-2@g.us"}) {
		t.Fatalf("candidates = %v", got)
	}
}

func TestGroupNameCommunityCandidatesCapped(t *testing.T) {
	b, _, _ := newGroupFake(t)
	const total = groupNameMaxCommunities + 4
	for i := range total {
		id := fmt.Sprintf("p-%02d@g.us", i)
		b.storeGroup(id, fmt.Sprintf("Community %d", i), types.EmptyJID, true, false)
	}
	// Duplicate parent references through linked chats do not consume the cap.
	b.storeGroup("child-a@g.us", "Child A", jid("p-01@g.us"), false, false)
	b.storeGroup("child-b@g.us", "Child B", jid("p-00@g.us"), false, false)
	got, err := b.groupNameCommunityCandidates()
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, groupNameMaxCommunities)
	for i := range groupNameMaxCommunities {
		want = append(want, fmt.Sprintf("p-%02d@g.us", i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
}

func TestGroupNameCommunityFallbackBoundedRequests(t *testing.T) {
	b, g, _ := newGroupFake(t)
	const total = groupNameMaxCommunities + 4
	for i := range total {
		b.storeGroup(fmt.Sprintf("p-%02d@g.us", i), "Community", types.EmptyJID, true, false)
	}
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, whatsmeow.ErrGroupNotFound
	}
	g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return nil, nil
	}
	got, err := b.GroupName(context.Background(), "missing@g.us")
	if err != nil || got != "" {
		t.Fatalf("GroupName = %q, %v", got, err)
	}
	if n := g.count("GetSubGroups"); n != groupNameMaxCommunities {
		t.Fatalf("GetSubGroups calls = %d, want capped %d", n, groupNameMaxCommunities)
	}
	// One target GroupDetails plus one parent GetGroupInfo per capped community.
	if n := g.count("GetGroupInfo"); n != 1+groupNameMaxCommunities {
		t.Fatalf("GetGroupInfo calls = %d, want %d", n, 1+groupNameMaxCommunities)
	}
}

func TestGroupNameCommunityCacheSharedAndTTL(t *testing.T) {
	const parent = "p-1@g.us"
	b, g, clk := newGroupFake(t)
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, whatsmeow.ErrGroupNotFound
	}
	g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{
			{JID: jid("c-1@g.us"), GroupName: types.GroupName{Name: "Alpha"}},
			{JID: jid("c-2@g.us"), GroupName: types.GroupName{Name: "Beta"}},
			{JID: jid("c-3@g.us"), GroupName: types.GroupName{Name: "Gamma"}},
			{JID: jid("c-4@g.us"), GroupName: types.GroupName{Name: "Delta"}},
		}, nil
	}
	for _, tc := range []struct{ target, want string }{
		{"c-1@g.us", "Alpha"},
		{"c-2@g.us", "Beta"},
	} {
		got, err := b.GroupName(context.Background(), tc.target)
		if err != nil || got != tc.want {
			t.Fatalf("GroupName(%s) = %q, %v, want %q", tc.target, got, err, tc.want)
		}
	}
	if n := g.count("GetSubGroups"); n != 1 {
		t.Fatalf("GetSubGroups calls after two JIDs = %d, want 1", n)
	}
	// A new JID within the TTL reuses the cached community details.
	clk.add(groupNameCommunityTTL - time.Second)
	got, err := b.GroupName(context.Background(), "c-3@g.us")
	if err != nil || got != "Gamma" {
		t.Fatalf("within TTL GroupName = %q, %v", got, err)
	}
	if n := g.count("GetSubGroups"); n != 1 {
		t.Fatalf("within TTL GetSubGroups calls = %d, want 1", n)
	}
	// At the TTL boundary the community details are fetched again.
	clk.add(time.Second)
	got, err = b.GroupName(context.Background(), "c-4@g.us")
	if err != nil || got != "Delta" {
		t.Fatalf("after TTL GroupName = %q, %v", got, err)
	}
	if n := g.count("GetSubGroups"); n != 2 {
		t.Fatalf("after TTL GetSubGroups calls = %d, want 2", n)
	}
	// Four target GroupDetails plus one parent lookup per community fetch.
	if n := g.count("GetGroupInfo"); n != 6 {
		t.Fatalf("GetGroupInfo calls = %d, want 6", n)
	}
}

func TestGroupNameCommunityCoalescesAcrossJIDs(t *testing.T) {
	const (
		parent = "p-1@g.us"
		t1     = "c-1@g.us"
		t2     = "c-2@g.us"
	)
	b, g, _ := newGroupFake(t)
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	var targetCalls atomic.Int32
	bothTargets := make(chan struct{})
	g.groupInfo = func(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.String() == t1 || j.String() == t2 {
			if targetCalls.Add(1) == 2 {
				close(bothTargets)
			}
			select {
			case <-bothTargets:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return nil, whatsmeow.ErrGroupNotFound
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce, startOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)
	g.subGroups = func(ctx context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
		if j.String() != parent {
			return nil, nil
		}
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return []*types.GroupLinkTarget{
			{JID: jid(t1), GroupName: types.GroupName{Name: "Alpha"}},
			{JID: jid(t2), GroupName: types.GroupName{Name: "Beta"}},
		}, nil
	}
	type result struct {
		target, name string
		err          error
	}
	results := make(chan result, 2)
	for _, target := range []string{t1, t2} {
		go func() {
			name, err := b.GroupName(context.Background(), target)
			results <- result{target, name, err}
		}()
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("community lookup did not start")
	}
	time.Sleep(30 * time.Millisecond) // let the other JID join the community flight
	releaseAll()
	want := map[string]string{t1: "Alpha", t2: "Beta"}
	for range 2 {
		select {
		case r := <-results:
			if r.err != nil || r.name != want[r.target] {
				t.Fatalf("GroupName(%s) = %q, %v, want %q", r.target, r.name, r.err, want[r.target])
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent GroupName timed out")
		}
	}
	if n := g.count("GetSubGroups"); n != 1 {
		t.Fatalf("GetSubGroups calls = %d, want 1 (coalesced)", n)
	}
	// Two target GroupDetails plus one shared parent lookup.
	if n := g.count("GetGroupInfo"); n != 3 {
		t.Fatalf("GetGroupInfo calls = %d, want 3", n)
	}
}

func TestGroupNameCommunityConcurrencyBound(t *testing.T) {
	c := newGroupNameCache()
	const total = groupNameCommunityConcurrency + 4
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)
	var active, maxActive atomic.Int32
	started := make(chan struct{}, total)
	fetch := func(ctx context.Context) groupCommunityResult {
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			active.Add(-1)
			return groupCommunityResult{err: ctx.Err()}
		}
		active.Add(-1)
		return groupCommunityResult{live: true}
	}
	now := func() time.Time { return t0 }
	put := func(string, CommunityDetails) {}
	results := make(chan error, total)
	for i := range total {
		id := fmt.Sprintf("p-%d@g.us", i)
		go func() {
			res := c.getCommunity(context.Background(), id, now, fetch, put)
			results <- res.err
		}()
	}
	for range groupNameCommunityConcurrency {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("community fetches did not start")
		}
	}
	select {
	case <-started:
		t.Fatalf("more than %d community fetches ran concurrently", groupNameCommunityConcurrency)
	case <-time.After(50 * time.Millisecond):
	}
	if got := maxActive.Load(); got != groupNameCommunityConcurrency {
		t.Fatalf("concurrent fetches = %d, want %d", got, groupNameCommunityConcurrency)
	}
	releaseAll()
	for range total {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("getCommunity error = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("community resolve timed out")
		}
	}
	if got := maxActive.Load(); got > groupNameCommunityConcurrency {
		t.Fatalf("peak concurrent fetches = %d, limit %d", got, groupNameCommunityConcurrency)
	}
}

func TestGroupNameCommunityCancellation(t *testing.T) {
	t.Run("during fetch", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup("p-1@g.us", "One", types.EmptyJID, true, false)
		b.storeGroup("p-2@g.us", "Two", types.EmptyJID, true, false)
		started := make(chan struct{})
		var startOnce sync.Once
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrGroupNotFound
		}
		g.subGroups = func(ctx context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
			if j.String() == "p-1@g.us" {
				startOnce.Do(func() { close(started) })
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := b.GroupName(ctx, "missing@g.us")
			done <- err
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("community fetch did not start")
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("GroupName error = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cancelled GroupName did not return promptly")
		}
		if n := g.count("GetSubGroups"); n != 1 {
			t.Fatalf("GetSubGroups calls = %d, want 1", n)
		}
	})

	t.Run("waiting for slot", func(t *testing.T) {
		c := newGroupNameCache()
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseAll)
		started := make(chan struct{}, groupNameCommunityConcurrency)
		var fetches atomic.Int32
		fetch := func(ctx context.Context) groupCommunityResult {
			fetches.Add(1)
			started <- struct{}{}
			select {
			case <-release:
				return groupCommunityResult{live: true}
			case <-ctx.Done():
				return groupCommunityResult{err: ctx.Err()}
			}
		}
		now := func() time.Time { return t0 }
		put := func(string, CommunityDetails) {}
		var wg sync.WaitGroup
		for i := range groupNameCommunityConcurrency {
			id := fmt.Sprintf("busy-%d@g.us", i)
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = c.getCommunity(context.Background(), id, now, fetch, put)
			}()
		}
		for range groupNameCommunityConcurrency {
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("community fetches did not start")
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			res := c.getCommunity(ctx, "wait@g.us", now, fetch, put)
			done <- res.err
		}()
		time.Sleep(20 * time.Millisecond) // let it wait for a slot
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiting getCommunity error = %v, want context.Canceled", err)
			}
		case <-time.After(time.Second):
			t.Fatal("waiting getCommunity did not return promptly")
		}
		if n := fetches.Load(); n != groupNameCommunityConcurrency {
			t.Fatalf("fetches = %d, want %d (cancelled waiter never fetched)", n, groupNameCommunityConcurrency)
		}
		releaseAll()
		wg.Wait()
	})

	t.Run("waiting on flight", func(t *testing.T) {
		c := newGroupNameCache()
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseAll)
		started := make(chan struct{}, 1)
		var fetches atomic.Int32
		fetch := func(ctx context.Context) groupCommunityResult {
			fetches.Add(1)
			started <- struct{}{}
			select {
			case <-release:
				return groupCommunityResult{live: true}
			case <-ctx.Done():
				return groupCommunityResult{err: ctx.Err()}
			}
		}
		now := func() time.Time { return t0 }
		put := func(string, CommunityDetails) {}
		leader := make(chan error, 1)
		go func() {
			res := c.getCommunity(context.Background(), "shared@g.us", now, fetch, put)
			leader <- res.err
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("leader fetch did not start")
		}
		ctx, cancel := context.WithCancel(context.Background())
		waiter := make(chan error, 1)
		go func() {
			res := c.getCommunity(ctx, "shared@g.us", now, fetch, put)
			waiter <- res.err
		}()
		time.Sleep(20 * time.Millisecond)
		cancel()
		select {
		case err := <-waiter:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("flight waiter error = %v, want context.Canceled", err)
			}
		case <-time.After(time.Second):
			t.Fatal("flight waiter did not return promptly")
		}
		if n := fetches.Load(); n != 1 {
			t.Fatalf("fetches = %d, want 1", n)
		}
		releaseAll()
		select {
		case err := <-leader:
			if err != nil {
				t.Fatalf("leader error = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("leader timed out")
		}
	})
}

func TestGroupNameCommunityCacheResetOnLogout(t *testing.T) {
	const parent = "p-1@g.us"
	b, g, _ := newGroupFake(t)
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, whatsmeow.ErrGroupNotFound
	}
	g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid("c-1@g.us"), GroupName: types.GroupName{Name: "Old Community"}}}, nil
	}
	if got, err := b.GroupName(context.Background(), "c-1@g.us"); err != nil || got != "Old Community" {
		t.Fatalf("old GroupName = %q, %v", got, err)
	}
	next := &groupFakeWA{fakeWA: newFakeWA().pair()}
	next.setConnected(true)
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	if err := b.Logout(context.Background()); err != nil {
		t.Fatalf("logout: %v", err)
	}
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	next.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, whatsmeow.ErrGroupNotFound
	}
	next.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid("c-1@g.us"), GroupName: types.GroupName{Name: "New Community"}}}, nil
	}
	if got, err := b.GroupName(context.Background(), "c-1@g.us"); err != nil || got != "New Community" {
		t.Fatalf("new GroupName = %q, %v", got, err)
	}
	if n := next.count("GetSubGroups"); n != 1 {
		t.Fatalf("new session GetSubGroups calls = %d, want 1", n)
	}
	if n := g.count("GetSubGroups"); n != 1 {
		t.Fatalf("old session GetSubGroups calls = %d, want 1", n)
	}
}

func TestGroupNameCommunityNoMatchNegativeCache(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.storeGroup("p-1@g.us", "Club", types.EmptyJID, true, false)
	g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid("else@g.us"), GroupName: types.GroupName{Name: "Else"}}}, nil
	}
	for i := range 2 {
		got, err := b.GroupName(context.Background(), "missing@g.us")
		if err != nil || got != "" {
			t.Fatalf("call %d GroupName = %q, %v", i, got, err)
		}
	}
	if g.count("GetSubGroups") != 1 {
		t.Fatalf("GetSubGroups calls = %d, want 1", g.count("GetSubGroups"))
	}
}

func TestGroupNameTransientErrorsNotCached(t *testing.T) {
	t.Run("group details error", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		rate := errors.New("rate limited")
		var calls atomic.Int32
		g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
			if calls.Add(1) == 1 {
				return nil, rate
			}
			return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "Recovered"}}, nil
		}
		got, err := b.GroupName(context.Background(), group)
		if got != "" || !errors.Is(err, rate) {
			t.Fatalf("transient GroupName = %q, %v (want empty, rate error)", got, err)
		}
		got, err = b.GroupName(context.Background(), group)
		if err != nil || got != "Recovered" {
			t.Fatalf("retried GroupName = %q, %v", got, err)
		}
		if g.count("GetGroupInfo") != 2 {
			t.Fatalf("GetGroupInfo calls = %d, want 2", g.count("GetGroupInfo"))
		}
	})

	t.Run("offline", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.setConnected(false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrNotConnected
		}
		if got, err := b.GroupName(context.Background(), group); err != nil || got != "" {
			t.Fatalf("offline GroupName = %q, %v", got, err)
		}
		g.setConnected(true)
		g.groupInfo = groupWith("Back Online")
		if got, err := b.GroupName(context.Background(), group); err != nil || got != "Back Online" {
			t.Fatalf("online GroupName = %q, %v", got, err)
		}
		if g.count("GetGroupInfo") != 2 {
			t.Fatalf("GetGroupInfo calls = %d, want 2", g.count("GetGroupInfo"))
		}
	})

	t.Run("community no match", func(t *testing.T) {
		b, g, clk := newGroupFake(t)
		b.storeGroup("p-1@g.us", "Club", types.EmptyJID, true, false)
		rate := errors.New("rate limited")
		var groupInfos atomic.Int32
		g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
			if j.String() == "missing@g.us" {
				groupInfos.Add(1)
			}
			return nil, rate
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return []*types.GroupLinkTarget{{JID: jid("else@g.us"), GroupName: types.GroupName{Name: "Else"}}}, nil
		}
		for i := range 2 {
			got, err := b.GroupName(context.Background(), "missing@g.us")
			if got != "" || !errors.Is(err, rate) {
				t.Fatalf("call %d GroupName = %q, %v (want empty, rate error)", i, got, err)
			}
		}
		if groupInfos.Load() != 2 {
			t.Fatalf("GetGroupInfo(missing) calls = %d, want 2 (transient miss not cached)", groupInfos.Load())
		}
		if g.count("GetSubGroups") != 1 {
			t.Fatalf("GetSubGroups calls = %d, want 1 (live community details cached)", g.count("GetSubGroups"))
		}
		clk.add(groupNameCommunityTTL)
		got, err := b.GroupName(context.Background(), "missing@g.us")
		if got != "" || !errors.Is(err, rate) {
			t.Fatalf("after TTL GroupName = %q, %v (want empty, rate error)", got, err)
		}
		if groupInfos.Load() != 3 {
			t.Fatalf("GetGroupInfo(missing) calls = %d, want 3", groupInfos.Load())
		}
		if g.count("GetSubGroups") != 2 {
			t.Fatalf("after TTL GetSubGroups calls = %d, want 2", g.count("GetSubGroups"))
		}
		// Once GroupDetails is definitive again, the live community scan
		// allows a normal negative cache.
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrGroupNotFound
		}
		for i := range 2 {
			if got, err := b.GroupName(context.Background(), "missing@g.us"); err != nil || got != "" {
				t.Fatalf("definitive miss %d GroupName = %q, %v", i, got, err)
			}
		}
		if groupInfos.Load() != 3 {
			t.Fatalf("GetGroupInfo(missing) calls = %d, want 3 (negative cached)", groupInfos.Load())
		}
		if g.count("GetSubGroups") != 2 {
			t.Fatalf("GetSubGroups calls = %d, want 2 (live community reused)", g.count("GetSubGroups"))
		}
	})

	t.Run("provider deadline and cancel are transient", func(t *testing.T) {
		for _, cause := range []error{context.DeadlineExceeded, context.Canceled} {
			t.Run(cause.Error(), func(t *testing.T) {
				b, g, _ := newGroupFake(t)
				g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
					return nil, cause
				}
				for i := range 2 {
					got, err := b.GroupName(context.Background(), group)
					if got != "" || !errors.Is(err, cause) {
						t.Fatalf("call %d GroupName = %q, %v (want empty, %v)", i, got, err, cause)
					}
				}
				if n := g.count("GetGroupInfo"); n != 2 {
					t.Fatalf("GetGroupInfo calls = %d, want 2 (provider context error not cached)", n)
				}
			})
		}
	})
}

func TestGroupNameWrappedDefinitiveErrors(t *testing.T) {
	t.Run("wrapped not found is a negative-cached definitive miss", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, fmt.Errorf("detail: %w", model.ErrNotFound)
		}
		for i := range 2 {
			got, err := b.GroupName(context.Background(), group)
			if err != nil || got != "" {
				t.Fatalf("call %d GroupName = %q, %v", i, got, err)
			}
		}
		if n := g.count("GetGroupInfo"); n != 1 {
			t.Fatalf("GetGroupInfo calls = %d, want 1 (negative cached)", n)
		}
	})

	t.Run("wrapped invalid surfaces without caching", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, fmt.Errorf("detail: %w", model.ErrInvalid)
		}
		for i := range 2 {
			got, err := b.GroupName(context.Background(), group)
			if got != "" || !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("call %d GroupName = %q, %v (want wrapped ErrInvalid)", i, got, err)
			}
		}
		if n := g.count("GetGroupInfo"); n != 2 {
			t.Fatalf("GetGroupInfo calls = %d, want 2 (errors not cached)", n)
		}
	})
}

func TestGroupNameFallbackNotCached(t *testing.T) {
	const parent = "p-1@g.us"
	const target = "a-1@g.us"

	t.Run("offline fallback then online within TTL", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup(parent, "Club", types.EmptyJID, true, false)
		b.storeGroup(target, "", jid(parent), false, true)
		g.setConnected(false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrNotConnected
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return nil, whatsmeow.ErrNotConnected
		}
		got, err := b.GroupName(context.Background(), target)
		if err != nil || got != "Announcements" {
			t.Fatalf("offline GroupName = %q, %v, want stored fallback Announcements", got, err)
		}
		if n := g.count("GetSubGroups"); n != 1 {
			t.Fatalf("offline GetSubGroups calls = %d, want 1", n)
		}
		// Back online within the community TTL: the fallback was not cached.
		g.setConnected(true)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrGroupNotFound
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return []*types.GroupLinkTarget{{
				JID:               jid(target),
				GroupName:         types.GroupName{Name: "Live News"},
				GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true},
			}}, nil
		}
		got, err = b.GroupName(context.Background(), target)
		if err != nil || got != "Live News" {
			t.Fatalf("online GroupName = %q, %v, want Live News", got, err)
		}
		if n := g.count("GetSubGroups"); n != 2 {
			t.Fatalf("online GetSubGroups calls = %d, want 2", n)
		}
		// The genuine live answer is cached now.
		if got, err := b.GroupName(context.Background(), target); err != nil || got != "Live News" {
			t.Fatalf("cached online GroupName = %q, %v", got, err)
		}
		if n := g.count("GetSubGroups"); n != 2 {
			t.Fatalf("cached GetSubGroups calls = %d, want 2", n)
		}
	})

	t.Run("network fallback then live within TTL", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup(parent, "Club", types.EmptyJID, true, false)
		b.storeGroup(target, "", jid(parent), false, true)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrGroupNotFound
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return nil, errors.New("rate limited")
		}
		got, err := b.GroupName(context.Background(), target)
		if err != nil || got != "Announcements" {
			t.Fatalf("fallback GroupName = %q, %v, want stored fallback Announcements", got, err)
		}
		if n := g.count("GetSubGroups"); n != 1 {
			t.Fatalf("GetSubGroups calls = %d, want 1", n)
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return []*types.GroupLinkTarget{{
				JID:               jid(target),
				GroupName:         types.GroupName{Name: "Live News"},
				GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true},
			}}, nil
		}
		got, err = b.GroupName(context.Background(), target)
		if err != nil || got != "Live News" {
			t.Fatalf("live GroupName = %q, %v, want Live News", got, err)
		}
		if n := g.count("GetSubGroups"); n != 2 {
			t.Fatalf("live GetSubGroups calls = %d, want 2", n)
		}
	})

	t.Run("offline with community no name retries online", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup(parent, "Club", types.EmptyJID, true, false)
		g.setConnected(false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, whatsmeow.ErrNotConnected
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return nil, whatsmeow.ErrNotConnected
		}
		got, err := b.GroupName(context.Background(), "missing@g.us")
		if err != nil || got != "" {
			t.Fatalf("offline GroupName = %q, %v", got, err)
		}
		if n := g.count("GetSubGroups"); n != 1 {
			t.Fatalf("offline GetSubGroups calls = %d, want 1", n)
		}
		g.setConnected(true)
		g.groupInfo = groupWith("Back Online")
		got, err = b.GroupName(context.Background(), "missing@g.us")
		if err != nil || got != "Back Online" {
			t.Fatalf("online GroupName = %q, %v", got, err)
		}
	})
}

func TestGroupNameCommunityCanceledLeaderWaiterRetries(t *testing.T) {
	const (
		parent = "p-1@g.us"
		t1     = "c-1@g.us"
		t2     = "c-2@g.us"
	)
	b, g, _ := newGroupFake(t)
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, whatsmeow.ErrGroupNotFound
	}
	started := make(chan struct{})
	var subCalls atomic.Int32
	g.subGroups = func(c context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
		if j.String() != parent {
			return nil, nil
		}
		if subCalls.Add(1) == 1 {
			close(started)
			<-c.Done()
			return nil, c.Err()
		}
		return []*types.GroupLinkTarget{
			{JID: jid(t1), GroupName: types.GroupName{Name: "Recovered One"}},
			{JID: jid(t2), GroupName: types.GroupName{Name: "Recovered Two"}},
		}, nil
	}
	lctx, cancel := context.WithCancel(context.Background())
	leader := make(chan error, 1)
	go func() {
		_, err := b.GroupName(lctx, t1)
		leader <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("community fetch did not start")
	}
	type result struct {
		name string
		err  error
	}
	waiter := make(chan result, 1)
	go func() {
		name, err := b.GroupName(context.Background(), t2)
		waiter <- result{name, err}
	}()
	time.Sleep(30 * time.Millisecond) // let the live waiter join the community flight
	cancel()
	select {
	case err := <-leader:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("leader error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("leader timed out")
	}
	select {
	case r := <-waiter:
		if r.err != nil || r.name != "Recovered Two" {
			t.Fatalf("waiter GroupName = %q, %v, want Recovered Two", r.name, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter timed out")
	}
	if n := subCalls.Load(); n != 2 {
		t.Fatalf("GetSubGroups calls = %d, want 2 (canceled leader retried for live waiter)", n)
	}
}

func TestGroupNameInvalidJID(t *testing.T) {
	b, g, _ := newGroupFake(t)
	for _, bad := range []string{
		"", "garbage", dm, "111@lid", "1@newsletter", "status@broadcast",
		"@g.us", "a@b@g.us", strings.Repeat("x", 10*1024),
	} {
		if _, err := b.GroupName(context.Background(), bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("GroupName(%q) = %v, want ErrInvalid", bad, err)
		}
	}
	if g.count("GetGroupInfo") != 0 || g.count("GetSubGroups") != 0 {
		t.Fatal("network used for invalid JIDs")
	}
	_ = b.Close()
	if _, err := b.GroupName(context.Background(), group); !errors.Is(err, ErrClosed) || !errors.Is(err, model.ErrClosed) || errors.Is(err, model.ErrOffline) {
		t.Fatalf("closed: %v (want ErrClosed/model.ErrClosed, not offline)", err)
	}
	if _, err := b.GroupName(context.Background(), dm); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("closed invalid: %v", err)
	}
}

func TestGroupNameContextClosedAndStoreErrors(t *testing.T) {
	ctx := context.Background()

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	b, _, _ := newGroupFake(t)
	if _, err := b.GroupName(cancelled, group); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled: %v", err)
	}

	b2, g2, _ := newGroupFake(t)
	started := make(chan struct{})
	g2.groupInfo = func(c context.Context, _ types.JID) (*types.GroupInfo, error) {
		close(started)
		<-c.Done()
		return nil, c.Err()
	}
	midCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := b2.GroupName(midCtx, group)
		done <- err
	}()
	<-started
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled mid-flight: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled GroupName did not return")
	}
	g2.groupInfo = groupWith("After Cancel")
	if got, err := b2.GroupName(ctx, group); err != nil || got != "After Cancel" {
		t.Fatalf("after cancel GroupName = %q, %v", got, err)
	}

	b3, _, _ := newGroupFake(t)
	b3.cur().end()
	if _, err := b3.GroupName(ctx, group); !errors.Is(err, errSessionEnded) || !errors.Is(err, ErrNotReady) ||
		!errors.Is(err, model.ErrOffline) || !errors.Is(err, model.ErrSessionEnded) ||
		errors.Is(err, ErrClosed) || errors.Is(err, model.ErrClosed) {
		t.Fatalf("ended session: %v (want ErrNotReady/ErrOffline/ErrSessionEnded, not closed)", err)
	}

	b4, _, _ := newGroupFake(t)
	breakStore(t, b4)
	if _, err := b4.GroupName(ctx, group); err == nil || errors.Is(err, model.ErrInvalid) {
		t.Fatalf("broken store: %v", err)
	}
}

func TestGroupNameSingleflight(t *testing.T) {
	const parent = "p-1@g.us"
	const target = "c-1@g.us"
	b, g, _ := newGroupFake(t)
	b.storeGroup(parent, "Club", types.EmptyJID, true, false)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	g.subGroups = func(c context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
		if j.String() != parent {
			return nil, nil
		}
		once.Do(func() { close(started) })
		select {
		case <-release:
		case <-c.Done():
			return nil, c.Err()
		}
		return []*types.GroupLinkTarget{{JID: jid(target), GroupName: types.GroupName{Name: "Unjoined"}}}, nil
	}
	type result struct {
		name string
		err  error
	}
	const callers = 5
	results := make(chan result, callers)
	for range callers {
		go func() {
			name, err := b.GroupName(context.Background(), target)
			results <- result{name, err}
		}()
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("community lookup did not start")
	}
	time.Sleep(30 * time.Millisecond) // let the other callers join the flight
	close(release)
	for range callers {
		select {
		case r := <-results:
			if r.err != nil || r.name != "Unjoined" {
				t.Fatalf("GroupName = %q, %v", r.name, r.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("GroupName caller timed out")
		}
	}
	if g.count("GetSubGroups") != 1 {
		t.Fatalf("GetSubGroups calls = %d, want 1", g.count("GetSubGroups"))
	}
}

func TestGroupNameWaitersOnCancellation(t *testing.T) {
	const parent = "p-1@g.us"
	const target = "c-1@g.us"

	t.Run("waiter cancel", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		b.storeGroup(parent, "Club", types.EmptyJID, true, false)
		started := make(chan struct{})
		release := make(chan struct{})
		g.subGroups = func(c context.Context, _ types.JID) ([]*types.GroupLinkTarget, error) {
			close(started)
			select {
			case <-release:
			case <-c.Done():
				return nil, c.Err()
			}
			return []*types.GroupLinkTarget{{JID: jid(target), GroupName: types.GroupName{Name: "Unjoined"}}}, nil
		}
		leader := make(chan error, 1)
		go func() {
			name, err := b.GroupName(context.Background(), target)
			if err == nil && name != "Unjoined" {
				err = errors.New("unexpected name " + name)
			}
			leader <- err
		}()
		<-started
		wctx, cancel := context.WithCancel(context.Background())
		waiter := make(chan error, 1)
		go func() {
			_, err := b.GroupName(wctx, target)
			waiter <- err
		}()
		time.Sleep(20 * time.Millisecond)
		cancel()
		select {
		case err := <-waiter:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter error = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("waiter did not return after cancel")
		}
		close(release)
		select {
		case err := <-leader:
			if err != nil {
				t.Fatalf("leader error = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("leader timed out")
		}
		if g.count("GetSubGroups") != 1 {
			t.Fatalf("GetSubGroups calls = %d, want 1", g.count("GetSubGroups"))
		}
	})

	t.Run("leader cancelled waiter retries", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		var calls atomic.Int32
		started := make(chan struct{})
		g.groupInfo = func(c context.Context, j types.JID) (*types.GroupInfo, error) {
			if j.String() != target {
				return nil, whatsmeow.ErrGroupNotFound
			}
			if calls.Add(1) == 1 {
				close(started)
				<-c.Done()
				return nil, c.Err()
			}
			return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "Retried"}}, nil
		}
		lctx, cancel := context.WithCancel(context.Background())
		leader := make(chan error, 1)
		go func() {
			name, err := b.GroupName(lctx, target)
			if err == nil && name != "" {
				err = errors.New("leader unexpectedly got name " + name)
			}
			leader <- err
		}()
		<-started
		waiter := make(chan string, 1)
		go func() {
			name, _ := b.GroupName(context.Background(), target)
			waiter <- name
		}()
		time.Sleep(30 * time.Millisecond)
		cancel()
		select {
		case err := <-leader:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("leader error = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("leader timed out")
		}
		select {
		case name := <-waiter:
			if name != "Retried" {
				t.Fatalf("waiter got %q, want Retried", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("waiter timed out")
		}
		if calls.Load() != 2 {
			t.Fatalf("GetGroupInfo calls = %d, want 2", calls.Load())
		}
	})
}

func TestGroupNameCachePanicReleasesWaiter(t *testing.T) {
	c := newGroupNameCache()
	var calls atomic.Int32
	started := make(chan struct{})
	fetch := func(context.Context) groupNameResult {
		if calls.Add(1) == 1 {
			close(started)
			panic("fetch panic")
		}
		return groupNameResult{name: "Recovered", cacheable: true}
	}
	now := func() time.Time { return t0 }
	put := func(id, name string) { c.put(id, name, t0) }
	leader := make(chan any, 1)
	go func() {
		defer func() { leader <- recover() }()
		c.getOrFetch(context.Background(), group, now, fetch, put)
	}()
	<-started
	waiter := make(chan groupNameResult, 1)
	go func() {
		waiter <- c.getOrFetch(context.Background(), group, now, fetch, put)
	}()
	select {
	case r := <-waiter:
		if r.err != nil || r.name != "Recovered" {
			t.Fatalf("waiter result = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter stuck after panic")
	}
	if p := <-leader; p == nil {
		t.Fatal("leader did not panic")
	}
	if calls.Load() != 2 {
		t.Fatalf("fetch calls = %d, want 2", calls.Load())
	}
}

func TestGroupNameCacheResetOnLogout(t *testing.T) {
	b, g, _ := newGroupFake(t)
	next := &groupFakeWA{fakeWA: newFakeWA().pair()}
	next.setConnected(true)
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	const oldID, missID = "old-1@g.us", "miss-1@g.us"
	g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.String() == oldID {
			return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "Old Team"}}, nil
		}
		return nil, whatsmeow.ErrGroupNotFound
	}
	if got, err := b.GroupName(context.Background(), oldID); err != nil || got != "Old Team" {
		t.Fatalf("old GroupName = %q, %v", got, err)
	}
	if got, err := b.GroupName(context.Background(), missID); err != nil || got != "" {
		t.Fatalf("old miss GroupName = %q, %v", got, err)
	}
	oldCalls := g.count("GetGroupInfo")
	if got, err := b.GroupName(context.Background(), oldID); err != nil || got != "Old Team" {
		t.Fatalf("cached old GroupName = %q, %v", got, err)
	}
	if got, err := b.GroupName(context.Background(), missID); err != nil || got != "" {
		t.Fatalf("cached old miss GroupName = %q, %v", got, err)
	}
	if g.count("GetGroupInfo") != oldCalls {
		t.Fatalf("old cache calls = %d, want %d", g.count("GetGroupInfo"), oldCalls)
	}
	if err := b.Logout(context.Background()); err != nil {
		t.Fatalf("logout: %v", err)
	}
	next.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		switch j.String() {
		case oldID:
			return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "New Team"}}, nil
		case missID:
			return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "Fresh Group"}}, nil
		}
		return nil, whatsmeow.ErrGroupNotFound
	}
	if got, err := b.GroupName(context.Background(), oldID); err != nil || got != "New Team" {
		t.Fatalf("new account GroupName = %q, %v", got, err)
	}
	if got, err := b.GroupName(context.Background(), missID); err != nil || got != "Fresh Group" {
		t.Fatalf("new account miss GroupName = %q, %v", got, err)
	}
	if g.count("GetGroupInfo") != oldCalls {
		t.Fatalf("old account used after logout: %d calls", g.count("GetGroupInfo"))
	}
}
