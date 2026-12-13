package view

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestEditWindowConstant(t *testing.T) {
	if EditWindow != 15*time.Minute {
		t.Fatal("window")
	}
}

func TestCanEdit(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	own := model.Message{ID: "1", FromMe: true, Kind: model.KindText, Text: "hi", At: now.Add(-time.Minute), Status: model.StatusSent}
	dir := model.Chat{Kind: model.ChatDirect}
	grp := model.Chat{Kind: model.ChatGroup}
	with := func(f func(*model.Message)) model.Message { m := own; f(&m); return m }
	cases := []struct {
		name string
		m    model.Message
		chat model.Chat
		want bool
	}{
		{"own text direct", own, dir, true},
		{"own text group", own, grp, true},
		{"read", with(func(m *model.Message) { m.Status = model.StatusRead }), dir, true},
		{"14:59", with(func(m *model.Message) { m.At = now.Add(-(EditWindow - time.Second)) }), dir, true},
		{"exactly 15 min", with(func(m *model.Message) { m.At = now.Add(-EditWindow) }), dir, false},
		{"15:01", with(func(m *model.Message) { m.At = now.Add(-EditWindow - time.Second) }), dir, false},
		{"future clock skew", with(func(m *model.Message) { m.At = now.Add(time.Hour) }), dir, true},
		{"not own", with(func(m *model.Message) { m.FromMe = false }), dir, false},
		{"pending", with(func(m *model.Message) { m.Status = model.StatusPending }), dir, false},
		{"failed", with(func(m *model.Message) { m.Status = model.StatusFailed }), dir, false},
		{"deleted flag", with(func(m *model.Message) { m.Deleted = true }), dir, false},
		{"deleted kind", with(func(m *model.Message) { m.Kind = model.KindDeleted }), dir, false},
		{"notice", with(func(m *model.Message) { m.Kind = model.KindPinNotice }), dir, false},
		{"forwarded", with(func(m *model.Message) { m.Forwarded = true }), dir, false},
		{"forwarded by score", with(func(m *model.Message) { m.ForwardingScore = 2 }), dir, false},
		{"blank text", with(func(m *model.Message) { m.Text = "  \n" }), dir, false},
		{"image with caption", with(func(m *model.Message) { m.Kind = model.KindImage }), dir, true},
		{"video with caption", with(func(m *model.Message) { m.Kind = model.KindVideo }), dir, true},
		{"document with caption", with(func(m *model.Message) { m.Kind = model.KindDocument }), dir, true},
		{"image without caption", with(func(m *model.Message) { m.Kind, m.Text = model.KindImage, "" }), dir, false},
		{"audio", with(func(m *model.Message) { m.Kind = model.KindAudio }), dir, false},
		{"sticker", with(func(m *model.Message) { m.Kind = model.KindSticker }), dir, false},
		{"poll", with(func(m *model.Message) { m.Kind = model.KindPoll }), dir, false},
		{"contact", with(func(m *model.Message) { m.Kind = model.KindContact }), dir, false},
		{"location", with(func(m *model.Message) { m.Kind = model.KindLocation }), dir, false},
		{"unsupported", with(func(m *model.Message) { m.Kind = model.KindUnsupported }), dir, false},
		{"view once", with(func(m *model.Message) { m.Kind, m.ViewOnce = model.KindImage, true }), dir, false},
		{"newsletter", own, model.Chat{Kind: model.ChatNewsletter}, false},
		{"broadcast", own, model.Chat{Kind: model.ChatBroadcast}, false},
		{"community", own, model.Chat{Kind: model.ChatCommunity}, false},
		{"edited before", with(func(m *model.Message) { m.Edited = true }), dir, true},
	}
	for _, c := range cases {
		if got := CanEdit(c.m, c.chat, false, now); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestEditMarkup(t *testing.T) {
	cases := []struct {
		name string
		m    model.Message
		want string
	}{
		{"plain", model.Message{Text: "hello"}, "hello"},
		{"bold", model.Message{Text: "a b", Entities: []model.Entity{{Type: textfmt.Bold, Offset: 2, Length: 1}}}, "a *b*"},
		{"mention keeps token", model.Message{Text: "hi @919800000001",
			Entities: []model.Entity{{Type: textfmt.Mention, Offset: 3, Length: 13, Data: "919800000001@s.whatsapp.net"}}}, "hi @919800000001"},
		{"deleted", model.Message{Text: "x", Deleted: true}, ""},
	}
	for _, c := range cases {
		if got := EditMarkup(c.m); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	long := strings.Repeat("é", 40000)
	if got := EditMarkup(model.Message{Text: long}); got != long {
		t.Fatal("long text changed")
	}
}
