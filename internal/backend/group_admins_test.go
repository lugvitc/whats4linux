package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestAdminCache(t *testing.T) {
	c := newAdminCache()
	if _, known := c.isAdmin(group, dm); known {
		t.Fatal("empty cache knows")
	}
	if _, _, known := c.selfState(group); known {
		t.Fatal("empty self state")
	}
	info := model.GroupInfo{JID: group, Name: "G", SelfIsMember: true, Members: []model.Member{
		{JID: "1@s.whatsapp.net", IsAdmin: true}, {JID: "2@s.whatsapp.net", IsSuperAdmin: true}, {JID: dm},
	}}
	c.setFromInfo(group, info, t0)
	info.Members[0].IsAdmin = false // the cache keeps its own copy
	for j, want := range map[string]bool{"1@s.whatsapp.net": true, "2@s.whatsapp.net": true, dm: false, "9@s.whatsapp.net": false} {
		if admin, known := c.isAdmin(group, j); admin != want || !known {
			t.Errorf("isAdmin(%s) = %v %v", j, admin, known)
		}
	}
	if _, known := c.isAdmin(group, ""); known {
		t.Fatal("empty JID known")
	}
	if m, a, k := c.selfState(group); !m || a || !k {
		t.Fatalf("self %v %v %v", m, a, k)
	}
	// Changes: self (by LID) promoted, 1 demoted, 3 joins, dm leaves.
	c.applyChange(group, []string{"778@lid"}, []string{"1@s.whatsapp.net"}, []string{"3@s.whatsapp.net", "2@s.whatsapp.net"},
		[]string{dm}, "777@s.whatsapp.net", "778@lid")
	for j, want := range map[string]bool{"1@s.whatsapp.net": false, "2@s.whatsapp.net": true, "3@s.whatsapp.net": false, dm: false} {
		if admin, known := c.isAdmin(group, j); admin != want || !known {
			t.Errorf("after change isAdmin(%s) = %v %v", j, admin, known)
		}
	}
	if m, a, _ := c.selfState(group); !m || !a {
		t.Fatal("self promotion")
	}
	c.applyChange(group, nil, []string{"777@s.whatsapp.net"}, nil, nil, "777@s.whatsapp.net")
	if _, a, _ := c.selfState(group); a {
		t.Fatal("self demotion")
	}
	c.applyChange(group, nil, nil, nil, []string{"777@s.whatsapp.net"}, "777@s.whatsapp.net", "")
	if m, a, _ := c.selfState(group); m || a {
		t.Fatal("self removal")
	}
	// A chat only known from notifications: only listed JIDs are known.
	const g2 = "2-2@g.us"
	c.applyChange(g2, []string{"5@s.whatsapp.net"}, nil, []string{"777@s.whatsapp.net"}, nil, "777@s.whatsapp.net")
	if admin, known := c.isAdmin(g2, "5@s.whatsapp.net"); !admin || !known {
		t.Fatal("partial admin")
	}
	if _, known := c.isAdmin(g2, "6@s.whatsapp.net"); known {
		t.Fatal("partial entry knows unlisted JIDs")
	}
	if m, _, k := c.selfState(g2); !m || !k {
		t.Fatal("self join")
	}
	// An empty self JID never matches.
	c.applyChange(g2, nil, nil, nil, []string{""}, "")
	if m, _, _ := c.selfState(g2); !m {
		t.Fatal("empty JID matched self")
	}
}

func TestAdminCacheDetails(t *testing.T) {
	c := newAdminCache()
	if _, ok := c.details(group, t0); ok {
		t.Fatal("empty details")
	}
	if _, ok := c.stale(group); ok {
		t.Fatal("empty stale")
	}
	c.setFromInfo(group, model.GroupInfo{JID: group, Name: "G", Members: []model.Member{{JID: dm}}}, t0)
	got, ok := c.details(group, t0.Add(groupDetailsTTL-time.Nanosecond))
	if !ok || got.Name != "G" {
		t.Fatal("fresh details")
	}
	got.Members[0].JID = "changed"
	if again, _ := c.details(group, t0); again.Members[0].JID != dm {
		t.Fatal("details share the cached slice")
	}
	if _, ok := c.details(group, t0.Add(groupDetailsTTL)); ok {
		t.Fatal("served at TTL")
	}
	if _, ok := c.details(group, t0.Add(-time.Second)); ok {
		t.Fatal("served from the future")
	}
	c.invalidate(group)
	c.invalidate("unknown@g.us") // no entry: no-op
	if _, ok := c.details(group, t0); ok {
		t.Fatal("served after invalidate")
	}
	if s, ok := c.stale(group); !ok || s.Name != "G" {
		t.Fatal("stale lost by invalidate")
	}
	// update: on cached and on unknown chats.
	u := c.update(group, model.GroupInfo{Name: "base"}, t0, func(g *model.GroupInfo) { g.Topic = "t" })
	if u.Name != "G" || u.Topic != "t" {
		t.Fatalf("update cached %+v", u)
	}
	if _, ok := c.details(group, t0); ok {
		t.Fatal("update made an invalidated entry fresh")
	}
	if got, _ := c.stale(group); got.Topic != "t" {
		t.Fatal("update lost on a stale entry")
	}
	c.setFromInfo(group, model.GroupInfo{JID: group, Name: "G"}, t0)
	c.update(group, model.GroupInfo{}, t0.Add(time.Second), func(g *model.GroupInfo) { g.Topic = "u" })
	if got, ok := c.details(group, t0.Add(groupDetailsTTL)); !ok || got.Topic != "u" {
		t.Fatal("update of a fresh entry not restamped")
	}
	n := c.update("new@g.us", model.GroupInfo{JID: "new@g.us", Name: "base", SelfIsMember: true, SelfIsAdmin: true}, t0, func(*model.GroupInfo) {})
	if n.Name != "base" {
		t.Fatalf("update new %+v", n)
	}
	if m, a, k := c.selfState("new@g.us"); !m || !a || !k {
		t.Fatal("update self state")
	}
	// claim / release.
	if !c.claim(group, "t1") || c.claim(group, "t1") || !c.claim(group, "t2") {
		t.Fatal("claims")
	}
	c.release(group, "t1")
	if !c.claim(group, "t1") {
		t.Fatal("claim after release")
	}
}

func TestAdminCachePerSession(t *testing.T) {
	b, fk := newPairedFake(t)
	old := b.cur()
	b.admins().setFromInfo(group, model.GroupInfo{JID: group, Members: []model.Member{{JID: dm, IsAdmin: true}}}, b.clock())
	b.recordTimer(dm, 3600, 1)
	b.abouts().put(dm, aboutEntry{about: "a", at: b.clock()})
	if admin, _ := b.admins().isAdmin(group, dm); !admin {
		t.Fatal("not cached")
	}
	next := newFakeWA()
	b.newSession = func() (*session, error) { return b.openTestSession(next) }
	_ = fk
	if err := b.Logout(context.Background()); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if b.cur() == old {
		t.Fatal("session not replaced")
	}
	if _, known := b.admins().isAdmin(group, dm); known {
		t.Fatal("admin cache survived logout")
	}
	if b.storedTimer(dm) != 0 {
		t.Fatal("timers survived logout")
	}
	if _, ok := b.abouts().get(dm, b.clock()); ok {
		t.Fatal("about survived logout")
	}
	// The closed session's values are purged: writes there are not kept.
	adminsOf(old).setFromInfo(group, model.GroupInfo{}, t0)
	if _, ok := adminsOf(old).stale(group); ok {
		t.Fatal("closed session keeps values")
	}
}

func TestAdminCacheMarkLeftAndKeys(t *testing.T) {
	c := newAdminCache()
	c.addKeys(group, map[string]bool{"x@lid": true}) // nothing cached: ignored
	if _, known := c.isAdmin(group, "x@lid"); known {
		t.Fatal("keys without an entry")
	}
	c.setFromInfo(group, model.GroupInfo{JID: group, Name: "Cached", SelfIsMember: true, SelfIsAdmin: true,
		Members: []model.Member{{JID: dm, IsAdmin: true}}}, t0)
	c.addKeys(group, map[string]bool{"555@lid": true, dm: false, "": true})
	if admin, _ := c.isAdmin(group, "555@lid"); !admin {
		t.Fatal("raw key")
	}
	if admin, _ := c.isAdmin(group, dm); !admin {
		t.Fatal("addKeys demoted a canonical admin")
	}
	left := c.markLeft(group, "", t0)
	if left.Name != "Cached" || left.JID != group || left.SelfIsMember || left.SelfIsAdmin || left.Members != nil {
		t.Fatalf("markLeft %+v", left)
	}
	if got, ok := c.details(group, t0); !ok || got.Members != nil {
		t.Fatal("markLeft not fresh")
	}
	if _, known := c.isAdmin(group, dm); known {
		t.Fatal("admin data kept after leaving")
	}
	if m, a, k := c.selfState(group); m || a || !k {
		t.Fatal("self after leaving")
	}
	if got := c.markLeft("new@g.us", "Named", t0); got.Name != "Named" {
		t.Fatalf("markLeft new %+v", got)
	}
}

func TestFetchOnce(t *testing.T) {
	c := newAdminCache()
	ctx := context.Background()
	release := make(chan struct{})
	var calls atomic.Int32
	fetch := func(context.Context) (*types.GroupInfo, uint64, error) {
		calls.Add(1)
		<-release
		return &types.GroupInfo{JID: jid(group)}, 7, nil
	}
	var wg sync.WaitGroup
	results := make(chan *types.GroupInfo, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gi, snap, err := c.fetchOnce(ctx, group, fetch)
			if err != nil || snap != 7 {
				t.Error(snap, err) // every caller shares the leader's snapshot
			}
			results <- gi
		}()
	}
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond) // let the others queue up behind the leader
	close(release)
	wg.Wait()
	close(results)
	for gi := range results {
		if gi == nil || gi.JID.String() != group {
			t.Fatalf("result %v", gi)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("fetches %d", n)
	}
	// A waiter gives up with its own context.
	block := make(chan struct{})
	started, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		_, _, _ = c.fetchOnce(ctx, group, func(context.Context) (*types.GroupInfo, uint64, error) {
			close(started)
			<-block
			return nil, 0, nil
		})
	}()
	<-started
	short, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := c.fetchOnce(short, group, fetch); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter ctx: %v", err)
	}
	close(block)
	<-finished
	// The leader is cancelled: a live waiter fetches again itself.
	leaderCtx, stopLeader := context.WithCancel(ctx)
	inLeader := make(chan struct{})
	go func() {
		_, _, _ = c.fetchOnce(leaderCtx, group, func(ctx context.Context) (*types.GroupInfo, uint64, error) {
			close(inLeader)
			<-ctx.Done()
			return nil, 0, ctx.Err()
		})
	}()
	<-inLeader
	done := make(chan error, 1)
	go func() {
		gi, snap, err := c.fetchOnce(ctx, group, func(context.Context) (*types.GroupInfo, uint64, error) {
			return &types.GroupInfo{JID: jid("retry@g.us")}, 9, nil
		})
		if err == nil && (gi.JID.String() != "retry@g.us" || snap != 9) {
			err = fmt.Errorf("got %v at %d", gi.JID, snap) // its own fetch's snapshot
		}
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	stopLeader()
	if err := <-done; err != nil {
		t.Fatalf("waiter after cancelled leader: %v", err)
	}
	// A panicking fetch releases its waiters (and re-panics in the leader).
	func() {
		defer func() { _ = recover() }()
		_, _, _ = c.fetchOnce(ctx, group, func(context.Context) (*types.GroupInfo, uint64, error) { panic("boom") })
	}()
	if gi, _, err := c.fetchOnce(ctx, group, fetch); err != nil || gi == nil {
		t.Fatalf("after panic %v %v", gi, err)
	}
}
