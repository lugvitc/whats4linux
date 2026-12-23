package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"github.com/lugvitc/whats4linux/internal/view"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// ownRow is our sent text message id of chat at at.
func ownRow(chat, id string, at time.Time, text string) model.Message {
	return model.Message{ID: id, ChatID: chat, SenderID: actOwn, FromMe: true, At: at,
		Kind: model.KindText, Text: text, Status: model.StatusSent}
}

// sentEdit returns the protocol message of a sent edit (fails otherwise).
func sentEdit(t *testing.T, s sentMsg) *waE2E.ProtocolMessage {
	t.Helper()
	p := s.msg.GetEditedMessage().GetMessage().GetProtocolMessage()
	if p == nil || p.GetType() != waE2E.ProtocolMessage_MESSAGE_EDIT {
		t.Fatalf("not an edit: %v", s.msg)
	}
	return p
}

func TestEditWindowsMatch(t *testing.T) {
	if view.EditWindow != 15*time.Minute || editServerWindow != 20*time.Minute {
		t.Fatalf("windows %v %v", view.EditWindow, editServerWindow)
	}
}

func TestEditMessageText(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "hello"))
	drain(b)

	got, err := b.EditMessage(ctx, actDM, "m1", "*hi* there")
	if err != nil {
		t.Fatal(err)
	}
	s := sends.last(t)
	p := sentEdit(t, s)
	if s.to.String() != actDM || p.GetKey().GetID() != "m1" || !p.GetKey().GetFromMe() || p.GetKey().GetRemoteJID() != actDM ||
		p.GetEditedMessage().GetConversation() != "*hi* there" || p.GetTimestampMS() != t0.UnixMilli() {
		t.Fatalf("edit sent %v to %v", s.msg, s.to)
	}
	if got.ID != "m1" || got.Text != "hi there" || !got.Edited || len(got.Entities) != 1 || got.Entities[0].Type != textfmt.Bold {
		t.Fatalf("result %+v", got)
	}
	stored, _ := b.st().Message(actDM, "m1")
	if stored.Text != "hi there" || !stored.Edited {
		t.Fatalf("stored %+v", stored)
	}
	if _, err := b.st().PendingEdit(actDM, "m1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("confirmed edit still pending: %v", err)
	}
	evs := drain(b)
	if len(evs) < 2 || evs[0].Type != model.EventMessageUpdate || evs[0].Message == nil || evs[0].Message.Text != "hi there" ||
		!evs[0].Message.Edited || evs[0].ChatID != actDM || evs[1].Type != model.EventChatUpdate {
		t.Fatalf("events %+v", evs)
	}

	// Edited again: the latest text is replaced.
	if got, err := b.EditMessage(ctx, actDM, "m1", "third"); err != nil || got.Text != "third" {
		t.Fatalf("second edit %+v %v", got, err)
	}
	if n := len(sends.all()); n != 2 {
		t.Fatalf("%d sends", n)
	}
}

func TestEditMessageMentions(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	seedRow(t, b, ownRow(actGroup, "g1", t0.Add(-time.Minute), "hey"))
	got, err := b.EditMessage(context.Background(), actGroup, "g1", "hey @999")
	if err != nil {
		t.Fatal(err)
	}
	etm := sentEdit(t, sends.last(t)).GetEditedMessage().GetExtendedTextMessage()
	if etm.GetText() != "hey @999" || len(etm.GetContextInfo().GetMentionedJID()) != 1 ||
		etm.GetContextInfo().GetMentionedJID()[0] != actPeer {
		t.Fatalf("mention edit %v", etm)
	}
	if len(got.Entities) != 1 || got.Entities[0].Type != textfmt.Mention || got.Entities[0].Data != actPeer {
		t.Fatalf("entities %+v", got.Entities)
	}
}

func TestEditMessageCaption(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	m := ownRow(actDM, "img", t0.Add(-time.Minute), "old caption")
	m.Kind = model.KindImage
	seedRow(t, b, m)
	if err := b.st().SaveMedia(actDM, "img", store.Media{Type: int(mtypes.MediaTypeImage), URL: "https://mmg/x",
		DirectPath: "/v/x", Mimetype: "image/jpeg", MediaKey: []byte("key"), FileSHA256: []byte("sha"),
		FileEncSHA256: []byte("enc"), Width: 640, Height: 480, FileLength: 1234, Thumbnail: []byte("thumb")}); err != nil {
		t.Fatal(err)
	}
	got, err := b.EditMessage(context.Background(), actDM, "img", "new caption")
	if err != nil {
		t.Fatal(err)
	}
	img := sentEdit(t, sends.last(t)).GetEditedMessage().GetImageMessage()
	if img.GetCaption() != "new caption" || string(img.GetMediaKey()) != "key" || img.GetDirectPath() != "/v/x" ||
		img.GetWidth() != 640 || img.GetFileLength() != 1234 || string(img.GetJPEGThumbnail()) != "thumb" {
		t.Fatalf("caption edit %v", img)
	}
	if got.Kind != model.KindImage || got.Text != "new caption" || !got.Edited {
		t.Fatalf("result %+v", got)
	}
}

func TestEditMessageCaptionWithoutMediaRow(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	m := ownRow(actDM, "vid", t0.Add(-time.Minute), "c")
	m.Kind = model.KindVideo
	seedRow(t, b, m)
	if _, err := b.EditMessage(context.Background(), actDM, "vid", "d"); err != nil {
		t.Fatal(err)
	}
	if v := sentEdit(t, sends.last(t)).GetEditedMessage().GetVideoMessage(); v.GetCaption() != "d" {
		t.Fatalf("bare video edit %v", v)
	}
}

func TestEditMessageSendFailureRestores(t *testing.T) {
	for _, wasEdited := range []bool{false, true} {
		b, _, _, sends := newActionFake(t)
		m := ownRow(actDM, "m1", t0.Add(-time.Minute), "a b")
		m.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 2, Length: 1}}
		m.Edited = wasEdited
		seedRow(t, b, m)
		drain(b)
		sends.fail(errors.New("boom"))
		got, err := b.EditMessage(context.Background(), actDM, "m1", "changed")
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("err %v", err)
		}
		if got.Text != "a b" {
			t.Fatalf("result after failure %+v", got)
		}
		stored, _ := b.st().Message(actDM, "m1")
		if stored.Text != "a b" || stored.Edited != wasEdited || len(stored.Entities) != 1 || stored.Entities[0].Type != textfmt.Italic {
			t.Fatalf("not restored (edited %v): %+v", wasEdited, stored)
		}
		var ups []model.Event
		for _, ev := range drain(b) {
			if ev.Type == model.EventMessageUpdate {
				ups = append(ups, ev)
			}
		}
		if len(ups) != 2 || ups[0].Message.Text != "changed" || ups[1].Message.Text != "a b" || ups[1].Message.Edited != wasEdited {
			t.Fatalf("updates %+v", ups)
		}
	}
}

func TestEditMessageWindow(t *testing.T) {
	b, _, clk, _ := newActionFake(t)
	ctx := context.Background()
	seedRow(t, b, ownRow(actDM, "late", t0.Add(-16*time.Minute), "x"))
	// Past the UI's 15 minutes but inside the server's 20: still saved.
	if _, err := b.EditMessage(ctx, actDM, "late", "y"); err != nil {
		t.Fatalf("16 min: %v", err)
	}
	seedRow(t, b, ownRow(actDM, "edge", t0.Add(-editServerWindow), "x"))
	if _, err := b.EditMessage(ctx, actDM, "edge", "y"); !errors.Is(err, model.ErrExpired) {
		t.Fatalf("exactly 20 min: %v", err)
	}
	seedRow(t, b, ownRow(actDM, "in", t0.Add(-editServerWindow+time.Second), "x"))
	if _, err := b.EditMessage(ctx, actDM, "in", "y"); err != nil {
		t.Fatalf("19:59: %v", err)
	}
	// Clock skew: the message's time is in the future of the local clock.
	seedRow(t, b, ownRow(actDM, "future", t0.Add(time.Hour), "x"))
	if _, err := b.EditMessage(ctx, actDM, "future", "y"); err != nil {
		t.Fatalf("future: %v", err)
	}
	// The local clock is 10 minutes behind the server: a message 11
	// minutes old by the local clock is 21 by the server's.
	seedRow(t, b, ownRow(actDM, "skew", t0.Add(-11*time.Minute), "x"))
	sessionValue(b.cur(), serverClockKey{}, newServerClock).observe(t0.Add(10*time.Minute), clk.now())
	if _, err := b.EditMessage(ctx, actDM, "skew", "y"); !errors.Is(err, model.ErrExpired) {
		t.Fatalf("server clock not used: %v", err)
	}
	if got := b.ServerNow(); !got.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("ServerNow %v", got)
	}
}

func TestEditMessageRejects(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	at := t0.Add(-time.Minute)
	rows := map[string]func(*model.Message){
		"theirs":    func(m *model.Message) { m.FromMe, m.SenderID = false, actDM },
		"pending":   func(m *model.Message) { m.Status = model.StatusPending },
		"failed":    func(m *model.Message) { m.Status = model.StatusFailed },
		"deleted":   func(m *model.Message) { m.Deleted = true },
		"notice":    func(m *model.Message) { m.Kind, m.Text = model.KindPinNotice, "" },
		"forwarded": func(m *model.Message) { m.Forwarded = true },
		"poll":      func(m *model.Message) { m.Kind = model.KindPoll },
		"audio":     func(m *model.Message) { m.Kind, m.Text = model.KindAudio, "" },
		"nocaption": func(m *model.Message) { m.Kind, m.Text = model.KindImage, "" },
	}
	for id, f := range rows {
		m := ownRow(actDM, id, at, "t")
		f(&m)
		seedRow(t, b, m)
		if _, err := b.EditMessage(ctx, actDM, id, "new"); !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("%s: %v", id, err)
		}
	}
	seedRow(t, b, ownRow(actDM, "ok", at, "t"))
	for name, markup := range map[string]string{
		"empty": "", "blank": " \n\t", "invalid utf8": "a\xffb", "too long": strings.Repeat("a", maxTextBytes+1),
		"blank code block": "```   ```",
	} {
		if _, err := b.EditMessage(ctx, actDM, "ok", markup); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := b.EditMessage(ctx, actDM, "ok", strings.Repeat("a", maxTextBytes)); err != nil {
		t.Errorf("max length: %v", err)
	}
	if _, err := b.EditMessage(ctx, actDM, "missing", "x"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if _, err := b.EditMessage(ctx, actDM, "", "x"); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty id: %v", err)
	}
	if _, err := b.EditMessage(ctx, "", "ok", "x"); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty chat: %v", err)
	}
	nl := "120363000000000001@newsletter"
	seedRow(t, b, ownRow(nl, "n1", at, "t"))
	if _, err := b.EditMessage(ctx, nl, "n1", "x"); !errors.Is(err, model.ErrNotAllowed) {
		t.Errorf("newsletter: %v", err)
	}
	if n := len(sends.all()); n != 1 {
		t.Fatalf("%d sends for rejected edits", n)
	}
	if stored, _ := b.st().Message(actDM, "theirs"); stored.Text != "t" || stored.Edited {
		t.Fatalf("rejected edit stored %+v", stored)
	}
}

func TestEditMessageNotLoggedIn(t *testing.T) {
	b, _ := newTestBackend(t)
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "x"); err == nil {
		t.Fatal("edit without a session")
	}
}

func TestEditMessageReceivedEditAfterOwn(t *testing.T) {
	// Our edit made on another device arrives later: the newest text wins.
	b, _, _, _ := newActionFake(t)
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "a"))
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "b"); err != nil {
		t.Fatal(err)
	}
	ev := msgEvent(actDM, actOwn, "e1", true, t0, editMessage(types.NewJID("555", types.DefaultUserServer), "m1", text("c"), t0))
	b.handleEvent(&events.Message{Info: ev.Info, Message: ev.Message})
	if m, _ := b.st().Message(actDM, "m1"); m.Text != "c" || !m.Edited {
		t.Fatalf("after incoming edit %+v", m)
	}
}

func TestEditMessageStoreAndContextErrors(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "x"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.EditMessage(ctx, actDM, "m1", "y"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "y"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("broken store: %v", err)
	}
	if len(sends.all()) != 0 {
		t.Fatal("sent with a broken store")
	}
}
