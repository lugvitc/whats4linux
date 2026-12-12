package backend

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// groupFakeWA adds the waGroupClient methods to fakeWA. Each records its
// name on the embedded fakeWA (count) and calls its hook when set; without
// a hook it succeeds with a zero result.
type groupFakeWA struct {
	*fakeWA
	leave        func(ctx context.Context, jid types.JID) error
	userInfo     func(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error)
	disappearing func(ctx context.Context, chat types.JID, d time.Duration, ts time.Time) error

	gmu   sync.Mutex
	timer []string // "<chat>=<duration>" per SetDisappearingTimer call
}

var (
	_ waClient      = (*groupFakeWA)(nil)
	_ waGroupClient = (*groupFakeWA)(nil)
)

func (g *groupFakeWA) LeaveGroup(ctx context.Context, jid types.JID) error {
	g.record("LeaveGroup")
	if g.leave != nil {
		return g.leave(ctx, jid)
	}
	return nil
}

func (g *groupFakeWA) GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error) {
	g.record("GetUserInfo")
	if g.userInfo != nil {
		return g.userInfo(ctx, jids)
	}
	return map[types.JID]types.UserInfo{}, nil
}

func (g *groupFakeWA) SetDisappearingTimer(ctx context.Context, chat types.JID, d time.Duration, ts time.Time) error {
	g.record("SetDisappearingTimer")
	g.gmu.Lock()
	g.timer = append(g.timer, chat.String()+"="+d.String())
	g.gmu.Unlock()
	if g.disappearing != nil {
		return g.disappearing(ctx, chat, d, ts)
	}
	return nil
}

func (g *groupFakeWA) timers() []string {
	g.gmu.Lock()
	defer g.gmu.Unlock()
	return append([]string(nil), g.timer...)
}

// newGroupFake is a backend on a paired, connected groupFakeWA (PN 777,
// LID 778; LID 111 <-> PN 999) with a controllable clock.
func newGroupFake(t *testing.T) (*Backend, *groupFakeWA, *fakeClock) {
	t.Helper()
	b, fk := newPairedFake(t)
	g := &groupFakeWA{fakeWA: fk}
	setClient(b, g)
	clk := &fakeClock{t: t0}
	b.now = clk.now
	return b, g, clk
}

// fakeClock is a settable clock for b.now.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}
