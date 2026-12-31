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
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func testInvite(start time.Time) *waE2E.Message {
	return &waE2E.Message{EventInviteMessage: &waE2E.EventInviteMessage{
		EventID: proto.String("phone-event"), EventTitle: proto.String("Dinner"),
		StartTime: proto.Int64(start.Unix()), EndTime: proto.Int64(start.Add(2 * time.Hour).Unix()),
		Caption: proto.String("Bring snacks"), LocationName: proto.String("Hall"), JPEGThumbnail: []byte("preview"),
		LastUpdatedTSUsec: proto.Int64(5), Status: waE2E.EventInviteMessage_ACTIVE.Enum(),
	}}
}

func TestIncomingInvite(t *testing.T) {
	for _, chat := range []string{dm, "12345@g.us"} {
		t.Run(chat, func(t *testing.T) {
			b, _ := newPairedFake(t)
			start := time.Now().Add(time.Hour).Truncate(time.Second)
			v := &events.Message{Info: info(chat, dm, false), Message: testInvite(start)}
			b.handleMessage(v)
			msgs, err := b.FetchMessages(t.Context(), chat, 10, nil)
			if err != nil || len(msgs) != 1 || msgs[0].Kind != model.KindEvent || msgs[0].Text != "Dinner" || msgs[0].Event == nil {
				t.Fatalf("incoming card %+v: %v", msgs, err)
			}
			ev := msgs[0].Event
			if !ev.Invite || ev.Legacy || ev.InviteID != "phone-event" || ev.Going != 0 || ev.Location != "Hall" || ev.Description != "Bring snacks" ||
				!ev.StartAt.Equal(start) || !ev.EndAt.Equal(start.Add(2*time.Hour)) {
				t.Fatalf("lost invite data %+v", ev)
			}
			if data, err := os.ReadFile(ev.CoverPath); err != nil || string(data) != "preview" {
				t.Fatalf("cover %q: %v", data, err)
			}
			if _, err = b.RespondToEvent(t.Context(), chat, ev.ID, model.EventRSVPGoing); !errors.Is(err, model.ErrNotAllowed) {
				t.Fatalf("phone-only response: %v", err)
			}
			if _, err = b.EventGuests(t.Context(), chat, ev.ID); !errors.Is(err, model.ErrNotAllowed) {
				t.Fatalf("phone-only guest list: %v", err)
			}
			all, err := b.ListEvents(t.Context())
			if err != nil || len(all) != 1 || !all[0].Invite {
				t.Fatalf("events %+v: %v", all, err)
			}
			// A later cancellation wins over a replay of the original.
			cancel := testInvite(start)
			cancel.EventInviteMessage.Status = waE2E.EventInviteMessage_CANCELED.Enum()
			b.handleMessage(&events.Message{Info: v.Info, Message: cancel})
			b.handleMessage(v)
			if got, err := b.st().Event(chat, ev.ID); err != nil || !got.Canceled {
				t.Fatalf("cancel lost: %+v %v", got, err)
			}
		})
	}
}

func TestLegacyInviteRecovery(t *testing.T) {
	b, fk := newPairedFake(t)
	const chat = "12345@g.us"
	at := time.Date(2026, 12, 28, 21, 41, 0, 0, time.Local)
	start := at.Add(19 * time.Minute)
	for i, txt := range []string{"📅 Notes\nMore text", "📅 Dinner\nMon, Dec 28 · 10:00 PM", "📅 Dinner\nMon, Dec 28 · 10:00 PM", "next"} {
		m := base(chat, dm, false)
		m.At, m.ID, m.Text = at.Add(time.Duration(i)*time.Second), []string{"plain", "one", "two", "anchor"}[i], txt
		if err := b.st().SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	fk.setConnected(false)
	read := func() []model.Message {
		m, err := b.FetchMessages(t.Context(), chat, 30, nil)
		if err != nil || len(m) != 4 {
			t.Fatalf("messages %+v %v", m, err)
		}
		return m
	}
	msgs := read()
	if msgs[0].Kind != model.KindText || msgs[1].Kind != model.KindEvent || msgs[1].Event == nil || !msgs[1].Event.Legacy || !msgs[1].Event.StartAt.Equal(start) || msgs[2].Text != "Dinner" {
		t.Fatalf("offline cards %+v", msgs)
	}
	if got := mustMsg(t, b, chat, "one"); got.Kind != model.KindText {
		t.Fatal("rewrote original text without a payload")
	}
	if all, err := b.ListEvents(t.Context()); err != nil || len(all) != 2 {
		t.Fatalf("legacy list %+v %v", all, err)
	}
	reqs := make(chan *waE2E.Message, 2)
	fk.sendPeer = func(_ context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
		reqs <- msg
		return whatsmeow.SendResponse{}, nil
	}
	fk.setConnected(true)
	read()
	read()
	select {
	case msg := <-reqs:
		req := msg.GetProtocolMessage().GetPeerDataOperationRequestMessage().GetHistorySyncOnDemandRequest()
		if req.GetOldestMsgID() != "anchor" || req.GetOnDemandMsgCount() != 6 {
			t.Fatalf("unexpected history request %v", req)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no recovery request")
	}
	one := webMsgFrom("one", chat, dm, at.Unix()+1, testInvite(start))
	one.Message.EventInviteAdditionalMetadata = &waWeb.EventInviteAdditionalMetadata{SelfRsvpStatus: waWeb.EventInviteAdditionalMetadata_MAYBE.Enum(), SelfInviteeLastUpdatedTSUsec: proto.Int64(7)}
	two := webMsgFrom("two", chat, dm, at.Unix()+2, testInvite(start))
	two.Message.EventInviteAdditionalMetadata = &waWeb.EventInviteAdditionalMetadata{SelfAccessStatus: waWeb.EventInviteAdditionalMetadata_REMOVED_FROM_INVITE_LIST.Enum()}
	fk.emit(onDemand(chat, one, two))
	msgs = read()
	first, second := msgs[1].Event, msgs[2].Event
	if first == nil || first.Legacy || !first.Invite || first.SelfRSVP != model.EventRSVPMaybe || first.CoverPath == "" || first.EndAt.IsZero() ||
		second == nil || !second.Unavailable || second.CoverPath != "" {
		t.Fatalf("restored history %+v %+v", first, second)
	}
	if len(reqs) != 0 {
		t.Fatal("repeated recovery")
	}
	fk.emit(onDemand(chat, webMsgFrom("one", chat, dm, at.Unix()+1, testInvite(start))))
	if got := read()[1].Event; got.SelfRSVP != model.EventRSVPMaybe {
		t.Fatalf("history reset response %+v", got)
	}
}

func TestInviteStatusAndReplays(t *testing.T) {
	b, _ := newPairedFake(t)
	in := info("12345@g.us", dm, false)
	at := time.Now().Add(time.Hour)
	handle := func(v *waE2E.Message) {
		b.handleMessage(&events.Message{Info: in, Message: v})
	}
	original := testInvite(at)
	handle(original)
	edited := testInvite(at)
	edited.EventInviteMessage.EventTitle = proto.String("Lunch")
	edited.EventInviteMessage.LastUpdatedTSUsec = proto.Int64(7)
	handle(edited)
	handle(original)
	bogus := testInvite(at)
	bogus.EventInviteMessage.LastUpdatedTSUsec = proto.Int64(10)
	other := info("12345@g.us", "333@s.whatsapp.net", false)
	b.handleMessage(&events.Message{Info: other, Message: bogus})
	ev, err := b.st().Event(in.Chat.String(), in.ID)
	if err != nil || ev.Title != "Lunch" || ev.InviteUpdatedUS != 7 {
		t.Fatalf("stale or unrelated snapshot overwrote event: %+v %v", ev, err)
	}
	for _, status := range []waE2E.EventInviteMessage_EventStatus{waE2E.EventInviteMessage_LEFT_EVENT, waE2E.EventInviteMessage_SUSPENDED, waE2E.EventInviteMessage_REMOVED_FROM_INVITE_LIST, waE2E.EventInviteMessage_DELETED} {
		v := calendarInvite(model.Message{}, &waE2E.EventInviteMessage{Status: status.Enum()})
		if !v.Unavailable || !v.PrimaryOnly() || v.Title == "" || !v.StartAt.IsZero() {
			t.Fatalf("bad %v card %+v", status, v)
		}
	}
}

func TestEventHistoryCancelBeforeParent(t *testing.T) {
	b, fk := newPairedFake(t)
	const group = "12345@g.us"
	at := time.Now().Unix()
	fk.decryptSecret = func(context.Context, *events.Message) (*waE2E.Message, error) {
		return &waE2E.Message{EventMessage: &waE2E.EventMessage{IsCanceled: proto.Bool(true)}}, nil
	}
	parent := webMsgFrom("event", group, dm, at, newEventMessage(model.NewEvent{Title: "Lunch", StartAt: time.Now().Add(time.Hour)}))
	edit := webMsgFrom("edit", group, dm, at+1, &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
		SecretEncType: waE2E.SecretEncryptedMessage_EVENT_EDIT.Enum(),
		EncIV:         make([]byte, 12), TargetMessageKey: parent.Message.Key,
	}})
	fk.emit(onDemand(group, edit, parent))
	m, err := b.FetchMessages(t.Context(), group, 10, nil)
	if err != nil || len(m) != 1 || m[0].Event == nil || !m[0].Event.Canceled || m[0].Text != "Lunch" {
		t.Fatalf("cancelled event %+v %v", m, err)
	}
}

func TestLegacyInviteAtPageBoundary(t *testing.T) {
	b, fk := newPairedFake(t)
	first := base(dm, dm, false)
	first.At = time.Date(2026, 12, 28, 21, 0, 0, 0, time.Local)
	first.Text = "📅 Walk\nMon, Dec 28 · 10:00 PM"
	anchor := first
	anchor.ID, anchor.Text, anchor.At = "next", "after", first.At.Add(time.Minute)
	for _, m := range []model.Message{first, anchor} {
		if err := b.st().SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	reqs := make(chan string, 1)
	fk.sendPeer = func(_ context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
		reqs <- msg.GetProtocolMessage().GetPeerDataOperationRequestMessage().GetHistorySyncOnDemandRequest().GetOldestMsgID()
		fk.emit(onDemand(dm))
		return whatsmeow.SendResponse{}, nil
	}
	cur := model.CursorOf(anchor)
	got, err := b.FetchMessages(t.Context(), dm, 1, &cur)
	if err != nil || len(got) != 1 || got[0].Event == nil {
		t.Fatalf("older page: %+v %v", got, err)
	}
	select {
	case id := <-reqs:
		if id != anchor.ID {
			t.Fatalf("wrong anchor %q", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no recovery at page boundary")
	}
}

func TestCalendarProtocolEdits(t *testing.T) {
	b, _ := newPairedFake(t)
	in := info(dm, dm, false)
	start := time.Now().Add(time.Hour)
	b.handleMessage(&events.Message{Info: in, Message: newEventMessage(model.NewEvent{Title: "Lunch", StartAt: start})})
	edit := &waE2E.ProtocolMessage{
		Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key:           &waCommon.MessageKey{ID: proto.String(in.ID)},
		EditedMessage: newEventMessage(model.NewEvent{Title: "Dinner", StartAt: start.Add(time.Hour)}),
	}
	in.ID = "edit"
	b.handleMessage(&events.Message{Info: in, Message: &waE2E.Message{ProtocolMessage: edit}})
	ms, err := b.FetchMessages(t.Context(), dm, 5, nil)
	if err != nil || len(ms) != 1 || ms[0].Event == nil || ms[0].Text != "Dinner" || ms[0].Event.Title != "Dinner" {
		t.Fatalf("protocol edit: %+v %v", ms, err)
	}
}
