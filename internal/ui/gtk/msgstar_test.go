package gtkui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// starBackend is a message-actions backend that stars.
type starBackend struct{ menuActionsBackend }

func (starBackend) StarMessage(context.Context, string, string, bool) error { return nil }
func (starBackend) StarredMessages(context.Context, string) ([]model.Message, error) {
	return nil, nil
}

func TestStarVisible(t *testing.T) {
	now := menuT0
	m := model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: "hi", Status: model.StatusRead, At: menuT0}
	h, _ := menuHost(menuActionsBackend{}, &now)
	if starVisible(MessageActionCtx{Host: h, Msg: m}, true) || starrerOf(nil) != nil {
		t.Fatal("star without a starrer")
	}
	h2, _ := menuHost(starBackend{}, &now)
	a := MessageActionCtx{Host: h2, Msg: m}
	if !starVisible(a, true) || starVisible(a, false) {
		t.Fatal("unstarred: Star only")
	}
	a.Msg.Starred = true
	if starVisible(a, true) || !starVisible(a, false) {
		t.Fatal("starred: Unstar only")
	}
	// A deleted starred message can still be unstarred, not starred.
	a.Msg.Deleted, a.Msg.Starred = true, false
	if starVisible(a, true) {
		t.Fatal("deleted starrable")
	}
	for name, f := range map[string]func(*model.Message){
		"notice":  func(m *model.Message) { m.Kind = model.KindPinNotice },
		"deleted": func(m *model.Message) { m.Kind = model.KindDeleted },
		"pending": func(m *model.Message) { m.FromMe, m.Status = true, model.StatusPending },
		"failed":  func(m *model.Message) { m.FromMe, m.Status = true, model.StatusFailed },
	} {
		x := m
		f(&x)
		if canStar(x) {
			t.Errorf("%s starrable", name)
		}
	}
	if !canStar(m) {
		t.Fatal("plain message not starrable")
	}
}

func TestStarTexts(t *testing.T) {
	if starErrorText(true, fmt.Errorf("x: %w", model.ErrNotAllowed)) != "This message can't be starred" ||
		starErrorText(true, fmt.Errorf("boom")) != "Couldn't star the message" ||
		starErrorText(false, fmt.Errorf("boom")) != "Couldn't unstar the message" {
		t.Fatal("error texts")
	}
	if starredTimeT("Yesterday") != "Yesterday" || starredTimeT("10:00") != "10:00" {
		t.Fatal("time label")
	}
	bold := model.Message{Kind: model.KindText, Text: "a b", Entities: []model.Entity{{Type: textfmt.Bold, Offset: 2, Length: 1}}}
	if got := starredSnippetText(bold); got != "a b" {
		t.Fatalf("snippet %q", got)
	}
	if got := starredSnippetText(model.Message{Kind: model.KindImage}); got != "📷 Photo" {
		t.Fatalf("photo snippet %q", got)
	}
	long := starredSnippetText(model.Message{Kind: model.KindText, Text: strings.Repeat("é", 1000)})
	if len(long) > starredSnippet+len("…") || !strings.HasSuffix(long, "…") {
		t.Fatalf("long snippet %d bytes", len(long))
	}
}

func TestStarredWho(t *testing.T) {
	now := menuT0
	h, _ := menuHost(starBackend{}, &now)
	names := map[string]string{"g@g.us": "Team", "a@s.whatsapp.net": "Alice"}
	cases := []struct {
		m        model.Message
		withChat bool
		want     string
	}{
		{model.Message{FromMe: true, ChatID: "g@g.us"}, false, "You"},
		{model.Message{FromMe: true, ChatID: "g@g.us"}, true, "You ▸ Team"},
		{model.Message{SenderID: "b@s.whatsapp.net", SenderName: "Bob", ChatID: "g@g.us"}, true, "Bob ▸ Team"},
		{model.Message{SenderID: "a@s.whatsapp.net", SenderName: "Alice", ChatID: "a@s.whatsapp.net"}, true, "Alice"},
		{model.Message{SenderID: "919800030001@s.whatsapp.net", ChatID: "x@g.us"}, false, jidFallbackName("919800030001@s.whatsapp.net")},
		{model.Message{SenderID: "b@s.whatsapp.net", SenderName: "Bob", ChatID: "x@g.us"}, true, "Bob ▸ " + jidFallbackName("x@g.us")},
	}
	for _, c := range cases {
		if got := starredWho(h, c.m, c.withChat, names); got != c.want {
			t.Errorf("%+v: %q, want %q", c.m, got, c.want)
		}
	}
	if openStarredPage(nil) != nil {
		t.Fatal("page without host")
	}
	if newStarredInfoSection(nil, model.Chat{ID: "c"}, nil) != nil || newStarredInfoSection(h, model.Chat{}, nil) != nil {
		t.Fatal("info section without host or chat")
	}
	h3, _ := menuHost(menuActionsBackend{}, &now)
	if newStarredInfoSection(h3, model.Chat{ID: "c"}, nil) != nil {
		t.Fatal("info section without a starrer")
	}
	refreshStarredLists(h, model.Event{Type: model.EventMessageUpdate})
}

func TestStarredListRelevant(t *testing.T) {
	listed := model.Message{ID: "a", ChatID: "c1", Starred: true}
	l := &starredList{chatID: "c1", msgs: []model.Message{listed}}
	upd := func(m model.Message) model.Event {
		return model.Event{Type: model.EventMessageUpdate, ChatID: m.ChatID, Message: &m}
	}
	cases := []struct {
		name string
		ev   model.Event
		want bool
	}{
		{"other chat", upd(model.Message{ID: "x", ChatID: "c2", Starred: true}), false},
		{"newly starred", upd(model.Message{ID: "b", ChatID: "c1", Starred: true}), true},
		{"unstarred", upd(model.Message{ID: "a", ChatID: "c1"}), true},
		{"still starred", upd(listed), false},
		{"starred and edited", upd(model.Message{ID: "a", ChatID: "c1", Starred: true, Edited: true}), true},
		{"unrelated unstarred", upd(model.Message{ID: "z", ChatID: "c1"}), false},
		{"update without message", model.Event{Type: model.EventMessageUpdate, ChatID: "c1"}, false},
		{"removed listed", model.Event{Type: model.EventMessageRemoved, ChatID: "c1", MessageIDs: []string{"q", "a"}}, true},
		{"deleted other", model.Event{Type: model.EventMessageDeleted, ChatID: "c1", MessageIDs: []string{"q"}}, false},
		{"other type", model.Event{Type: model.EventTyping, ChatID: "c1"}, false},
	}
	for _, c := range cases {
		if got := l.relevant(c.ev); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// The every-chat list follows every chat.
	all := &starredList{msgs: []model.Message{listed}}
	if !all.relevant(upd(model.Message{ID: "x", ChatID: "c2", Starred: true})) {
		t.Fatal("global list ignored another chat")
	}
	s := &starredInfoSection{}
	s.Refresh()
	s.Close()
	s.open() // no nav: nothing
}
