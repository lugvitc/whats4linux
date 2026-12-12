package backend

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// unknownPayload converts to KindUnsupported (a hidden row).
func unknownPayload() *waE2E.Message {
	return &waE2E.Message{RichResponseMessage: &waE2E.AIRichResponseMessage{}}
}

func listedChat(t *testing.T, b *Backend, chat string) (model.Chat, bool) {
	t.Helper()
	cs, err := b.ListChats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.ID == chat {
			return c, true
		}
	}
	return model.Chat{}, false
}

// A live message of an unknown type is stored (and logged) but hidden: no
// EventNewMessage, no notification, no unread, not in the timeline, and the
// chat keeps showing its newest visible message.
func TestHiddenLiveMessage(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetWindowFocused(false)
	b.handleEvent(msgEvent(dm, dm, "v1", false, t0, text("visible")))
	drain(b)
	b.handleEvent(msgEvent(dm, dm, "u1", false, t0.Add(time.Minute), unknownPayload()))
	waitTasks(b)
	for _, ev := range ofType(drain(b), model.EventNewMessage) {
		if ev.Message != nil && ev.Message.ID == "u1" {
			t.Fatalf("hidden message published: %+v", ev)
		}
	}
	if ok, _ := b.st().HasMessage(dm, "u1"); !ok {
		t.Fatal("hidden message not stored")
	}
	if rec.count() != 1 { // the visible one only
		t.Fatalf("notifications %+v", rec.calls)
	}
	msgs, err := b.FetchMessages(context.Background(), dm, 50, nil)
	if err != nil || len(msgs) != 1 || msgs[0].ID != "v1" {
		t.Fatalf("timeline %+v %v", msgs, err)
	}
	c, ok := listedChat(t, b, dm)
	if !ok || c.LastMessage != "visible" || !c.LastAt.Equal(t0) || c.Unread != 1 {
		t.Fatalf("chat %+v listed=%v", c, ok)
	}
}

// A chat whose only messages are hidden is not listed (like a chat without
// messages) until a visible message arrives.
func TestHiddenOnlyChatNotListed(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "u1", false, t0, unknownPayload()))
	b.handleEvent(msgEvent(dm, dm, "u2", false, t0.Add(time.Second), unknownPayload()))
	waitTasks(b)
	if c, ok := listedChat(t, b, dm); ok {
		t.Fatalf("hidden-only chat listed: %+v", c)
	}
	if c, err := b.Chat(context.Background(), dm); err != nil || !c.LastAt.IsZero() {
		t.Fatalf("Chat = %+v %v, want the row without activity", c, err)
	}
	b.handleEvent(msgEvent(dm, dm, "v1", false, t0.Add(-time.Hour), text("older, visible")))
	if c, ok := listedChat(t, b, dm); !ok || c.LastMessage != "older, visible" {
		t.Fatalf("after a visible message: %+v listed=%v", c, ok)
	}
}

// A reply quoting a hidden row shows a missing quote built from the
// reply's own snippet (what the sender's client quoted), not the empty
// hidden row.
func TestQuoteOfHiddenIsMissing(t *testing.T) {
	b, _ := newPairedFake(t)
	saveMsg(t, b, model.Message{ID: "h", ChatID: dm, SenderID: dm, Kind: model.KindUnsupported, At: t0})
	reply := replyTo("about that", "h", "what we quoted")
	reply.ExtendedTextMessage.ContextInfo.Participant = proto.String(dm)
	drain(b)
	b.handleEvent(msgEvent(dm, dm, "r1", false, t0.Add(time.Minute), reply))
	if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 1 || evs[0].Message.Quote == nil ||
		!evs[0].Message.Quote.Missing || evs[0].Message.Quote.Text != "what we quoted" {
		t.Fatalf("live event %+v", evs)
	}
	// A legacy reply stored without a snippet.
	saveMsg(t, b, model.Message{ID: "r2", ChatID: dm, SenderID: dm, Kind: model.KindText, Text: "old reply",
		ReplyToID: "h", ReplyToSender: dm, At: t0.Add(2 * time.Minute)})
	msgs, err := b.FetchMessages(context.Background(), dm, 50, nil)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("timeline %+v %v", msgs, err)
	}
	for _, m := range msgs {
		q := m.Quote
		if q == nil || !q.Missing || q.MessageID != "h" || q.Kind == model.KindUnsupported || q.SenderID != dm {
			t.Fatalf("%s quote %+v", m.ID, q)
		}
	}
	if q := msgs[0].Quote; q.Kind != model.KindText || q.Text != "what we quoted" {
		t.Fatalf("snippet quote %+v", q)
	}
	if q := msgs[1].Quote; q.Text != "" {
		t.Fatalf("legacy quote %+v", q)
	}
}

// A pinned hidden message is left out of the pinned bar, like a revoked one.
func TestListPinnedSkipsHidden(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	seedRow(t, b, model.Message{ID: "v", ChatID: actGroup, SenderID: actPeer, At: now, Kind: model.KindText, Text: "v"})
	seedRow(t, b, model.Message{ID: "h", ChatID: actGroup, SenderID: actPeer, At: now.Add(time.Second), Kind: model.KindUnsupported})
	for _, id := range []string{"v", "h"} {
		if err := b.st().ApplyMessagePin(actGroup, id, actPeer, true, now, PinDuration); err != nil {
			t.Fatal(err)
		}
	}
	got, err := b.ListPinned(ctx, actGroup)
	if err != nil || len(got) != 1 || got[0].MessageID != "v" {
		t.Fatalf("pins %+v %v", got, err)
	}
}

// A page left short by hidden rows asks the phone for history before the
// oldest stored row (hidden included), not before the oldest visible one:
// otherwise the request would only return the hidden rows again.
func TestFetchMessagesOnDemandAnchorSkipsHidden(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(dm, dm, "u0", false, t0.Add(-time.Minute), unknownPayload()))
	b.handleEvent(msgEvent(dm, dm, "m2", false, t0, text("two")))
	b.handleEvent(msgEvent(dm, dm, "u1", false, t0.Add(time.Second), unknownPayload()))
	b.handleEvent(msgEvent(dm, dm, "m3", false, t0.Add(2*time.Second), text("three")))
	drain(b)
	var anchors []string
	fk.sendPeer = func(_ context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
		anchors = append(anchors, msg.GetProtocolMessage().GetPeerDataOperationRequestMessage().
			GetHistorySyncOnDemandRequest().GetOldestMsgID())
		fk.emit(onDemand(dm))
		return whatsmeow.SendResponse{}, nil
	}
	cur := model.CursorOf(mustMsg(t, b, dm, "m3"))
	got, err := b.FetchMessages(ctx, dm, 10, &cur)
	if err != nil || len(got) != 1 || got[0].ID != "m2" {
		t.Fatalf("page %+v %v", got, err)
	}
	// Only hidden rows before the cursor: they anchor too.
	cur = model.CursorOf(mustMsg(t, b, dm, "m2"))
	if got, err := b.FetchMessages(ctx, dm, 10, &cur); err != nil || len(got) != 0 {
		t.Fatalf("hidden-only older page %+v %v", got, err)
	}
	if len(anchors) != 2 || anchors[0] != "u0" || anchors[1] != "u0" {
		t.Fatalf("anchors %q", anchors)
	}
}

// A phone batch made only of hidden rows leaves the re-read empty although
// older visible messages exist: the request is repeated from the new oldest
// row, bounded, and stops as soon as the phone sends nothing new.
func TestFetchMessagesSkipsHiddenOnlyBatches(t *testing.T) {
	setup := func(t *testing.T, batches [][]*events.Message) (*Backend, *[]string, model.Cursor) {
		b, fk := newPairedFake(t)
		b.handleEvent(msgEvent(dm, dm, "u9", false, t0, unknownPayload()))
		b.handleEvent(msgEvent(dm, dm, "m3", false, t0.Add(time.Second), text("three")))
		drain(b)
		var anchors []string
		fk.sendPeer = func(_ context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
			anchors = append(anchors, msg.GetProtocolMessage().GetPeerDataOperationRequestMessage().
				GetHistorySyncOnDemandRequest().GetOldestMsgID())
			if n := len(anchors); n <= len(batches) {
				for _, e := range batches[n-1] {
					b.handleEvent(e)
				}
				drain(b)
			}
			fk.emit(onDemand(dm))
			return whatsmeow.SendResponse{}, nil
		}
		return b, &anchors, model.CursorOf(mustMsg(t, b, dm, "m3"))
	}
	hid := func(id string, d time.Duration) *events.Message {
		return msgEvent(dm, dm, id, false, t0.Add(-d), unknownPayload())
	}

	t.Run("visible after two hidden-only batches", func(t *testing.T) {
		b, anchors, cur := setup(t, [][]*events.Message{
			{hid("u8", time.Minute)},
			{hid("u7", 2*time.Minute)},
			{msgEvent(dm, dm, "v0", false, t0.Add(-3*time.Minute), text("old"))},
		})
		got, err := b.FetchMessages(context.Background(), dm, 10, &cur)
		if err != nil || len(got) != 1 || got[0].ID != "v0" {
			t.Fatalf("page %+v %v", got, err)
		}
		if fmt.Sprint(*anchors) != "[u9 u8 u7]" {
			t.Fatalf("anchors %q", *anchors)
		}
	})
	t.Run("bounded", func(t *testing.T) {
		b, anchors, cur := setup(t, [][]*events.Message{
			{hid("u8", time.Minute)}, {hid("u7", 2*time.Minute)},
			{hid("u6", 3*time.Minute)}, {hid("u5", 4*time.Minute)},
		})
		got, err := b.FetchMessages(context.Background(), dm, 10, &cur)
		if err != nil || len(got) != 0 {
			t.Fatalf("page %+v %v", got, err)
		}
		if len(*anchors) != maxHiddenHistoryRounds {
			t.Fatalf("%d requests: %q", len(*anchors), *anchors)
		}
	})
	t.Run("phone sends nothing: one request", func(t *testing.T) {
		b, anchors, cur := setup(t, nil)
		got, err := b.FetchMessages(context.Background(), dm, 10, &cur)
		if err != nil || len(got) != 0 || len(*anchors) != 1 {
			t.Fatalf("page %+v %v anchors %q", got, err, *anchors)
		}
	})
}
