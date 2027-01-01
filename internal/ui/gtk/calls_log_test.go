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

func TestCallsGroupingVideo(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 10, 0, 0, time.Local)
	rec := func(id string, video bool, delta time.Duration) model.CallRecord {
		return model.CallRecord{ID: id, PeerJID: "12345@s.whatsapp.net", State: "ended",
			Direction: model.CallOutgoing, Video: video, StartedAt: now.Add(delta), EndedAt: now.Add(delta + time.Minute)}
	}
	calls := recentCalls([]model.CallRecord{
		rec("v1", true, 0),
		rec("v2", true, -time.Minute),
		rec("a1", false, -2*time.Minute),
	})
	if len(calls) != 2 || !calls[0].video || calls[1].video || len(calls[0].ids) != 2 || calls[0].status != "Outgoing" {
		t.Fatalf("video grouping %+v", calls)
	}
}

// A call whose media died is listed as the call it was, not as missed, and
// joins its neighbours like one that was hung up.
func TestCallsMediaLost(t *testing.T) {
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.Local)
	rec := func(id, dir, reason string, delta time.Duration) model.CallRecord {
		return model.CallRecord{ID: id, PeerJID: "12345@s.whatsapp.net", State: model.CallStateEnded, Reason: reason,
			Direction: dir, StartedAt: now.Add(delta), EndedAt: now.Add(delta + time.Minute)}
	}
	calls := recentCalls([]model.CallRecord{
		rec("1", model.CallOutgoing, "media_lost", 0),
		rec("2", model.CallOutgoing, "hangup", -time.Minute),
		rec("3", model.CallIncoming, "media_lost", -time.Hour),
	})
	if len(calls) != 2 || calls[0].status != "Outgoing" || len(calls[0].ids) != 2 || calls[1].status != "Incoming" {
		t.Fatalf("recent calls %+v", calls)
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

// A call that the user took or declined on the phone is an ordinary one. Older
// versions wrote it down as missed.
func TestCallsTakenElsewhere(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct{ state, reason, want string }{
		{"ended", "accepted_elsewhere", "Incoming"},
		{"ended", "rejected_elsewhere", "Incoming"},
		{"ended", "elsewhere", "Incoming"},
		{"missed", "accepted_elsewhere", "Incoming"},
		{"missed", "rejected_elsewhere", "Incoming"},
		{"missed", "", "Missed"},
		{"missed", "timeout", "Missed"},
		{"ended", "rejected", "Incoming"}, // here
		{"missed", "rejected", "Incoming"},
	} {
		got := recentCalls([]model.CallRecord{{ID: "1", PeerJID: "12345@s.whatsapp.net", Direction: model.CallIncoming,
			State: tc.state, Reason: tc.reason, StartedAt: now, EndedAt: now.Add(time.Minute)}})
		if len(got) != 1 || got[0].status != tc.want {
			t.Errorf("%s, %s: %+v", tc.state, tc.reason, got)
		}
	}
}
