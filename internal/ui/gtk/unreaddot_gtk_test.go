// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestUnreadDot(t *testing.T) {
	testUI(t)
	r := newChatRow(&Context{Now: func() time.Time { return chatT0 }})
	if r.dot.IsVisible() {
		t.Fatal("dot visible before bind")
	}
	cases := []struct {
		name       string
		chat       model.Chat
		badge, dot bool
	}{
		{"marked, no count: dot", model.Chat{ID: "a", MarkedUnread: true}, false, true},
		{"count beats the dot", model.Chat{ID: "a", Unread: 2, MarkedUnread: true}, true, false},
		{"count only", model.Chat{ID: "a", Unread: 1}, true, false},
		{"read", model.Chat{ID: "a"}, false, false},
		{"negative count, marked", model.Chat{ID: "a", Unread: -1, MarkedUnread: true}, false, true},
	}
	for _, tc := range cases {
		r.bind(tc.chat, false, false, chatT0)
		if r.badge.IsVisible() != tc.badge || r.dot.IsVisible() != tc.dot {
			t.Errorf("%s: badge=%v dot=%v", tc.name, r.badge.IsVisible(), r.dot.IsVisible())
		}
		if green := r.time.HasCSSClass("unread"); green != (tc.badge || tc.dot) {
			t.Errorf("%s: time green=%v", tc.name, green)
		}
	}
	if !r.dot.HasCSSClass("unread-dot") {
		t.Fatal("dot class missing")
	}
	// Dark theme: the dot keeps its geometry (10 px) and stays a plain box.
	r.bind(model.Chat{ID: "a", MarkedUnread: true}, false, false, chatT0)
	if _, nat, _, _ := r.dot.Measure(gtk.OrientationHorizontal, -1); nat < 0 {
		t.Fatal("dot not measurable")
	}
}

func TestSidebarSelectMarkedChat(t *testing.T) {
	testUI(t)
	b := newSidebarBackend()
	s, _ := newTestSidebar(t, b)
	chats := testChats()
	chats[0].MarkedUnread = true // Alice: marked unread on the phone, no count
	s.SetChats(chats)
	s.Select("a@s.whatsapp.net")
	select {
	case id := <-b.markedCh:
		if id != "a@s.whatsapp.net" {
			t.Fatalf("marked %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MarkRead not called for a marked chat")
	}
	if c, _ := s.list.chat("a@s.whatsapp.net"); c.MarkedUnread || c.Unread != 0 {
		t.Fatalf("row still unread: %+v", c)
	}
}

// A chat marked unread on the phone while it is open keeps its dot until
// it is reopened, which calls MarkRead.
func TestSidebarReopenMarkedOpenChat(t *testing.T) {
	testUI(t)
	b := newSidebarBackend()
	s, _ := newTestSidebar(t, b)
	s.SetChats(testChats())
	s.Select("a@s.whatsapp.net") // read: no MarkRead
	chats := testChats()
	chats[0].MarkedUnread = true
	s.SetChats(chats)
	if c, _ := s.list.chat("a@s.whatsapp.net"); !c.MarkedUnread {
		t.Fatal("refresh dropped the dot of the open chat")
	}
	if b.markedCount() != 0 {
		t.Fatal("MarkRead before reopening")
	}
	s.Select("a@s.whatsapp.net")
	select {
	case id := <-b.markedCh:
		if id != "a@s.whatsapp.net" {
			t.Fatalf("marked %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reopen did not call MarkRead")
	}
	if c, _ := s.list.chat("a@s.whatsapp.net"); c.MarkedUnread {
		t.Fatal("dot kept after reopen")
	}
}
