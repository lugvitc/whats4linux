package backend

import (
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func histMsg(m *waE2E.Message) *waHistorySync.HistorySyncMsg {
	return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{Message: m}}
}

// historyPreviews counts the photos and videos of a history conversation
// by the preview they carry (the log line that tells why history media has
// no stored thumbnail).
func TestHistoryPreviews(t *testing.T) {
	conv := &waHistorySync.Conversation{Messages: []*waHistorySync.HistorySyncMsg{
		histMsg(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{JPEGThumbnail: []byte{1, 2}}}),
		histMsg(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{ThumbnailDirectPath: proto.String("/v/t62/x")}}),
		histMsg(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}),
		histMsg(&waE2E.Message{VideoMessage: &waE2E.VideoMessage{JPEGThumbnail: []byte{3}, ThumbnailDirectPath: proto.String("/v")}}),
		histMsg(&waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}}}),
		histMsg(&waE2E.Message{Conversation: proto.String("text")}),
		histMsg(nil),
		{},
	}}
	got := historyPreviews(conv)
	want := previewStats{media: 5, inline: 2, serverOnly: 1}
	if got != want {
		t.Errorf("historyPreviews = %+v, want %+v", got, want)
	}
	if (previewStats{}).add(got).add(got) != (previewStats{media: 10, inline: 4, serverOnly: 2}) {
		t.Error("add")
	}
	if historyPreviews(nil) != (previewStats{}) {
		t.Error("nil conversation")
	}
}

// A history batch logs how many of its photos and videos carry a preview
// (counts only).
func TestHistorySyncLogsPreviews(t *testing.T) {
	b, _ := newPairedFake(t)
	lg := &recLog{}
	b.log = lg
	img := webMsgFrom("h1", group, "999@s.whatsapp.net", t0.Unix()-100,
		&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("secret caption"), ThumbnailDirectPath: proto.String("/v/x")}})
	b.handleEvent(histSync(&waHistorySync.Conversation{ID: proto.String(group), Messages: []*waHistorySync.HistorySyncMsg{img}}))
	drain(b)
	if !lg.has("INFO", "history sync FULL: 1 photos/videos, 0 with an embedded preview, 1 with only a server thumbnail") {
		t.Fatalf("not logged: %v", lg.lines)
	}
	for _, l := range lg.lines {
		if strings.Contains(l, "secret caption") {
			t.Fatalf("log leaks message content: %s", l)
		}
	}
	// A batch without media logs nothing about previews.
	n := len(lg.lines)
	b.handleEvent(histSync(&waHistorySync.Conversation{ID: proto.String(group), Messages: []*waHistorySync.HistorySyncMsg{
		webMsgFrom("h2", group, "999@s.whatsapp.net", t0.Unix()-50, text("hi"))}}))
	drain(b)
	for _, l := range lg.lines[n:] {
		if strings.Contains(l, "photos/videos") {
			t.Fatalf("logged for a batch without media: %s", l)
		}
	}
}
