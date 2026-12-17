package backend

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// TestAnyContextInfo builds every waE2E.Message content field whose type
// has a "contextInfo" field, sets it, and expects anyContextInfo to find it.
func TestAnyContextInfo(t *testing.T) {
	fields := (&waE2E.Message{}).ProtoReflect().Descriptor().Fields()
	tested := 0
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
			continue
		}
		sub := fd.Message()
		cf := sub.Fields().ByName("contextInfo")
		if cf == nil || cf.Kind() != protoreflect.MessageKind || cf.Message().FullName() != "WAWebProtobufsE2E.ContextInfo" {
			continue
		}
		msg := &waE2E.Message{}
		inner := msg.ProtoReflect().NewField(fd).Message()
		ci := &waE2E.ContextInfo{StanzaID: proto.String(string(fd.Name()))}
		inner.Set(cf, protoreflect.ValueOfMessage(ci.ProtoReflect()))
		msg.ProtoReflect().Set(fd, protoreflect.ValueOfMessage(inner))
		if got := anyContextInfo(msg); got.GetStanzaID() != string(fd.Name()) {
			t.Errorf("%s: anyContextInfo = %v", fd.Name(), got)
		}
		tested++
	}
	if tested < 20 {
		t.Fatalf("only %d content types carry a ContextInfo?", tested)
	}
	ci := &waE2E.ContextInfo{StanzaID: proto.String("w")}
	wrapped := &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ViewOnceMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
			ImageMessage: &waE2E.ImageMessage{ContextInfo: ci}}}}}}
	if anyContextInfo(wrapped) != ci {
		t.Fatal("wrapped content")
	}
	for name, m := range map[string]*waE2E.Message{
		"nil":          nil,
		"conversation": text("x"),
		"no context":   {ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x")}},
		"only meta":    {MessageContextInfo: &waE2E.MessageContextInfo{}},
		"poll no ctx":  {PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("q")}},
	} {
		if got := anyContextInfo(m); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestQuotedSnippet(t *testing.T) {
	cases := []struct {
		name string
		in   *waE2E.Message
		kind model.MessageKind
		text string
		ok   bool
	}{
		{"nil", nil, 0, "", false},
		{"text", text("hello"), model.KindText, "hello", true},
		{"markup", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("*bold* _it_ @123"),
			ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"123@s.whatsapp.net"}}}}, model.KindText, "bold it @123", true},
		{"image caption", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("look")}}, model.KindImage, "look", true},
		{"image no caption", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}, model.KindImage, "", true},
		{"video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Caption: proto.String("v")}}, model.KindVideo, "v", true},
		{"ptv", &waE2E.Message{PtvMessage: &waE2E.VideoMessage{}}, model.KindVideo, "", true},
		{"audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true)}}, model.KindAudio, "", true},
		{"document name", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf")}}, model.KindDocument, "a.pdf", true},
		{"document caption", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"),
			Caption: proto.String("see")}}, model.KindDocument, "see", true},
		{"sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, model.KindSticker, "", true},
		{"poll", &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{Name: proto.String("Lunch?")}}, model.KindPoll, "Lunch?", true},
		{"contact", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Bob")}}, model.KindContact, "Bob", true},
		{"location", &waE2E.Message{LocationMessage: &waE2E.LocationMessage{Name: proto.String("Home")}}, model.KindLocation, "📍 Home", true},
		{"wrapped", &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: text("eph")}}, model.KindText, "eph", true},
		{"invalid utf8", text("a\xffb"), model.KindText, "a�b", true},
		{"unknown", &waE2E.Message{ProductMessage: &waE2E.ProductMessage{}}, 0, "", false},
		{"empty", &waE2E.Message{}, 0, "", false},
		{"empty extended text", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			ContextInfo: &waE2E.ContextInfo{IsForwarded: proto.Bool(true)}}}, 0, "", false},
		{"reaction", &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: mkey("x"), Text: proto.String("👍")}}, 0, "", false},
		{"revoke", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey("x")}}, 0, "", false},
	}
	for _, c := range cases {
		kind, text, ok := quotedSnippet(c.in)
		if c.name == "location" {
			text, _, _ = strings.Cut(text, "\n")
		}
		if kind != c.kind || text != c.text || ok != c.ok {
			t.Errorf("%s: got (%d, %q, %v), want (%d, %q, %v)", c.name, kind, text, ok, c.kind, c.text, c.ok)
		}
	}
}

func TestSaveReplyContextUnit(t *testing.T) {
	reply := func(stanza string, q *waE2E.Message) *waE2E.Message {
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("r"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String(stanza), QuotedMessage: q}}}
	}
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("pic")}}
	cases := []struct {
		name     string
		m        model.Message
		content  *waE2E.Message
		wantKind model.MessageKind
		wantText string
	}{
		{"sets", model.Message{ReplyToID: "q"}, reply("q", img), model.KindImage, "pic"},
		{"not a reply", model.Message{}, reply("q", img), model.KindText, ""},
		{"other stanza", model.Message{ReplyToID: "q"}, reply("z", img), model.KindText, ""},
		{"kept", model.Message{ReplyToID: "q", ReplyToKind: model.KindVideo}, reply("q", img), model.KindVideo, ""},
		{"pin notice", model.Message{ReplyToID: "q", Kind: model.KindPinNotice}, reply("q", img), model.KindText, ""},
		{"nil content", model.Message{ReplyToID: "q"}, nil, model.KindText, ""},
		{"no quote", model.Message{ReplyToID: "q"}, reply("q", nil), model.KindText, ""},
	}
	for _, c := range cases {
		m := c.m
		saveReplyContext(nil, nil, &m, c.content, nil, true)
		if m.ReplyToKind != c.wantKind || m.ReplyToText != c.wantText {
			t.Errorf("%s: (%d, %q)", c.name, m.ReplyToKind, m.ReplyToText)
		}
	}
}

func TestReplyContextSavedLiveHistorySend(t *testing.T) {
	b, fk := newPairedFake(t)
	// Live: a reply to a message we never stored, quoting an image.
	quotedImg := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("sunset *wow*")}}
	live := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("nice"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("gone"), Participant: proto.String("999@s.whatsapp.net"),
			QuotedMessage: quotedImg}}}
	b.handleEvent(msgEvent(dm, dm, "live", false, t0, live))
	if m := mustMsg(t, b, dm, "live"); m.ReplyToKind != model.KindImage || m.ReplyToText != "sunset wow" {
		t.Fatalf("live snippet: %+v", m)
	}
	// Disappearing-wrapped reply quoting a document (name only).
	doc := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("cv.pdf")}}
	eph := &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("ok"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("gone2"), QuotedMessage: doc}}}}}
	b.handleEvent(msgEvent(dm, dm, "eph", false, t0.Add(time.Second), eph))
	if m := mustMsg(t, b, dm, "eph"); m.ReplyToKind != model.KindDocument || m.ReplyToText != "cv.pdf" {
		t.Fatalf("ephemeral snippet: %+v", m)
	}

	// History sync: a reply quoting a poll.
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Pizza?")}}
	hist := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("yes"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("oldpoll"), QuotedMessage: poll}}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("hist", dm, false, t0.Unix()-60, hist),
		}}},
	}})
	if m := mustMsg(t, b, dm, "hist"); m.ReplyToKind != model.KindPoll || m.ReplyToText != "Pizza?" {
		t.Fatalf("history snippet: %+v", m)
	}

	// Our own send quoting a stored message.
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	b.handleEvent(msgEvent(dm, dm, "orig", false, t0.Add(2*time.Second), text("original _text_")))
	sent, err := b.Send(context.Background(), dm, Outgoing{Kind: OutText, Text: "mine", QuotedID: "orig"})
	if err != nil {
		t.Fatal(err)
	}
	if m := mustMsg(t, b, dm, sent.ID); m.ReplyToID != "orig" || m.ReplyToKind != model.KindText || m.ReplyToText != "original text" {
		t.Fatalf("sent snippet: %+v", m)
	}
	if sent.ReplyToText != "original text" {
		t.Fatalf("returned message lacks the snippet: %+v", sent)
	}
	if sent.Quote == nil || sent.Quote.Missing || sent.Quote.Text != "original text" {
		t.Fatalf("sent quote: %+v", sent.Quote)
	}
}

// A reply whose quoted message has no ContextInfo key (unusual) keeps no
// snippet; one with a key participant only is still stored.
func TestReplyContextWithoutQuotedMessage(t *testing.T) {
	b, _ := newTestBackend(t)
	m := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("r"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("q"), Participant: proto.String(dm)}}}
	b.handleEvent(msgEvent(dm, dm, "r", false, t0, m))
	got := mustMsg(t, b, dm, "r")
	if got.ReplyToID != "q" || got.HasReplySnippet() {
		t.Fatalf("reply without quoted content: %+v", got)
	}
}

func TestIncomingPartialQuote(t *testing.T) {
	b, _ := newPairedFake(t)
	caption := strings.Repeat("a", model.MaxReplyText+1) + " café after"
	send := func(id, source, selection string) model.Message {
		ci := &waE2E.ContextInfo{StanzaID: proto.String(source), Participant: proto.String(dm),
			QuotedMessage:            &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String(caption)}},
			PartiallySelectedContent: &waE2E.ContextInfo_PartiallySelectedContent{Text: proto.String(selection)}}
		b.handleEvent(msgEvent(dm, dm, id, false, t0, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("nice"), ContextInfo: ci}}))
		return mustMsg(t, b, dm, id)
	}
	saveMsg(t, b, model.Message{ID: "pic", ChatID: dm, SenderID: dm, At: t0, Kind: model.KindImage, Text: caption})
	batch := []model.Message{send("first", "pic", "café"), send("second", "pic", "bogus"), send("third", "missing", "café")}
	enrichQuotes(b, dm, batch)
	for i, want := range []string{"café", caption, "café"} {
		if q := batch[i].Quote; q == nil || q.Text != want || q.Missing != (i == 2) || q.Kind != model.KindImage {
			t.Fatalf("caption %d: %+v", i, q)
		}
	}
}
