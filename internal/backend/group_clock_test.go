package backend

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestServerClockEstimate(t *testing.T) {
	c := newServerClock()
	local := time.Unix(10_000, 0)
	if c.offset(local) != 0 {
		t.Fatal("no samples: local clock")
	}
	c.observe(time.Time{}, local) // no stamp
	c.observe(local, time.Time{})
	c.observe(local.Add(25*time.Hour), local)  // broken stamp ahead
	c.observe(local.Add(-25*time.Hour), local) // broken stamp behind
	if c.offset(local) != 0 || c.n != 0 {
		t.Fatalf("unusable samples counted: %v %d", c.offset(local), c.n)
	}
	// Local clock 5 min ahead: stamps are ≤ local−5 min; backlog far below.
	c.observe(local.Add(-5*time.Minute-2*time.Second), local)
	c.observe(local.Add(-3*time.Hour), local) // a late delivery
	c.observe(local.Add(-5*time.Minute-1*time.Second), local)
	if got := c.offset(local); got != -5*time.Minute-time.Second {
		t.Fatalf("offset %v", got)
	}
	// Samples expire: past serverClockMaxAge the local clock is used again,
	// and a fresh sample alone decides.
	later := local.Add(serverClockMaxAge + time.Second)
	if got := c.offset(later); got != 0 {
		t.Fatalf("expired samples still count: %v", got)
	}
	c.observe(later.Add(-time.Minute), later)
	if got := c.offset(later); got != -time.Minute {
		t.Fatalf("fresh sample %v", got)
	}
	if got := c.offset(local.Add(-serverClockMaxAge - time.Hour)); got != 0 {
		t.Fatalf("clock went back past every sample: %v", got)
	}
	// Old samples age out of the ring.
	for range serverClockSamples {
		c.observe(later.Add(time.Minute), later)
	}
	if got := c.offset(later); got != time.Minute || c.n != serverClockSamples {
		t.Fatalf("ring offset %v n %d", got, c.n)
	}
	// Concurrent use.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 100 {
				c.observe(local.Add(time.Duration(i*j)*time.Millisecond), local)
				_ = c.offset(local)
			}
		})
	}
	wg.Wait()
}

// The offline backlog after a connect is skipped until whatsmeow reports
// the end of the offline sync, or offlineSyncMax passed.
func TestServerClockOfflineBacklog(t *testing.T) {
	c := newServerClock()
	local := time.Unix(20_000, 0)
	c.startOfflineSync(local)
	c.observe(local.Add(-2*time.Hour), local.Add(time.Second)) // backlog
	if c.n != 0 {
		t.Fatal("backlog sampled")
	}
	c.endOfflineSync()
	c.observe(local.Add(-time.Second), local.Add(2*time.Second))
	if c.n != 1 {
		t.Fatal("live message after the sync not sampled")
	}
	// No completion event: after offlineSyncMax samples count again.
	c2 := newServerClock()
	c2.startOfflineSync(local)
	c2.observe(local.Add(-time.Hour), local.Add(time.Minute))
	c2.observe(local.Add(offlineSyncMax), local.Add(offlineSyncMax+time.Second))
	if c2.n != 1 || c2.offset(local.Add(offlineSyncMax)) != -time.Second {
		t.Fatalf("sync never ended: n %d", c2.n)
	}
}

// The hook samples messages and group notifications only: receipts carry
// the sending client's clock and must never move the estimate.
func TestServerClockHook(t *testing.T) {
	b, _, _ := newGroupFake(t)
	local := time.Unix(50_000, 0)
	b.now = func() time.Time { return local }
	if got := b.serverNow(); !got.Equal(local) {
		t.Fatalf("no samples %v", got)
	}
	s := b.cur()
	// A peer with a clock an hour fast: its receipt is ignored.
	serverClockHook(b, s, &events.Receipt{MessageSource: types.MessageSource{}, Timestamp: local.Add(time.Hour)})
	if got := b.serverNow(); !got.Equal(local) {
		t.Fatalf("receipt moved the estimate: %v", got)
	}
	serverClockHook(b, s, &events.GroupInfo{Timestamp: local.Add(-9 * time.Minute)})
	serverClockHook(b, s, &events.Message{Info: types.MessageInfo{Timestamp: local.Add(-20 * time.Minute)}})
	if got := b.serverNow(); !got.Equal(local.Add(-9 * time.Minute)) {
		t.Fatalf("estimate %v", got)
	}
	// A reconnect: the backlog is skipped until the offline sync ends.
	serverClockHook(b, s, &events.Connected{})
	serverClockHook(b, s, &events.Message{Info: types.MessageInfo{Timestamp: local.Add(-time.Second)}})
	if got := b.serverNow(); !got.Equal(local.Add(-9 * time.Minute)) {
		t.Fatalf("backlog sampled %v", got)
	}
	serverClockHook(b, s, &events.OfflineSyncCompleted{})
	serverClockHook(b, s, &events.Message{Info: types.MessageInfo{Timestamp: local.Add(-time.Second)}})
	if got := b.serverNow(); !got.Equal(local.Add(-time.Second)) {
		t.Fatalf("live sample after the sync %v", got)
	}
	serverClockHook(b, s, &events.PushName{}) // other events: nothing
}

// M5 integration: with the computer's clock 10 minutes ahead, a group
// fetch or our own change no longer outranks a later real change from the
// phone (with the local clock their setting times were 10 minutes in the
// future, so the phone's next change was ignored).
func TestGroupTimerClockSkew(t *testing.T) {
	b, g, _ := newGroupFake(t)
	server := time.Unix(1_000_000, 0) // the server's "now", advanced by the test
	const skew = 10 * time.Minute
	b.now = func() time.Time { return server.Add(skew) }
	// The session saw server-stamped traffic (a message delivered 1 s late).
	b.handleEvent(msgEvent(dm, dm, "clk", false, server.Add(-time.Second), text("hi")))
	g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: j, GroupEphemeral: types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 86400}}, nil
	}
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if secs, since := timerOf(t, b, group); secs != 86400 || since > server.Unix() {
		t.Fatalf("fetched timer %d since %d (server now %d)", secs, since, server.Unix())
	}
	// The phone turns it off 2 minutes later.
	server = server.Add(2 * time.Minute)
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: server, Ephemeral: &types.GroupEphemeral{IsEphemeral: false}})
	if secs, _ := timerOf(t, b, group); secs != 0 {
		t.Fatalf("later phone change ignored under clock skew: %d", secs)
	}
	// We set 7 days 3 minutes later; the phone sets 90 days a minute after.
	server = server.Add(3 * time.Minute)
	if err := b.SetDisappearingTimer(context.Background(), group, 7*day); err != nil {
		t.Fatal(err)
	}
	if secs, since := timerOf(t, b, group); secs != uint32(7*day/time.Second) || since > server.Unix() {
		t.Fatalf("own change %d since %d (server now %d)", secs, since, server.Unix())
	}
	// A delayed notification older than our change is still ignored...
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: server.Add(-time.Minute),
		Ephemeral: &types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 86400}})
	if secs, _ := timerOf(t, b, group); secs != uint32(7*day/time.Second) {
		t.Fatalf("older notification overwrote our change: %d", secs)
	}
	// ...and the phone's later change applies.
	server = server.Add(time.Minute)
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: server,
		Ephemeral: &types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 7776000}})
	if secs, _ := timerOf(t, b, group); secs != 7776000 {
		t.Fatalf("later phone change after our own ignored: %d", secs)
	}
}
