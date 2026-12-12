package backend

import (
	"context"
	"testing"
	"time"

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
	if got, ok := c.details(group, t0); !ok || got.Topic != "t" {
		t.Fatal("update not fresh")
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
	b.dmTimers().set(dm, time.Hour)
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
	if b.dmTimers().get(dm) != 0 {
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
