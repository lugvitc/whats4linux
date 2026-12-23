package gtkui

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
	"testing"
	"time"
)

func TestCallsGrouping(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 10, 0, 0, time.Local)
	record := func(id, dir, state string, delta time.Duration) model.CallRecord {
		return model.CallRecord{ID: id, PeerJID: "12345@s.whatsapp.net", State: state, Direction: dir, StartedAt: now.Add(delta), EndedAt: now.Add(delta + time.Minute)}
	}
	calls := recentCalls([]model.CallRecord{
		{ID: "active"},
		record("1", "outgoing", "ended", 0),
		record("2", "outgoing", "ended", -time.Minute),
		record("3", "outgoing", "ended", -time.Hour),
		record("4", "incoming", "missed", -2*time.Hour),
		record("5", "incoming", "ended", -3*time.Hour),
	})
	if len(calls) != 4 || len(calls[0].ids) != 2 || calls[1].status != "Outgoing" || calls[2].status != "Missed" || calls[3].status != "Incoming" {
		t.Fatalf("recent calls %+v", calls)
	}
	if callStamp(calls[0].at, now) != view.Clock(now) || callStamp(calls[1].at, now) != "Yesterday" {
		t.Fatal("incorrect dates around midnight")
	}
}

func TestCallsDialJID(t *testing.T) {
	if got := dialJID("+1 (202) 555-0123"); got != "12025550123@s.whatsapp.net" {
		t.Fatal(got)
	}
	for _, raw := range []string{"0", "012345678", "+", "1234", "1+23456", "123456@s.whatsapp.net", "12345x", "1234567890123456"} {
		if got := dialJID(raw); got != "" {
			t.Fatalf("accepted %q", raw)
		}
	}
}
