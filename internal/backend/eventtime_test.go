package backend

import (
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/lugvitc/whats4linux/internal/model"
)

// An event, an event invite and a scheduled call become text rows, and
// their start time is part of that text: the store keeps no other copy of
// it. So the line keeps the one form every stored row has, "Mon, Jan 2 ·
// 3:04 PM": written any other way, rows saved before and after would read
// differently, and no setting of the app could change the ones already
// saved.
func TestEventTimeStoredForm(t *testing.T) {
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 8, 5, 15, 53, 0, 0, time.Local), "Wed, Aug 5 · 3:53 PM"},
		{time.Date(2026, 8, 5, 0, 0, 0, 0, time.Local), "Wed, Aug 5 · 12:00 AM"},
		{time.Date(2026, 8, 5, 12, 0, 0, 0, time.Local), "Wed, Aug 5 · 12:00 PM"},
		{time.Date(2027, 1, 1, 9, 5, 0, 0, time.Local), "Fri, Jan 1 · 9:05 AM"},
		{time.Date(2025, 12, 31, 23, 59, 0, 0, time.Local), "Wed, Dec 31 · 11:59 PM"},
	} {
		if got := eventTime(c.at); got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
	}
	// A time given in another zone is stored in local time.
	utc := time.Date(2026, 8, 5, 15, 53, 0, 0, time.UTC)
	if got, want := eventTime(utc), eventTime(utc.Local()); got != want {
		t.Errorf("zone: %q, want %q", got, want)
	}

	// The three messages that carry such a line store exactly it.
	at := time.Date(2026, 8, 5, 15, 53, 0, 0, time.Local)
	line := "Wed, Aug 5 · 3:53 PM"
	in := info(dm, dm, false)
	for name, msg := range map[string]*waE2E.Message{
		"event": {EventMessage: &waE2E.EventMessage{Name: proto.String("Hack night"), StartTime: proto.Int64(at.Unix())}},
		"event invite": {EventInviteMessage: &waE2E.EventInviteMessage{
			EventTitle: proto.String("Hack night"), StartTime: proto.Int64(at.Unix())}},
		"scheduled call": {ScheduledCallCreationMessage: &waE2E.ScheduledCallCreationMessage{
			Title: proto.String("Standup"), ScheduledTimestampMS: proto.Int64(at.UnixMilli())}},
	} {
		got := convert(in, msg, testCanon)
		wantKind := model.KindText
		if name == "event" {
			wantKind = model.KindEvent
		}
		if got.op != opSave || got.msg.Kind != wantKind {
			t.Fatalf("%s: op %d kind %d, want kind %d", name, got.op, got.msg.Kind, wantKind)
		}
		if name == "event" {
			if got.msg.Text != "Hack night" || got.event == nil || got.event.StartAt.Unix() != at.Unix() {
				t.Errorf("%s: text=%q event=%+v, want title %q and start %v", name, got.msg.Text, got.event, "Hack night", at)
			}
			continue
		}
		lines := strings.Split(got.msg.Text, "\n")
		if len(lines) != 2 || lines[1] != line {
			t.Errorf("%s: stored text %q, want its second line to be %q", name, got.msg.Text, line)
		}
	}
}
