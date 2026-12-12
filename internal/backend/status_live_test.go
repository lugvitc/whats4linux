package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// liveStatusEvent is a status update shaped as whatsmeow delivers it from
// the socket: status@broadcast is a broadcast chat (IsGroup), the poster
// arrives as a LID with its phone number in SenderAlt, addressing mode lid,
// and the content carries the sender-key distribution and message secret
// next to the status itself.
func liveStatusEvent(id string, at time.Time, m *waE2E.Message) *events.Message {
	m.SenderKeyDistributionMessage = &waE2E.SenderKeyDistributionMessage{
		GroupID: proto.String(types.StatusBroadcastJID.String()), AxolotlSenderKeyDistributionMessage: []byte{1, 2, 3},
	}
	m.MessageContextInfo = &waE2E.MessageContextInfo{MessageSecret: []byte("0123456789abcdef0123456789abcdef")}
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:           types.StatusBroadcastJID,
				Sender:         types.JID{User: "111", Device: 12, Server: types.HiddenUserServer},
				SenderAlt:      types.JID{User: "999", Server: types.DefaultUserServer},
				IsGroup:        true,
				AddressingMode: types.AddressingModeLID,
			},
			ID: id, Type: "text", PushName: "Nine", Timestamp: at,
		},
		Message:    m,
		RawMessage: m,
	}
}

// TestLiveStatusThroughRegisteredHandler drives live status updates through
// the handler the backend registers on its client (the path whatsmeow
// calls) and checks they are stored in status@broadcast under the poster's
// canonical JID, announced with EventStatusUpdate, listed by StatusUpdates
// and answered with no receipt.
func TestLiveStatusThroughRegisteredHandler(t *testing.T) {
	b, fk := newPairedFake(t)
	now := t0.Add(time.Hour)
	b.now = func() time.Time { return now }
	if fk.handlerCount() != 1 {
		t.Fatalf("handlers %d", fk.handlerCount())
	}
	text := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("good morning ☀️"), BackgroundArgb: proto.Uint32(0xff7acba5),
		Font: waE2E.ExtendedTextMessage_SYSTEM.Enum(),
	}}
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption: proto.String("view"), Mimetype: proto.String("image/jpeg"),
		URL: proto.String("https://mmg.whatsapp.net/x"), DirectPath: proto.String("/v/x"),
		MediaKey: make([]byte, 32), FileSHA256: make([]byte, 32), FileEncSHA256: make([]byte, 32),
		FileLength: proto.Uint64(1234), Width: proto.Uint32(720), Height: proto.Uint32(1280),
	}}
	fk.emit(liveStatusEvent("3EB0STATUS1", t0, text))
	fk.emit(liveStatusEvent("3EB0STATUS2", t0.Add(time.Minute), img))

	for _, id := range []string{"3EB0STATUS1", "3EB0STATUS2"} {
		m, err := b.st().Message(model.StatusBroadcastJID, id)
		if err != nil {
			t.Fatalf("status %s not stored: %v", id, err)
		}
		if m.SenderID != "999@s.whatsapp.net" || m.FromMe {
			t.Fatalf("status %s stored as %+v", id, m)
		}
	}
	evs := statusEvents(b)
	if len(evs) != 2 || evs[0].Message.ID != "3EB0STATUS1" || evs[0].Message.Text != "good morning ☀️" ||
		evs[1].Message.ID != "3EB0STATUS2" || evs[1].Message.Kind != model.KindImage {
		t.Fatalf("events %+v", evs)
	}
	gs, err := b.StatusUpdates(context.Background())
	if err != nil || len(gs) != 1 || gs[0].SenderID != "999@s.whatsapp.net" || len(gs[0].Updates) != 2 {
		t.Fatalf("StatusUpdates %+v %v", gs, err)
	}
	if got := fk.sentReceipts(); len(got) != 0 {
		t.Fatalf("receipts sent for live statuses: %+v", got)
	}
	// The status@broadcast chat never joins the chat list.
	chats, err := b.ListChats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if c.ID == model.StatusBroadcastJID {
			t.Fatalf("status chat listed: %+v", c)
		}
	}
	// The raw addressing is kept for the seen receipt.
	if s, err := b.st().StatusSender("3EB0STATUS1"); err != nil || s != "111@lid" {
		t.Fatalf("status sender %q %v", s, err)
	}
}
