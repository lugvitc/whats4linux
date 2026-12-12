package backend

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/lugvitc/whats4linux/internal/model"
)

const rosterGroup = "120363000000000001@g.us"

// lidGroupInfo is a LID-addressed group: us (PN 777 / LID 778, admin),
// 999 (LID 111, known in the list), a LID-only member 4242 and a PN-only
// member 555 (no LID).
func lidGroupInfo(selfAdmin bool) *types.GroupInfo {
	return &types.GroupInfo{
		JID:       jid(rosterGroup),
		GroupName: types.GroupName{Name: "Roster"},
		Participants: []types.GroupParticipant{
			{JID: jid("778@lid"), PhoneNumber: jid("777@s.whatsapp.net"), IsAdmin: selfAdmin},
			{JID: jid("111@lid"), PhoneNumber: jid("999@s.whatsapp.net")},
			{JID: jid("4242@lid")},
			{JID: jid("555@s.whatsapp.net")},
		},
		AddressingMode: types.AddressingModeLID,
	}
}

func pnGroupInfo() *types.GroupInfo {
	return &types.GroupInfo{
		JID: jid(rosterGroup),
		Participants: []types.GroupParticipant{
			{JID: jid("777@s.whatsapp.net"), LID: jid("778@lid")},
			{JID: jid("999@s.whatsapp.net"), LID: jid("111@lid"), IsSuperAdmin: true},
		},
		AddressingMode: types.AddressingModePN,
	}
}

func TestRosterContents(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(true), nil }
	r, err := b.roster(context.Background(), rosterGroup, rosterMaxAge)
	if err != nil {
		t.Fatal(err)
	}
	if !r.SelfAdmin || !r.LIDAddressed || !r.FetchedAt.Equal(t0) {
		t.Fatalf("roster flags %+v", r)
	}
	got := map[string]bool{}
	for _, m := range r.Members {
		got[m.JID] = true
	}
	for _, want := range []string{"777@s.whatsapp.net", "999@s.whatsapp.net", "4242@lid", "555@s.whatsapp.net"} {
		if !got[want] {
			t.Errorf("member %s missing from %+v", want, r.Members)
		}
	}
	wantLID := map[string]string{"778": "778@lid", "111": "111@lid", "4242": "4242@lid"}
	if len(r.LIDUsers) != len(wantLID) {
		t.Fatalf("LIDUsers %v", r.LIDUsers)
	}
	for k, v := range wantLID {
		if r.LIDUsers[k] != v {
			t.Errorf("LIDUsers[%s] = %q", k, r.LIDUsers[k])
		}
	}
	// PN-addressed group: not LID-addressed, LIDs from the participant list.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	r, err = b.roster(context.Background(), rosterGroup, 0) // 0 always fetches
	if err != nil {
		t.Fatal(err)
	}
	if r.SelfAdmin || r.LIDAddressed || r.LIDUsers["111"] != "111@lid" || len(r.Members) != 2 {
		t.Fatalf("PN roster %+v", r)
	}
}

func TestRosterCacheAndRefresh(t *testing.T) {
	b, g, clk := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }
	ctx := context.Background()
	if _, ok := b.cachedRoster(rosterGroup); ok {
		t.Fatal("cached roster before any fetch")
	}
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("miss fetched %d times", n)
	}
	clk.add(rosterMaxAge - time.Second)
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil || g.count("GetGroupInfo") != 1 {
		t.Fatalf("hit refetched (%d) err %v", g.count("GetGroupInfo"), err)
	}
	clk.add(2 * time.Second)
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil || g.count("GetGroupInfo") != 2 {
		t.Fatalf("stale not refetched (%d) err %v", g.count("GetGroupInfo"), err)
	}
	// A failed fetch keeps the cached roster.
	boom := errors.New("boom")
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, boom }
	if _, err := b.roster(ctx, rosterGroup, 0); !errors.Is(err, boom) {
		t.Fatalf("fetch error %v", err)
	}
	if r, ok := b.cachedRoster(rosterGroup); !ok || len(r.Members) != 4 {
		t.Fatalf("failed fetch dropped the cache: %+v %v", r, ok)
	}
	// Not found maps to model.ErrNotFound.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrGroupNotFound }
	if _, err := b.roster(ctx, rosterGroup, 0); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("not found: %v", err)
	}
	// Non-group chats and garbage are invalid, without network.
	before := g.count("GetGroupInfo")
	for _, id := range []string{"555@s.whatsapp.net", "", "x@@y", string(make([]byte, maxJIDLen+1))} {
		if _, err := b.roster(ctx, id, rosterMaxAge); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("roster(%q): %v", id, err)
		}
		if _, ok := b.cachedRoster(id); ok {
			t.Errorf("cachedRoster(%q) ok", id)
		}
		b.refreshRosterAsync(id, func(groupRoster) { t.Errorf("callback for %q", id) })
	}
	if g.count("GetGroupInfo") != before {
		t.Fatal("invalid chat fetched")
	}
	// A cancelled ctx returns at once.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.roster(cctx, rosterGroup, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx: %v", err)
	}
}

func TestRosterStaleAfterGroupChange(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }
	ctx := context.Background()
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup)})
	r, ok := b.cachedRoster(rosterGroup)
	if !ok || !r.FetchedAt.IsZero() || len(r.Members) != 4 {
		t.Fatalf("after change: %+v %v", r, ok)
	}
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(true), nil }
	if r, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil || !r.SelfAdmin || g.count("GetGroupInfo") != 2 {
		t.Fatalf("stale roster not refetched: %+v %v", r, err)
	}
	// Changes to unknown groups and empty JIDs are ignored.
	b.handleEvent(&events.GroupInfo{JID: jid("999-1@g.us")})
	b.handleEvent(&events.GroupInfo{})
	if r, _ := b.cachedRoster(rosterGroup); r.FetchedAt.IsZero() {
		t.Fatal("unrelated change made the roster stale")
	}
}

func TestRosterConcurrentDeduplicated(t *testing.T) {
	b, g, _ := newGroupFake(t)
	release := make(chan struct{})
	var started atomic.Int32
	g.groupInfo = func(ctx context.Context, _ types.JID) (*types.GroupInfo, error) {
		started.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return lidGroupInfo(true), nil
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := b.roster(context.Background(), rosterGroup, rosterMaxAge)
			if err == nil && !r.SelfAdmin {
				err = errors.New("wrong roster")
			}
			errs <- err
		}()
	}
	var thens sync.WaitGroup
	var called atomic.Int32
	for range 3 {
		thens.Add(1)
		b.refreshRosterAsync(rosterGroup, func(r groupRoster) {
			defer thens.Done()
			if r.SelfAdmin {
				called.Add(1)
			}
		})
	}
	// A panicking callback is contained; the others still run.
	thens.Add(1)
	b.refreshRosterAsync(rosterGroup, func(groupRoster) { thens.Done(); panic("boom") })
	b.refreshRosterAsync(rosterGroup, nil)
	// A waiter whose ctx ends leaves; the shared fetch goes on.
	cctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := b.roster(cctx, rosterGroup, rosterMaxAge)
		done <- err
	}()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	thens.Wait()
	if called.Load() != 3 {
		t.Fatalf("callbacks %d", called.Load())
	}
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("fetched %d times, want 1", n)
	}
}

func TestRosterAsyncFailureNoCallback(t *testing.T) {
	b, g, _ := newGroupFake(t)
	fetched := make(chan struct{})
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		defer close(fetched)
		return nil, errors.New("offline")
	}
	b.refreshRosterAsync(rosterGroup, func(groupRoster) { t.Error("callback after a failed fetch") })
	<-fetched
	// The flight ends after the hook returns; a following roster call
	// starts a new one (and fails the same way).
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("offline") }
	if _, err := b.roster(context.Background(), rosterGroup, 0); err == nil {
		t.Fatal("no error")
	}
	if _, ok := b.cachedRoster(rosterGroup); ok {
		t.Fatal("failure cached")
	}
}

func TestRosterClosedBackend(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(true), nil }
	_ = b.Close()
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err == nil {
		t.Fatal("roster after Close succeeded")
	}
	b.refreshRosterAsync(rosterGroup, func(groupRoster) { t.Error("callback after Close") })
	if g.count("GetGroupInfo") != 0 {
		t.Fatal("fetched after Close")
	}
}

func TestRosterUnpaired(t *testing.T) {
	b, _ := newTestBackend(t) // no client: not logged in
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
}

func TestKeyParticipant(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	// No cached roster: unchanged.
	if got := b.keyParticipant(rosterGroup, "999@s.whatsapp.net"); got != "999@s.whatsapp.net" {
		t.Fatalf("no roster: %s", got)
	}
	// PN-addressed group: unchanged.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	if _, err := b.roster(ctx, rosterGroup, 0); err != nil {
		t.Fatal(err)
	}
	if got := b.keyParticipant(rosterGroup, "999@s.whatsapp.net"); got != "999@s.whatsapp.net" {
		t.Fatalf("PN group: %s", got)
	}
	// LID-addressed group.
	info := lidGroupInfo(false)
	info.Participants = append(info.Participants, types.GroupParticipant{JID: jid("999@s.whatsapp.net")})
	info.Participants[1].PhoneNumber = types.JID{} // 111's number unknown in the list
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return info, nil }
	if _, err := b.roster(ctx, rosterGroup, 0); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"777@s.whatsapp.net":   "778@lid",            // from the participant list
		"999@s.whatsapp.net":   "111@lid",            // from the local LID store
		"999:3@s.whatsapp.net": "111@lid",            // device part dropped
		"555@s.whatsapp.net":   "555@s.whatsapp.net", // no LID known
		"4242@lid":             "4242@lid",           // already a LID
		"garbage@@":            "garbage@@",
	}
	for in, want := range cases {
		if got := b.keyParticipant(rosterGroup, in); got != want {
			t.Errorf("keyParticipant(%s) = %s, want %s", in, got, want)
		}
	}
	// Direct chats never change.
	if got := b.keyParticipant("555@s.whatsapp.net", "999@s.whatsapp.net"); got != "999@s.whatsapp.net" {
		t.Fatalf("direct chat: %s", got)
	}
	// Without a backend context the LID store is still asked.
	b.ctx = nil
	if got := b.keyParticipant(rosterGroup, "999@s.whatsapp.net"); got != "111@lid" {
		t.Fatalf("nil ctx: %s", got)
	}
}

func TestRosterPerSession(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(true), nil }
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.cur().values.clear() // what session.close does on Logout
	if _, ok := b.cachedRoster(rosterGroup); ok {
		t.Fatal("roster survived the session")
	}
}
