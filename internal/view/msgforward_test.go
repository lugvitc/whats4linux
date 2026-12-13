package view

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCanForward(t *testing.T) {
	base := model.Message{ID: "1", Kind: model.KindText, Text: "hi", Status: model.StatusRead}
	with := func(f func(*model.Message)) model.Message { m := base; f(&m); return m }
	cases := []struct {
		name string
		m    model.Message
		want bool
	}{
		{"text", base, true},
		{"own sent", with(func(m *model.Message) { m.FromMe, m.Status = true, model.StatusSent }), true},
		{"own pending", with(func(m *model.Message) { m.FromMe, m.Status = true, model.StatusPending }), false},
		{"own failed", with(func(m *model.Message) { m.FromMe, m.Status = true, model.StatusFailed }), false},
		{"blank text", with(func(m *model.Message) { m.Text = " " }), false},
		{"deleted", with(func(m *model.Message) { m.Deleted = true }), false},
		{"deleted kind", with(func(m *model.Message) { m.Kind = model.KindDeleted }), false},
		{"notice", with(func(m *model.Message) { m.Kind = model.KindPinNotice }), false},
		{"view once", with(func(m *model.Message) { m.Kind, m.ViewOnce = model.KindImage, true }), false},
		{"image", with(func(m *model.Message) { m.Kind, m.Text = model.KindImage, "" }), true},
		{"video", with(func(m *model.Message) { m.Kind = model.KindVideo }), true},
		{"audio", with(func(m *model.Message) { m.Kind = model.KindAudio }), true},
		{"document", with(func(m *model.Message) { m.Kind = model.KindDocument }), true},
		{"sticker", with(func(m *model.Message) { m.Kind = model.KindSticker }), true},
		{"poll", with(func(m *model.Message) { m.Kind = model.KindPoll }), false},
		{"contact", with(func(m *model.Message) { m.Kind = model.KindContact }), false},
		{"location", with(func(m *model.Message) { m.Kind = model.KindLocation }), false},
		{"unsupported", with(func(m *model.Message) { m.Kind = model.KindUnsupported }), false},
		{"forwarded many", with(func(m *model.Message) { m.Forwarded, m.ForwardingScore = true, 9 }), true},
	}
	for _, c := range cases {
		if got := CanForward(c.m); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestForwardedLabel(t *testing.T) {
	cases := []struct {
		m    model.Message
		want string
	}{
		{model.Message{}, ""},
		{model.Message{Forwarded: true}, "Forwarded"},
		{model.Message{Forwarded: true, ForwardingScore: 1}, "Forwarded"},
		{model.Message{Forwarded: true, ForwardingScore: 4}, "Forwarded"},
		{model.Message{Forwarded: true, ForwardingScore: 5}, "Forwarded many times"},
		{model.Message{Forwarded: true, ForwardingScore: 127}, "Forwarded many times"},
		{model.Message{ForwardingScore: 2}, "Forwarded"},
		{model.Message{Forwarded: true, Deleted: true}, ""},
		{model.Message{Forwarded: true, Kind: model.KindDeleted}, ""},
	}
	for _, c := range cases {
		if got := ForwardedLabel(c.m); got != c.want {
			t.Errorf("%+v: %q", c.m, got)
		}
	}
	if ForwardLimit(model.Message{ForwardingScore: 4}) != model.MaxForwardChats || ForwardLimit(model.Message{ForwardingScore: 5}) != 1 {
		t.Fatal("forward limit")
	}
}
