package backend

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// I1: a history edit whose target is older than our history is stored as
// the message itself (under the target ID, edited), bare or wrapped.
func TestHistoryEditOfUnstoredTargetIsStored(t *testing.T) {
	b, _ := newTestBackend(t)
	bare := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("gone1"), EditedMessage: text("bare *edit*")}}
	wrapped := &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key: mkey("gone2"), EditedMessage: text("wrapped edit")}}}}
	// Two edits of one unstored message: the newer text wins.
	first := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("gone3"), EditedMessage: text("first")}}
	second := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("gone3"), EditedMessage: text("second")}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("e1", dm, false, t0.Unix(), bare),
			webMsg("e2", dm, false, t0.Unix()+1, wrapped),
			webMsg("e4", dm, false, t0.Unix()+4, second),
			webMsg("e3", dm, false, t0.Unix()+3, first),
		}}},
	}})
	if m := mustMsg(t, b, dm, "gone1"); m.Text != "bare edit" || !m.Edited || len(m.Entities) != 1 || m.Deleted {
		t.Fatalf("bare edit-only entry: %+v", m)
	}
	if m := mustMsg(t, b, dm, "gone2"); m.Text != "wrapped edit" || !m.Edited {
		t.Fatalf("wrapped edit-only entry: %+v", m)
	}
	if m := mustMsg(t, b, dm, "gone3"); m.Text != "second" || !m.Edited {
		t.Fatalf("second edit lost: %+v", m)
	}
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		if ok, _ := b.store.HasMessage(dm, id); ok {
			t.Fatalf("edit envelope %s stored as a row", id)
		}
	}
	evs := drain(b)
	if len(ofType(evs, model.EventChatListRefresh)) != 1 || len(ofType(evs, model.EventNewMessage)) != 0 {
		t.Fatalf("events %+v", evs)
	}
	if c := mustChat(t, b, dm); c.Unread != 0 {
		t.Fatalf("history edit counted unread: %d", c.Unread)
	}
}
