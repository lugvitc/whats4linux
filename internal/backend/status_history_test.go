package backend

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// statusV3 is a HistorySync.StatusV3Messages entry: a WebMessageInfo of
// status@broadcast whose poster is the key's participant.
func statusV3(id, participant string, fromMe bool, at time.Time, m *waE2E.Message) *waWeb.WebMessageInfo {
	return &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{ID: proto.String(id), RemoteJID: proto.String(statusChatJID),
			FromMe: proto.Bool(fromMe), Participant: proto.String(participant)},
		Message:          m,
		MessageTimestamp: proto.Uint64(uint64(at.Unix())),
		Status:           waWeb.WebMessageInfo_DELIVERY_ACK.Enum(),
	}
}

func statusIDs(gs []model.StatusGroup) []string {
	var out []string
	for _, g := range gs {
		for _, u := range g.Updates {
			out = append(out, g.SenderID+"/"+u.ID)
		}
	}
	return out
}

// The pairing history sync carries the contacts' current status updates in
// StatusV3Messages (not as a conversation): they are imported through the
// same conversion and store path as live ones — inside the 24-hour window,
// with their raw addressing recorded for the seen receipt — announced once
// with EventStatusUpdate, and never answered with a receipt.
func TestHistoryStatusV3Import(t *testing.T) {
	b, fk := newPairedFake(t)
	now := t0.Add(time.Hour)
	b.now = func() time.Time { return now }
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("pic"), Mimetype: proto.String("image/jpeg"),
		DirectPath: proto.String("/v/x"), MediaKey: make([]byte, 32), FileSHA256: make([]byte, 32), FileEncSHA256: make([]byte, 32)}}
	hs := &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(),
		StatusV3Messages: []*waWeb.WebMessageInfo{
			statusV3("h2", dm, false, t0.Add(-30*time.Minute), img),
			statusV3("h1", "111:5@lid", false, t0, text("from history")),
			statusV3("old", dm, false, now.Add(-statusWindow), text("expired")),
			statusV3("own", "777@s.whatsapp.net", true, t0, text("mine")),
			statusV3("empty", dm, false, t0, &waE2E.Message{}),
			statusV3("rv", dm, false, t0.Add(time.Minute), revokeOf("h2gone")),
			{Key: &waCommon.MessageKey{ID: proto.String("noparticipant"), RemoteJID: proto.String(statusChatJID)},
				Message: text("x"), MessageTimestamp: proto.Uint64(uint64(t0.Unix()))},
			nil,
			{Key: nil},
		},
	}
	fk.emit(&events.HistorySync{Data: hs})

	gs, err := b.StatusUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := statusIDs(gs); !slices.Equal(got, []string{"999@s.whatsapp.net/h1", dm + "/h2"}) {
		t.Fatalf("status updates %v", got)
	}
	m, err := b.st().Message(statusChatJID, "h1")
	if err != nil || m.Text != "from history" || m.Status != model.StatusSent {
		t.Fatalf("h1 %+v %v", m, err)
	}
	if _, err := b.st().Message(statusChatJID, "old"); err == nil {
		t.Fatal("status outside the window imported")
	}
	evs := statusEvents(b)
	var ann []string
	for _, e := range evs {
		ann = append(ann, e.Message.ID)
	}
	if !slices.Equal(ann, []string{"h2", "h1"}) { // oldest first
		t.Fatalf("announced %v", ann)
	}
	if s, err := b.st().StatusSender("h1"); err != nil || s != "111@lid" {
		t.Fatalf("h1 addressing %q %v", s, err)
	}
	if s, err := b.st().StatusSender("h2"); err != nil || s != dm {
		t.Fatalf("h2 addressing %q %v", s, err)
	}
	if got := fk.sentReceipts(); len(got) != 0 {
		t.Fatalf("receipts on import: %+v", got)
	}
	if n := fk.count("SendMessage") + fk.count("SendPeerMessage"); n != 0 {
		t.Fatalf("%d sends on import", n)
	}
	// The same batch again (whatsmeow redelivers chunks): nothing new.
	fk.emit(&events.HistorySync{Data: hs})
	if evs := statusEvents(b); len(evs) != 0 {
		t.Fatalf("re-announced %+v", evs)
	}
	// A history sync without statuses or without a client stores none.
	if n := b.importStatusV3(nil); n != 0 {
		t.Fatalf("nil import %d", n)
	}
}

// Statuses of senders the loaded blocklist names (in either addressing)
// are not imported; with the blocklist not loaded yet they are imported and
// StatusUpdates filters them once it is.
func TestHistoryStatusV3Blocked(t *testing.T) {
	b, _ := newBlockFake(t, blockList("h1", blkLID, blkPN))
	now := t0.Add(time.Hour)
	b.now = func() time.Time { return now }
	loadBlocks(t, b)
	drain(b)
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{StatusV3Messages: []*waWeb.WebMessageInfo{
		statusV3("b1", blkLID, false, t0, text("blocked lid")),
		statusV3("b2", blkPN, false, t0, text("blocked pn")),
		statusV3("ok", dm, false, t0, text("fine")),
	}}})
	for _, id := range []string{"b1", "b2"} {
		if _, err := b.st().Message(statusChatJID, id); err == nil {
			t.Fatalf("blocked status %s imported", id)
		}
	}
	if evs := statusEvents(b); len(evs) != 1 || evs[0].Message.ID != "ok" {
		t.Fatalf("events %+v", evs)
	}
}

// Without a client (or before pairing) nothing is parsed or stored.
func TestHistoryStatusV3NoClient(t *testing.T) {
	b, _ := newTestBackend(t)
	b.now = func() time.Time { return t0 }
	old := b.client()
	setClient(b, nil)
	defer setClient(b, old)
	if n := b.importStatusV3([]*waWeb.WebMessageInfo{statusV3("x", dm, false, t0, text("x"))}); n != 0 {
		t.Fatalf("imported %d without a client", n)
	}
}

func TestHistoryStatusAlreadyViewed(t *testing.T) {
	b, _ := newPairedFake(t)
	b.now = func() time.Time { return t0.Add(time.Hour) }
	m := statusV3("seen", dm, false, t0, text("linked"))
	b.importStatusV3([]*waWeb.WebMessageInfo{m})
	m.StatusAlreadyViewed = proto.Bool(true)
	b.importStatusV3([]*waWeb.WebMessageInfo{m, statusV3("new", dm, false, t0.Add(time.Minute), text("fresh"))})
	gs, err := b.StatusUpdates(context.Background())
	if err != nil || len(gs) != 1 || !slices.Equal(gs[0].Viewed, []string{"seen"}) {
		t.Fatalf("synced views %v, err %v", gs, err)
	}
}

func TestHistoryStatusStylesAndHiding(t *testing.T) {
	b, _ := newPairedFake(t)
	b.now = func() time.Time { return t0.Add(time.Hour) }
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("styled"), BackgroundArgb: proto.Uint32(0xff0b6844), Font: waE2E.ExtendedTextMessage_SYSTEM_BOLD.Enum()}}
	b.importStatusV3([]*waWeb.WebMessageInfo{statusV3("color", dm, false, t0, msg)})
	ctx := context.Background()
	gs, err := b.StatusUpdates(ctx)
	if err != nil || len(gs) != 1 {
		t.Fatalf("statuses: %v %v", gs, err)
	}
	style := gs[0].Updates[0].StatusStyle
	if style == nil || style.Background != 0xff0b6844 || style.Font != 6 {
		t.Fatalf("style %v", style)
	}
	for _, hide := range []bool{true, false} {
		if err := b.SetStatusHidden(ctx, dm, hide); err != nil {
			t.Fatal(err)
		}
		hidden, err := b.HiddenStatusSenders(ctx)
		if err != nil || hidden[dm] != hide {
			t.Fatalf("hidden %v %v", hidden, err)
		}
	}
}
