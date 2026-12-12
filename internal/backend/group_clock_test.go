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
	if c.offset() != 0 {
		t.Fatal("no samples: local clock")
	}
	local := time.Unix(10_000, 0)
	c.observe(time.Time{}, local) // no stamp
	c.observe(local, time.Time{})
	c.observe(local.Add(25*time.Hour), local)  // broken stamp ahead
	c.observe(local.Add(-25*time.Hour), local) // broken stamp behind
	if c.offset() != 0 || c.n != 0 {
		t.Fatalf("unusable samples counted: %v %d", c.offset(), c.n)
	}
	// Local clock 5 min ahead: stamps are ≤ local−5 min; backlog far below.
	c.observe(local.Add(-5*time.Minute-2*time.Second), local)
	c.observe(local.Add(-3*time.Hour), local) // offline backlog
	c.observe(local.Add(-5*time.Minute-1*time.Second), local)
	if got := c.offset(); got != -5*time.Minute-time.Second {
		t.Fatalf("offset %v", got)
	}
	// Old samples age out of the ring.
	for range serverClockSamples {
		c.observe(local.Add(time.Minute), local)
	}
	if got := c.offset(); got != time.Minute || c.n != serverClockSamples {
		t.Fatalf("ring offset %v n %d", got, c.n)
	}
	// Concurrent use.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 100 {
				c.observe(local.Add(time.Duration(i*j)*time.Millisecond), local)
				_ = c.offset()
			}
		})
	}
	wg.Wait()
}

// The hook samples messages, receipts and group notifications only.
func TestServerClockHook(t *testing.T) {
	b, _, _ := newGroupFake(t)
	local := time.Unix(50_000, 0)
	b.now = func() time.Time { return local }
	if got := b.serverNow(); !got.Equal(local) {
		t.Fatalf("no samples %v", got)
	}
	s := b.cur()
	serverClockHook(b, s, &events.Connected{})
	serverClockHook(b, s, &events.Receipt{MessageSource: types.MessageSource{}, Timestamp: local.Add(-10 * time.Minute)})
	if got := b.serverNow(); !got.Equal(local.Add(-10 * time.Minute)) {
		t.Fatalf("receipt sample %v", got)
	}
	serverClockHook(b, s, &events.GroupInfo{Timestamp: local.Add(-9 * time.Minute)})
	serverClockHook(b, s, &events.Message{Info: types.MessageInfo{Timestamp: local.Add(-20 * time.Minute)}})
	if got := b.serverNow(); !got.Equal(local.Add(-9 * time.Minute)) {
		t.Fatalf("estimate %v", got)
	}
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
	// The session saw server-stamped traffic (a receipt delivered 1 s late).
	b.handleEvent(&events.Receipt{Timestamp: server.Add(-time.Second)})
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
