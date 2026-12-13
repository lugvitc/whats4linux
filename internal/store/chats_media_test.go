package store

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestScanChatsLastMediaFields: the chat list carries the shown preview's
// document file name and GIF flag from its media row (no schema change).
func TestScanChatsLastMediaFields(t *testing.T) {
	s := newTestStore(t)
	touch := func(chat, id string, ts int64) {
		t.Helper()
		if err := s.TouchChat(chat, id, time.Unix(ts, 0), false); err != nil {
			t.Fatal(err)
		}
	}
	media := func(chat, id string, md Media) {
		t.Helper()
		if err := s.SaveMedia(chat, id, md); err != nil {
			t.Fatal(err)
		}
	}
	// Document with a file name and a caption.
	const docChat, gifChat, vidChat, txtChat = "d@s.whatsapp.net", "g@s.whatsapp.net", "v@s.whatsapp.net", "t@s.whatsapp.net"
	doc := msg(docChat, "D1", 10, "Q3 numbers")
	doc.Kind = model.KindDocument
	mustSave(t, s, doc)
	media(docChat, "D1", Media{Type: 4, FileName: "report.pdf"})
	touch(docChat, "D1", 10)
	// GIF.
	gif := msg(gifChat, "G1", 20, "")
	gif.Kind = model.KindVideo
	mustSave(t, s, gif)
	media(gifChat, "G1", Media{Type: 2, GifPlayback: true})
	touch(gifChat, "G1", 20)
	// Plain video.
	vid := msg(vidChat, "V1", 30, "")
	vid.Kind = model.KindVideo
	mustSave(t, s, vid)
	media(vidChat, "V1", Media{Type: 2, FileName: "clip.mp4"})
	touch(vidChat, "V1", 30)
	// Text after an older document: the old media row is not shown.
	old := msg(txtChat, "T0", 40, "")
	old.Kind = model.KindDocument
	mustSave(t, s, old)
	media(txtChat, "T0", Media{Type: 4, FileName: "old.pdf", GifPlayback: true})
	// A GIF flag on a document row is no GIF label.
	mustExec(t, s, `UPDATE message_media SET gif_playback = 1 WHERE chat_jid = ? AND message_id = 'D1'`, docChat)
	mustSave(t, s, msg(txtChat, "T1", 41, "hi"))
	touch(txtChat, "T1", 41)
	// A chat without messages.
	if err := s.UpsertChat(ChatPatch{JID: "e@s.whatsapp.net"}); err != nil {
		t.Fatal(err)
	}

	if c := chatByID(t, s, docChat); c.LastKind != model.KindDocument || c.LastFileName != "report.pdf" || c.LastGIF || c.LastMessage != "Q3 numbers" {
		t.Fatalf("doc chat %+v", c)
	}
	if c := chatByID(t, s, gifChat); !c.LastGIF || c.LastFileName != "" {
		t.Fatalf("gif chat %+v", c)
	}
	if c := chatByID(t, s, vidChat); c.LastGIF || c.LastFileName != "" { // a name only labels documents
		t.Fatalf("video chat %+v", c)
	}
	if c := chatByID(t, s, txtChat); c.LastFileName != "" || c.LastGIF {
		t.Fatalf("text chat %+v", c)
	}
	if c := chatByID(t, s, "e@s.whatsapp.net"); c.LastFileName != "" || c.LastGIF {
		t.Fatalf("empty chat %+v", c)
	}
	// The single-chat read carries them too.
	if one, err := s.Chat(docChat); err != nil || one.LastFileName != "report.pdf" {
		t.Fatalf("Chat = %+v, %v", one, err)
	}

	// A hidden newest row shows the newest visible message and its media.
	mustSave(t, s, hiddenMsg(docChat, "H1", 50))
	touch(docChat, "H1", 50)
	if c := chatByID(t, s, docChat); c.LastFileName != "report.pdf" || c.LastKind != model.KindDocument {
		t.Fatalf("hidden preview %+v", c)
	}

	// A revoked document shows as deleted without its name or GIF flag.
	if err := s.MarkDeleted(gifChat, "G1"); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `UPDATE message_media SET file_name = 'x.gif' WHERE chat_jid = ? AND message_id = 'G1'`, gifChat)
	if c := chatByID(t, s, gifChat); c.LastKind != model.KindDeleted || c.LastFileName != "" || c.LastGIF {
		t.Fatalf("revoked %+v", c)
	}
}
