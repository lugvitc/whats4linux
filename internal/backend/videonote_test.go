package backend

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestConvertVideoNote(t *testing.T) {
	vid := &waE2E.VideoMessage{DirectPath: proto.String("/v"), Seconds: proto.Uint32(4)}
	c := convert(info(dm, dm, false), &waE2E.Message{PtvMessage: vid}, testCanon)
	if c.msg.Kind != model.KindVideo || c.media == nil || !c.media.PTV || c.media.Seconds != 4 {
		t.Fatalf("ptv %+v %+v", c.msg, c.media)
	}
	for name, m := range map[string]*waE2E.Message{
		"video":   {VideoMessage: vid},
		"instant": {InstantVideoMessage: vid},
	} {
		if c := convert(info(dm, dm, false), m, testCanon); c.media == nil || c.media.PTV {
			t.Errorf("%s flagged as a video note", name)
		}
	}
	// Wrapped (ephemeral, view once) notes stay notes.
	if c := convert(info(dm, dm, false), &waE2E.Message{EphemeralMessage: fp(&waE2E.Message{PtvMessage: vid})}, testCanon); !c.media.PTV {
		t.Fatal("wrapped note")
	}
}

func TestBaseMediaVideoNote(t *testing.T) {
	if md := baseMedia(store.MediaSummary{Type: 2, PTV: true}, ""); !md.VideoNote {
		t.Fatalf("%+v", md)
	}
	if md := baseMedia(store.MediaSummary{Type: 2}, ""); md.VideoNote {
		t.Fatalf("%+v", md)
	}
}

// A forwarded (or re-sent) video note is rebuilt as a video note.
func TestStoredMediaMessageVideoNote(t *testing.T) {
	msg, ok := storedMediaMessage(model.KindVideo, &store.Media{Type: 2, DirectPath: "/v", PTV: true, Seconds: 3}, "", nil)
	if !ok || msg.GetPtvMessage() == nil || msg.GetVideoMessage() != nil || msg.GetPtvMessage().GetSeconds() != 3 {
		t.Fatalf("%v", msg)
	}
	if c := convert(info(dm, dm, true), msg, testCanon); !c.media.PTV {
		t.Fatal("the rebuilt note does not convert back to one")
	}
	msg, _ = storedMediaMessage(model.KindVideo, &store.Media{Type: 2, DirectPath: "/v"}, "cap", nil)
	if msg.GetVideoMessage() == nil || msg.GetPtvMessage() != nil {
		t.Fatalf("plain video %v", msg)
	}
}

// Live notes are stored with the flag and the chat previews them so.
func TestVideoNoteStoredAndPreviewed(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "n1", false, t0, &waE2E.Message{PtvMessage: &waE2E.VideoMessage{DirectPath: proto.String("/v"), MediaKey: []byte{1}}}))
	if md, err := b.st().Media(dm, "n1"); err != nil || !md.PTV {
		t.Fatalf("%+v %v", md, err)
	}
	if c := mustChat(t, b, dm); !c.LastVideoNote || c.LastKind != model.KindVideo {
		t.Fatalf("chat %+v", c)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message.Media == nil || !evs[0].Message.Media.VideoNote {
		t.Fatalf("published %+v", evs)
	}
}

// A payload carrying both a video and a note shows the video (videoOf
// order): it is not flagged as a note.
func TestConvertVideoAndNoteShowsVideo(t *testing.T) {
	m := &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Seconds: proto.Uint32(1)}, PtvMessage: &waE2E.VideoMessage{Seconds: proto.Uint32(2)}}
	if c := convert(info(dm, dm, false), m, testCanon); c.media.PTV || c.media.Seconds != 1 {
		t.Fatalf("%+v", c.media)
	}
}
