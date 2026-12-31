package backend

import (
	"context"
	"errors"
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
	if g.count("GetSubGroups") != 3 {
		t.Fatalf("second GetSubGroups calls = %d, want 3 total", g.count("GetSubGroups"))
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(queried, []string{"p-1@g.us", "p-1@g.us", "p-2@g.us"}) {
		t.Fatalf("community query order = %v", queried)
	}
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
		var calls atomic.Int32
		g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
			if calls.Add(1) == 1 {
				return nil, errors.New("rate limited")
			}
			return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "Recovered"}}, nil
		}
		got, err := b.GroupName(context.Background(), group)
		if err != nil || got != "" {
			t.Fatalf("transient GroupName = %q, %v", got, err)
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
		b, g, _ := newGroupFake(t)
		b.storeGroup("p-1@g.us", "Club", types.EmptyJID, true, false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			return nil, errors.New("rate limited")
		}
		g.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
			return []*types.GroupLinkTarget{{JID: jid("else@g.us"), GroupName: types.GroupName{Name: "Else"}}}, nil
		}
		for i := range 2 {
			if got, err := b.GroupName(context.Background(), "missing@g.us"); err != nil || got != "" {
				t.Fatalf("call %d GroupName = %q, %v", i, got, err)
			}
		}
		if g.count("GetSubGroups") != 2 {
			t.Fatalf("GetSubGroups calls = %d, want 2 (transient miss not cached)", g.count("GetSubGroups"))
		}
	})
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
	if _, err := b.GroupName(context.Background(), group); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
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
	if _, err := b3.GroupName(ctx, group); !errors.Is(err, errSessionEnded) {
		t.Fatalf("ended session: %v", err)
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
