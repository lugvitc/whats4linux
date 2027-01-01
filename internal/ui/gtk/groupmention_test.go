package gtkui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// groupQueryBackend knows some names and records every question about a
// group that WhatsApp would have to answer.
type groupQueryBackend struct {
	liveBackend
	qmu     sync.Mutex
	queries []string
}

func (b *groupQueryBackend) GroupDetails(_ context.Context, jid string) (model.GroupInfo, error) {
	b.qmu.Lock()
	defer b.qmu.Unlock()
	b.queries = append(b.queries, jid)
	return model.GroupInfo{}, model.ErrNotFound
}

func (b *groupQueryBackend) LeaveGroup(context.Context, string) error { return nil }

// newGroupMentionHarness is a chat controller with a chat list, no GTK.
func newGroupMentionHarness(t *testing.T, b model.Backend, chats ...model.Chat) (*harness, *Sidebar) {
	t.Helper()
	h, _ := newLiveHarness(t, b)
	s := &Sidebar{c: h.k.c, typing: map[string]*view.TypingState{}, unread: newUnreadMemory()}
	s.sidebarPage = &sidebarPage{owner: s, list: newChatList()}
	s.list.set(chats)
	h.k.c.host().sidebar, h.k.c.host().chat = s, &ChatView{ctl: h.k}
	return h, s
}

func TestGroupMentionNameSources(t *testing.T) {
	const (
		listed  = "120363000000000021@g.us"
		year    = "120363000000000022@g.us"
		old     = "46700000001-1500000000@g.us"
		noName  = "120363000000000023@g.us"
		stored  = "120363000000000024@g.us"
		unknown = "120363000000000025@g.us"
	)
	b := &groupQueryBackend{liveBackend: liveBackend{names: map[string]string{stored: " Parents 7B "}}}
	group := func(id, name string) model.Chat { return model.Chat{ID: id, Name: name, Kind: model.ChatGroup} }
	h, s := newGroupMentionHarness(t, b, group(listed, " Book club "), group(year, "2024"), group(old, "Old friends"),
		group(noName, "120363000000000023"))

	// The chat list answers at once, for the bubbles and the list alike.
	for jid, want := range map[string]string{listed: "Book club", year: "2024", old: "Old friends", noName: "", stored: "", unknown: ""} {
		if !view.MentionGroup(jid) {
			continue // not a group mention for the parser
		}
		for from, name := range map[string]view.NameFunc{"bubble": h.k.nameOf, "list": s.mentionName} {
			if got, ok := name(jid); got != want || ok != (want != "") {
				t.Errorf("%s: %s = %q %v, want %q", from, jid, got, ok, want)
			}
		}
	}
	// A group that isn't listed (no messages yet, a community) is in the store.
	h.pump(2) // the name, then the restyle
	if got, ok := h.k.nameOf(stored); !ok || got != "Parents 7B" || h.s.renames != 1 {
		t.Errorf("stored group %q %v, restyles %d", got, ok, h.s.renames)
	}
	// A new name counts at once, and another account knows none of them.
	s.list.set([]model.Chat{group(listed, "Readers"), group(stored, "Parents 8B")})
	for jid, want := range map[string]string{listed: "Readers", stored: "Parents 8B"} {
		if got, _ := h.k.nameOf(jid); got != want {
			t.Errorf("renamed %s = %q, want %q", jid, got, want)
		}
	}
	s.list.reset()
	h.k.close()
	b.rmu.Lock()
	b.names = nil
	b.rmu.Unlock()
	for _, jid := range []string{listed, stored} {
		if got, ok := h.k.nameOf(jid); ok {
			t.Errorf("after the logout %s = %q", jid, got)
		}
	}
	h.noPending()
	if len(b.queries) != 0 {
		t.Errorf("asked WhatsApp about %v", b.queries)
	}
}

// Anybody can send a text full of made-up group IDs: it costs one look into
// our own store for each, however often it is drawn, and no query.
func TestGroupMentionsNeverQuery(t *testing.T) {
	b := &groupQueryBackend{}
	h, s := newGroupMentionHarness(t, b)
	var text strings.Builder
	for i := range 300 {
		fmt.Fprintf(&text, "@%d@g.us ", 120363000000000000+i)
	}
	for range 5 {
		for _, name := range []view.NameFunc{h.k.nameOf, s.mentionName, searchNames(context.Background(), nil, b)} {
			view.RichTextWithNames(text.String(), nil, name)
		}
		h.noPending()
	}
	b.rmu.Lock()
	lookups := slices.Clone(b.lookups)
	b.rmu.Unlock()
	slices.Sort(lookups)
	if len(b.queries) != 0 {
		t.Errorf("%d queries", len(b.queries))
	}
	if n := len(slices.Compact(lookups)); n != 300 {
		t.Errorf("%d groups looked up in the store, want 300", n)
	}
}

// A group's new name marks the list for a redraw of the mentions on screen;
// other changes don't.
func TestGroupRenameMarksMentions(t *testing.T) {
	const id = "120363000000000021@g.us"
	group := model.Chat{ID: id, Name: "Book club", Kind: model.ChatGroup}
	anna := model.Chat{ID: "a@s.whatsapp.net", Name: "Anna"}
	l := newChatList()
	l.set([]model.Chat{group, anna})
	if l.groupNamed {
		t.Error("the first list marks a rename") // nothing is on screen yet
	}
	group.LastMessage, anna.Name = "hi", "Anna B"
	l.set([]model.Chat{group, anna})
	if l.groupNamed {
		t.Error("a message marks a rename")
	}
	group.Name = "Readers"
	if l.apply(model.Event{Type: model.EventChatUpdate, ChatID: id, Chat: &group}); !l.groupNamed {
		t.Error("a new name is not marked")
	}
	l.groupNamed = false
	l.set([]model.Chat{group, anna, {ID: "120363000000000022@g.us", Name: "New", Kind: model.ChatGroup}})
	if !l.groupNamed {
		t.Error("a new group is not marked")
	}
}

func TestSearchSnippetGroupNames(t *testing.T) {
	const sentOnly, ours = "120363000000000031@g.us", "120363000000000032@g.us"
	b := &groupQueryBackend{liveBackend: liveBackend{names: map[string]string{ours: "2024"}}}
	msg := func(id, jid string) model.Message {
		text, ents := textfmt.Parse("lunch with @"+jid, nil)
		ents = append(ents, model.Entity{Type: textfmt.GroupName, Offset: ents[0].Offset, Length: ents[0].Length, Data: "Book club"})
		return model.Message{ID: id, Kind: model.KindText, Text: text, Entities: ents}
	}
	hits := buildSearchHits([]model.Message{msg("1", sentOnly), msg("2", ours)}, "lunch", time.Now(), searchNames(context.Background(), nil, b))
	if len(hits) != 2 || hits[0].snippet != "lunch with @Book club" || hits[1].snippet != "lunch with @2024" {
		t.Errorf("hits %+v", hits)
	}
	if len(b.queries) != 0 {
		t.Errorf("asked WhatsApp about %v", b.queries)
	}
}
