package view

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestNoticePreviewAndUnread(t *testing.T) {
	if got := Placeholder(model.KindPinNotice, ""); got != "pinned a message" {
		t.Fatalf("Placeholder = %q", got)
	}
	cases := []struct {
		chat model.Chat
		want string
	}{
		{model.Chat{Kind: model.ChatGroup, LastKind: model.KindPinNotice, LastFromMe: true, LastSender: "Ann"}, "You pinned a message"},
		{model.Chat{Kind: model.ChatGroup, LastKind: model.KindPinNotice, LastSender: "Ann"}, "Ann pinned a message"},
		{model.Chat{Kind: model.ChatGroup, LastKind: model.KindPinNotice, LastSender: "Ann\nB"}, "Ann B pinned a message"},
		{model.Chat{Kind: model.ChatGroup, LastKind: model.KindPinNotice}, "Someone pinned a message"},
		{model.Chat{Kind: model.ChatDirect, Name: "Bob", LastKind: model.KindPinNotice}, "Bob pinned a message"},
		{model.Chat{Kind: model.ChatDirect, Name: "Bob", LastKind: model.KindPinNotice, LastFromMe: true}, "You pinned a message"},
	}
	for _, tc := range cases {
		text, spans := PreviewRich(tc.chat)
		if text != tc.want || spans != nil {
			t.Errorf("PreviewRich(%+v) = %q %v, want %q", tc.chat, text, spans, tc.want)
		}
		if got := PreviewText(tc.chat); got != tc.want {
			t.Errorf("PreviewText = %q", got)
		}
	}
	// A notice updates the preview but never counts as unread.
	chats := []model.Chat{{ID: "g@g.us", Kind: model.ChatGroup, Unread: 2}}
	n := model.Message{ID: "n1", ChatID: "g@g.us", Kind: model.KindPinNotice, SenderID: "1@s.whatsapp.net", SenderName: "Ann", ReplyToID: "x"}
	out := ApplyNewMessage(chats, n, "", "")
	if out[0].Unread != 2 || out[0].LastKind != model.KindPinNotice || PreviewText(out[0]) != "Ann pinned a message" {
		t.Fatalf("after notice: %+v", out[0])
	}
	// An ordinary incoming message still counts.
	out = ApplyNewMessage(out, model.Message{ID: "m", ChatID: "g@g.us", Kind: model.KindText, Text: "hi"}, "", "")
	if out[0].Unread != 3 {
		t.Fatalf("message not counted: %d", out[0].Unread)
	}
	// Group setting rows stay in the timeline without taking the chat's
	// preview, unread count or list position.
	before := []model.Chat{{ID: "a@g.us", LastMessage: "hi", LastKind: model.KindText, Unread: 2}}
	setting := model.Message{ID: "setting", ChatID: "a@g.us", Kind: model.KindGroupNotice, Text: "Settings changed"}
	after := ApplyNewMessage(before, setting, "", "")
	if after[0].LastMessage != "hi" || after[0].Unread != 2 || after[0].LastKind != model.KindText {
		t.Fatalf("group notice moved chat: %+v", after[0])
	}
}

func TestCallPreviewHidesCallbackPrompt(t *testing.T) {
	for _, tc := range []struct{ message, want string }{
		{"Missed voice call\nClick to call back", "Missed voice call"},
		{"Video call\n2 minutes", "Video call · 2 minutes"},
	} {
		got := PreviewText(model.Chat{LastKind: model.KindCall, LastMessage: tc.message})
		if got != tc.want {
			t.Errorf("PreviewText(%q) = %q, want %q", tc.message, got, tc.want)
		}
	}
}

func TestClearUnreadClearsMark(t *testing.T) {
	chats := []model.Chat{{ID: "a", Unread: 3, MarkedUnread: true}, {ID: "b", MarkedUnread: true}}
	out := ClearUnread(chats, "a")
	if out[0].Unread != 0 || out[0].MarkedUnread || !out[1].MarkedUnread {
		t.Fatalf("ClearUnread: %+v", out)
	}
	if !chats[0].MarkedUnread || chats[0].Unread != 3 {
		t.Fatal("input mutated")
	}
	for _, tc := range []struct {
		c    model.Chat
		want bool
	}{
		{model.Chat{}, false},
		{model.Chat{Unread: 1}, true},
		{model.Chat{MarkedUnread: true}, true},
		{model.Chat{Unread: 2, MarkedUnread: true}, true},
	} {
		if got := ShowsUnread(tc.c); got != tc.want {
			t.Errorf("ShowsUnread(%+v) = %v", tc.c, got)
		}
	}
}

func TestZeroUnreadKeepsMark(t *testing.T) {
	chats := []model.Chat{{ID: "a", Unread: 3, MarkedUnread: true}}
	out := ZeroUnread(chats, "a")
	if out[0].Unread != 0 || !out[0].MarkedUnread || chats[0].Unread != 3 {
		t.Fatalf("ZeroUnread: %+v (input %+v)", out, chats)
	}
}

func TestOldCallDoesNotReplaceChatPreview(t *testing.T) {
	c := model.Chat{ID: "a", LastAt: time.Unix(12, 0), LastMessage: "newer", Unread: 2}
	rows := ApplyNewMessage([]model.Chat{c}, model.Message{ID: "call", ChatID: "a", At: time.Unix(10, 0), Kind: model.KindCall}, "", "")
	if rows[0].LastMessage != c.LastMessage || rows[0].Unread != 2 {
		t.Fatalf("old call replaced preview: %+v", rows)
	}
}
