package backend

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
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

// Exercise the actual send path and storage while keeping the transport offline.
type eventClient struct{ *fakeWA }

func (c eventClient) sealEvent(_ context.Context, chat, host types.JID, id string, kind whatsmeow.MsgSecretType, payload []byte) ([]byte, []byte, error) {
	if chat.IsEmpty() || host.IsEmpty() || id == "" || len(payload) == 0 {
		return nil, nil, model.ErrInvalid
	}
	return payload, make([]byte, 12), nil
}
func (c eventClient) openResponse(_ context.Context, _ *events.Message, r *waE2E.EncEventResponseMessage) ([]byte, error) {
	return r.GetEncPayload(), nil
}

func TestCalendarAcknowledgements(t *testing.T) {
	b, fk := newPairedFake(t)
	setClient(b, eventClient{fk})
	chat := dm
	ctx := t.Context()
	n := model.NewEvent{Title: " Dinner ", Location: "Home", StartAt: time.Now().Add(time.Hour).Truncate(time.Second), HasReminder: true, ReminderOffsetSec: 900, ExtraGuestsAllowed: true}
	failed := false
	var sent *waE2E.Message
	fk.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sent = msg
		if failed {
			return whatsmeow.SendResponse{}, errors.New("send failed")
		}
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	ev, err := b.SendEvent(ctx, chat, n)
	if err != nil || !ev.FromMe || !ev.ExtraGuestsAllowed || !ev.HasReminder || ev.Title != "Dinner" || len(sent.GetMessageContextInfo().GetMessageSecret()) != 32 {
		t.Fatalf("send: %+v %v", ev, err)
	}
	failed = true
	n.Title = "Lunch"
	if _, err = b.EditEvent(ctx, chat, ev.ID, n); err == nil || sent.GetSecretEncryptedMessage().GetTargetMessageKey().GetID() != ev.ID {
		t.Fatalf("expected failed edit, got %v", err)
	}
	if got, err := b.st().Event(chat, ev.ID); err != nil || got.Title != "Dinner" {
		t.Fatalf("failed edit applied: %+v %v", got, err)
	}
	failed = false
	got, err := b.EditEvent(ctx, chat, ev.ID, n)
	if err != nil || got.Title != "Lunch" {
		t.Fatalf("edit: %+v %v", got, err)
	}
	got, err = b.EditEvent(ctx, chat, ev.ID, model.NewEvent{Canceled: true})
	if err != nil || !got.Canceled || got.Title != "Lunch" {
		t.Fatalf("cancel: %+v %v", got, err)
	}
	if _, err = b.EditEvent(ctx, chat, ev.ID, n); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("edit cancelled: %v", err)
	}

	other := info(dm, dm, false)
	other.ID = "received"
	other.PushName = "You"
	c := convert(other, newEventMessage(n), b.canon)
	if !b.saveNew(c, false) {
		t.Fatal("save received event")
	}
	if _, err = b.EditEvent(ctx, chat, other.ID, n); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("edited another host: %v", err)
	}
	failed = true
	if _, err = b.RespondToEvent(ctx, chat, other.ID, model.EventRSVPGoing); err == nil || sent.GetEncEventResponseMessage().GetEventCreationMessageKey().GetID() != other.ID {
		t.Fatalf("expected failed response, got %v", err)
	}
	if got, err := b.st().Event(chat, other.ID); err != nil || got.SelfRSVP != model.EventRSVPNone || got.Going != 1 {
		t.Fatalf("failed response applied: %+v %v", got, err)
	}
	failed = false
	got, err = b.RespondToEvent(ctx, chat, other.ID, model.EventRSVPGoing)
	if err != nil || got.SelfRSVP != model.EventRSVPGoing || got.Going != 2 {
		t.Fatalf("going: %+v %v", got, err)
	}
	b.importEventResponses(&got, []*waWeb.EventResponse{nil, {EventResponseMessageKey: &waCommon.MessageKey{FromMe: proto.Bool(true)}, TimestampMS: proto.Int64(time.Now().Add(-time.Hour).UnixMilli()), EventResponseMessage: &waE2E.EventResponseMessage{Response: waE2E.EventResponseMessage_NOT_GOING.Enum()}}})
	guests, err := b.EventGuests(ctx, chat, other.ID)
	if err != nil || len(guests) != 2 || !guests[0].Self || guests[0].Response != model.EventRSVPGoing {
		t.Fatalf("wrong guests after stale history: %+v %v", guests, err)
	}
}

func TestCalendarHistoryResponses(t *testing.T) {
	b, _ := newPairedFake(t)
	in := info("12345@g.us", dm, false)
	c := convert(in, newEventMessage(model.NewEvent{Title: "Meet", StartAt: time.Now().Add(time.Hour)}), b.canon)
	if !b.saveNew(c, false) {
		t.Fatal("save")
	}
	guest := func(jid string, r waE2E.EventResponseMessage_EventResponseType, ms int64) *waWeb.EventResponse {
		return &waWeb.EventResponse{EventResponseMessageKey: &waCommon.MessageKey{Participant: &jid}, TimestampMS: &ms, EventResponseMessage: &waE2E.EventResponseMessage{Response: r.Enum()}}
	}
	b.importEventResponses(c.event, []*waWeb.EventResponse{guest("444@s.whatsapp.net", waE2E.EventResponseMessage_MAYBE, 2), guest("444@s.whatsapp.net", waE2E.EventResponseMessage_GOING, 1), guest("666@s.whatsapp.net", waE2E.EventResponseMessage_GOING, 3)})
	got, err := b.st().Event(c.event.ChatID, in.ID)
	if err != nil || got.Going != 2 || got.Maybe != 1 {
		t.Fatalf("synced totals %+v %v", got, err)
	}
}

func TestCalendarCover(t *testing.T) {
	b, _ := newPairedFake(t)
	in := info("12345@g.us", dm, false)
	c := convert(in, newEventMessage(model.NewEvent{Title: "Meet", StartAt: time.Now().Add(time.Hour)}), b.canon)
	if !b.saveNew(c, false) {
		t.Fatal("save")
	}
	cover := &events.Message{Info: in, Message: &waE2E.Message{
		MessageContextInfo: &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{AssociationType: waE2E.MessageAssociation_EVENT_COVER_IMAGE.Enum(), ParentMessageKey: &waCommon.MessageKey{ID: proto.String(in.ID)}}},
		EventCoverImage:    &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{JPEGThumbnail: []byte("preview")}}},
	}}
	cover.Info.ID = "cover"
	b.handleMessage(cover)
	cover.Info.Sender = types.NewJID("222", types.DefaultUserServer)
	cover.Message.EventCoverImage.Message.ImageMessage.JPEGThumbnail = []byte("wrong author")
	b.handleMessage(cover)
	m := c.msg
	m.Event = nil
	rows := []model.Message{m}
	enrichEvents(b, m.ChatID, rows)
	if rows[0].Event == nil {
		t.Fatal("event missing")
	}
	if data, err := os.ReadFile(rows[0].Event.CoverPath); err != nil || string(data) != "preview" {
		t.Fatalf("cover: %q %v", data, err)
	}
	if found, err := b.st().HasMessage(m.ChatID, cover.Info.ID); err != nil || found {
		t.Fatalf("separate cover row: %t %v", found, err)
	}
}

func TestCalendarRetry(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := t.Context()
	draft := model.NewEvent{Title: "Retry test", StartAt: time.Now().Add(time.Hour)}
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("offline")
	}
	ev, err := b.SendEvent(ctx, dm, draft)
	if err == nil || ev.ID == "" {
		t.Fatalf("missing failure row: %+v %v", ev, err)
	}
	if _, err = b.EditEvent(ctx, dm, ev.ID, draft); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("edited undelivered event: %v", err)
	}
	if list, err := b.ListEvents(ctx); err != nil || len(list) != 0 {
		t.Fatalf("undelivered event visible: %v %v", list, err)
	}
	fk.send = func(_ context.Context, _ types.JID, m *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if ex.ID != ev.ID || m.GetEventMessage().GetName() != draft.Title {
			t.Errorf("wrong retry %s", ex.ID)
		}
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	if err := b.RetryMessage(ctx, dm, ev.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := b.ListEvents(ctx); err != nil || len(list) != 1 || list[0].ID != ev.ID {
		t.Fatalf("retry: %v %v", list, err)
	}
}
