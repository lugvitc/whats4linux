package backend

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestConvertForwardingScore(t *testing.T) {
	for _, c := range []struct {
		ci   *waE2E.ContextInfo
		fwd  bool
		want int
	}{
		{nil, false, 0},
		{&waE2E.ContextInfo{IsForwarded: proto.Bool(true)}, true, 1},
		{&waE2E.ContextInfo{IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(4)}, true, 4},
		{&waE2E.ContextInfo{IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(127)}, true, 127},
		{&waE2E.ContextInfo{ForwardingScore: proto.Uint32(3)}, false, 0}, // a score without the flag is ignored
	} {
		msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"), ContextInfo: c.ci}}
		got := convert(msgEvent(dm, dm, "f", false, t0, msg).Info, msg, nil)
		if got.msg.Forwarded != c.fwd || got.msg.ForwardingScore != c.want {
			t.Errorf("ci %v: forwarded %v score %d", c.ci, got.msg.Forwarded, got.msg.ForwardingScore)
		}
	}
}

func TestConvertViewOnce(t *testing.T) {
	img := &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg")}
	cases := map[string]struct {
		msg  *waE2E.Message
		want bool
	}{
		"plain image": {&waE2E.Message{ImageMessage: img}, false},
		"v1 wrapper":  {&waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: img}}}, true},
		"v2 wrapper":  {&waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: img}}}, true},
		"v2 ext":      {&waE2E.Message{ViewOnceMessageV2Extension: &waE2E.FutureProofMessage{Message: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}}}, true},
		"nested in ephemeral": {&waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: img}}}}}, true},
		"flagged image": {&waE2E.Message{ImageMessage: &waE2E.ImageMessage{ViewOnce: proto.Bool(true)}}, true},
		"flagged video": {&waE2E.Message{VideoMessage: &waE2E.VideoMessage{ViewOnce: proto.Bool(true)}}, true},
		"flagged audio": {&waE2E.Message{AudioMessage: &waE2E.AudioMessage{ViewOnce: proto.Bool(true)}}, true},
		"text":          {text("hi"), false},
	}
	for name, c := range cases {
		got := convert(msgEvent(dm, dm, "v", false, t0, c.msg).Info, c.msg, nil)
		if got.op != opSave || got.msg.ViewOnce != c.want {
			t.Errorf("%s: op %d view once %v", name, got.op, got.msg.ViewOnce)
		}
	}
	// Stored and read back.
	b, _ := newTestBackend(t)
	vo := cases["v2 wrapper"].msg
	b.handleEvent(msgEvent(dm, dm, "vo1", false, t0, vo))
	if m, err := b.st().Message(dm, "vo1"); err != nil || !m.ViewOnce || m.Kind != model.KindImage {
		t.Fatalf("stored %+v %v", m, err)
	}
}

func TestConvertMediaKeyTimestamp(t *testing.T) {
	for name, msg := range map[string]*waE2E.Message{
		"image":    {ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/p"), MediaKeyTimestamp: proto.Int64(1700000000)}},
		"video":    {VideoMessage: &waE2E.VideoMessage{DirectPath: proto.String("/p"), MediaKeyTimestamp: proto.Int64(1700000000)}},
		"audio":    {AudioMessage: &waE2E.AudioMessage{DirectPath: proto.String("/p"), MediaKeyTimestamp: proto.Int64(1700000000)}},
		"document": {DocumentMessage: &waE2E.DocumentMessage{DirectPath: proto.String("/p"), MediaKeyTimestamp: proto.Int64(1700000000)}},
		"sticker":  {StickerMessage: &waE2E.StickerMessage{DirectPath: proto.String("/p"), MediaKeyTimestamp: proto.Int64(1700000000)}},
	} {
		got := convert(msgEvent(dm, dm, "k", false, t0, msg).Info, msg, nil)
		if got.media == nil || got.media.MediaKeyTimestamp != 1700000000 {
			t.Errorf("%s: %+v", name, got.media)
		}
	}
	// Unknown (absent or negative) stays 0.
	for _, ts := range []*int64{nil, proto.Int64(-5)} {
		msg := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/p"), MediaKeyTimestamp: ts}}
		if got := convert(msgEvent(dm, dm, "k", false, t0, msg).Info, msg, nil); got.media == nil || got.media.MediaKeyTimestamp != 0 {
			t.Errorf("ts %v: %+v", ts, got.media)
		}
	}
}
