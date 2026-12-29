package backend

import (
	"context"
	"math"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Published live messages and send echoes carry the store's arrival
// sequence, so the UI orders same-second messages like a fetched page.
func TestPublishedMessagesCarrySeq(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: t0}, nil
	}
	b.handleEvent(msgEvent(dm, dm, "zz", false, t0, text("first")))
	b.handleEvent(msgEvent(dm, dm, "aa", false, t0, text("second")))
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 2 || evs[0].Message.Seq == 0 || evs[1].Message.Seq <= evs[0].Message.Seq {
		t.Fatalf("live seqs %+v", evs)
	}
	sent, err := b.Send(context.Background(), dm, Outgoing{Kind: OutText, Text: "third"})
	if err != nil {
		t.Fatal(err)
	}
	echo := ofType(drain(b), model.EventNewMessage)
	if len(echo) != 1 || echo[0].Message.Seq <= evs[1].Message.Seq || sent.Seq != echo[0].Message.Seq {
		t.Fatalf("send seq %d echo %+v", sent.Seq, echo)
	}
	// Paging returns the same order: arrival within the second.
	page, err := b.FetchMessages(context.Background(), dm, 10, nil)
	if err != nil || len(page) != 3 || page[0].ID != "zz" || page[1].ID != "aa" || page[2].ID != sent.ID {
		t.Fatalf("page %+v %v", page, err)
	}
	c := model.CursorOf(page[2])
	older, err := b.FetchMessages(context.Background(), dm, 10, &c)
	if err != nil || len(older) != 2 || older[1].ID != "aa" {
		t.Fatalf("older %+v %v", older, err)
	}
}

// Media metadata known before download is converted for the store.
func TestConvertMediaMetadata(t *testing.T) {
	info := msgEvent(dm, dm, "a", false, t0, nil).Info
	doc := convert(info, &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		FileName: proto.String("report.pdf"), JPEGThumbnail: []byte("preview")}}, func(j types.JID) types.JID { return j })
	if doc.media == nil || string(doc.media.Thumbnail) != "preview" || doc.media.FileName != "report.pdf" {
		t.Fatalf("document preview missing: %+v", doc.media)
	}
	aud := convert(info, &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
		FileLength: proto.Uint64(4096), Seconds: proto.Uint32(12), PTT: proto.Bool(true)}}, func(j types.JID) types.JID { return j })
	if aud.media == nil || aud.media.FileLength != 4096 || aud.media.Seconds != 12 || !aud.media.PTT {
		t.Fatalf("audio media %+v", aud.media)
	}
	vid := convert(info, &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
		FileLength: proto.Uint64(1 << 40), Seconds: proto.Uint32(90)}}, func(j types.JID) types.JID { return j })
	if vid.media == nil || vid.media.FileLength != 1<<40 || vid.media.Seconds != 90 || vid.media.PTT {
		t.Fatalf("video media %+v", vid.media)
	}
	if fileLength(math.MaxUint64) != 0 || fileLength(math.MaxInt64) != math.MaxInt64 || fileLength(0) != 0 {
		t.Fatal("fileLength bounds")
	}
}
