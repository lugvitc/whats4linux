package backend

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestLiveTimelineNoticesAreQuiet(t *testing.T) {
	b, notifications := newTestBackend(t)
	b.SetWindowFocused(false)
	call := &waE2E.Message{CallLogMesssage: &waE2E.CallLogMessage{
		CallOutcome: waE2E.CallLogMessage_MISSED.Enum(), IsVideo: proto.Bool(true),
	}}
	keep := &waE2E.Message{KeepInChatMessage: &waE2E.KeepInChatMessage{
		KeepType: waE2E.KeepType_KEEP_FOR_ALL.Enum(),
	}}
	for range 2 {
		b.handleEvent(msgEvent(dm, dm, "call", false, t0, call))
		b.handleEvent(msgEvent(dm, dm, "keep", false, t0.Add(time.Second), keep))
	}
	waitTasks(b)
	if got := ofType(drain(b), model.EventNewMessage); len(got) != 2 || got[0].Message.Kind != model.KindCall ||
		got[1].Message.Kind != model.KindGroupNotice {
		t.Fatalf("unexpected replay events: %+v", got)
	}
	c := mustChat(t, b, dm)
	if c.Unread != 0 || c.LastKind != model.KindCall || c.LastMessage != "Missed video call\nClick to call back" || notifications.count() != 0 {
		t.Fatalf("chat %+v, notifications %d", c, notifications.count())
	}
}

func TestHistoryNoticeIdentityAndContent(t *testing.T) {
	b, _ := newTestBackend(t)
	web := &waWeb.WebMessageInfo{Key: mkey("notice"), MessageTimestamp: proto.Uint64(uint64(t0.Unix())),
		MessageStubType: waWeb.WebMessageInfo_CHANGE_EPHEMERAL_SETTING.Enum(), MessageStubParameters: []string{"0"}}
	web.Key.FromMe = proto.Bool(true)
	j := jid("111:4@lid")
	m, ok := b.historyNotice(j, web)
	if !ok || m.ChatID != "999@s.whatsapp.net" || m.Text != "You turned off disappearing messages" {
		t.Fatalf("wrong actor or chat: %+v", m)
	}
	web.Message = text("message body")
	if _, ok := b.historyNotice(j, web); ok {
		t.Fatal("a stub would hide the message body")
	}
}

func TestGroupNoticeNameDoesNotExposeLID(t *testing.T) {
	b, _ := newTestBackend(t)
	b.lids = newFakeLIDs("111", "999", "333", "444")
	for _, tc := range []struct{ jid, want string }{
		{"111@lid", "Nine Nine"},
		{"333@lid", "+444"},
		{"555@s.whatsapp.net", "Five"},
		{"444@s.whatsapp.net", "+444"},
		{"222@lid", "Someone"},
	} {
		if got := b.groupNoticeName(jid(tc.jid)); got != tc.want {
			t.Errorf("groupNoticeName(%s) = %q, want %q", tc.jid, got, tc.want)
		}
	}
	b.contacts = fakeContacts{"222@lid": {PushName: "LID Contact"}}
	if got := b.groupNoticeName(jid("222@lid")); got != "LID Contact" {
		t.Fatalf("LID contact name = %q", got)
	}
}

func TestLocalCallTimeline(t *testing.T) {
	b, _ := newTestBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	for _, tc := range []struct {
		id        string
		connected int64
		detail    string
	}{
		{"unanswered", 0, "No answer"},
		{"answered", t0.Unix() + 10, "5 seconds"},
	} {
		h.CallStarted(tc.id, dm, dm, "outgoing", "calling", t0.Unix(), false)
		h.CallEnded(tc.id, "ended", "hangup", tc.connected, t0.Unix()+15)
		m, err := b.st().Message(dm, "call-log:"+tc.id)
		if err != nil || m.Text != "Voice call\n"+tc.detail {
			t.Fatalf("%s: %+v, %v", tc.id, m, err)
		}
	}
}
