package backend

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestConvertEventMessage(t *testing.T) {
	start := time.Date(2026, 12, 19, 18, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 19, 19, 30, 0, 0, time.UTC)
	raw := &waE2E.Message{
		EventMessage: &waE2E.EventMessage{
			Name:           proto.String("NCTM meeting#471"),
			Description:    proto.String("Monthly club meeting"),
			JoinLink:       proto.String("https://example.com/meet"),
			StartTime:      proto.Int64(start.Unix()),
			EndTime:        proto.Int64(end.Unix()),
			IsScheduleCall: proto.Bool(true),
			IsCanceled:     proto.Bool(false),
			Location:       &waE2E.LocationMessage{Name: proto.String("Main Hall")},
		},
	}
	info := types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:   types.NewJID("12345", types.GroupServer),
			Sender: types.NewJID("919999999999", types.DefaultUserServer),
		},
		ID:        "EV1",
		PushName:  "Alice",
		Timestamp: start,
	}

	c := convert(info, raw, nil)
	if c.op != opSave || c.event == nil {
		t.Fatalf("expected opSave with event, got op=%v event=%v", c.op, c.event)
	}
	ev := c.event
	if ev.ID != "EV1" || ev.Title != "NCTM meeting#471" || ev.HostName != "Alice" ||
		ev.Location != "Main Hall" || ev.JoinLink != "https://example.com/meet" ||
		!ev.IsCall || ev.Canceled || !ev.StartAt.Equal(start) || !ev.EndAt.Equal(end) {
		t.Fatalf("unexpected converted event: %+v", ev)
	}
}
