package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestChatListChatUpdateEvent(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)

	// Pin Carol remotely: she joins the pinned block (sorted by recency).
	carol, _ := l.chat("c@s.whatsapp.net")
	carol.Pinned, carol.PinnedAt = true, chatT0
	if !l.apply(model.Event{Type: model.EventChatUpdate, ChatID: carol.ID, Chat: &carol}) {
		t.Fatal("chat update not applied")
	}
	m.sync(t, l)
	if want := []string{"c@s.whatsapp.net", "p@s.whatsapp.net", "a@s.whatsapp.net", "b@s.whatsapp.net", "g@g.us"}; !sameIDs(m.ids, want) {
		t.Fatalf("ids %v want %v", m.ids, want)
	}

	// Archive Bob remotely: gone from the main list, counted as archived.
	bob, _ := l.chat("b@s.whatsapp.net")
	bob.Archived = true
	l.apply(model.Event{Type: model.EventChatUpdate, Chat: &bob}) // ChatID taken from Chat
	m.sync(t, l)
	if l.position("b@s.whatsapp.net") >= 0 || l.archivedCount() != 1 {
		t.Fatalf("bob still shown / count %d: %v", l.archivedCount(), m.ids)
	}

	// Rename via the event's ChatID when Chat.ID is empty.
	ren := model.Chat{Name: "Alice 🌸", LastAt: chatT0.Add(-1 * time.Minute)}
	l.apply(model.Event{Type: model.EventChatUpdate, ChatID: "a@s.whatsapp.net", Chat: &ren})
	if a, _ := l.chat("a@s.whatsapp.net"); a.Name != "Alice 🌸" {
		t.Fatalf("rename: %+v", a)
	}
	sp := m.sync(t, l)
	if len(sp.added) != 1 || sp.added[0] != "a@s.whatsapp.net" {
		t.Fatalf("rename must rebind only Alice: %+v", sp)
	}

	// Malformed events are ignored.
	if l.apply(model.Event{Type: model.EventChatUpdate}) {
		t.Fatal("nil chat applied")
	}
	if l.apply(model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{Name: "x"}}) {
		t.Fatal("chat without ID applied")
	}
}

func TestChatListChatUpdateKeepsOpenChatRead(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.selectChat("b@s.whatsapp.net")
	bob, _ := l.chat("b@s.whatsapp.net")
	bob.Unread = 9
	l.apply(model.Event{Type: model.EventChatUpdate, Chat: &bob})
	if c, _ := l.chat("b@s.whatsapp.net"); c.Unread != 0 {
		t.Fatalf("open chat unread %d", c.Unread)
	}
	alice, _ := l.chat("a@s.whatsapp.net")
	alice.Unread = 2
	l.apply(model.Event{Type: model.EventChatUpdate, Chat: &alice})
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 2 {
		t.Fatalf("other chat unread %d", c.Unread)
	}
}

func TestChatListArchivedView(t *testing.T) {
	chats := testChats()
	chats[0].Archived = true // Alice
	chats[1].Archived = true // Bob
	l := newChatList()
	l.set(chats)
	var m fakeStringList
	m.sync(t, l)
	if len(m.ids) != 3 || l.archivedCount() != 2 {
		t.Fatalf("main %v count %d", m.ids, l.archivedCount())
	}

	l.setArchivedView(true)
	m.sync(t, l)
	if want := []string{"a@s.whatsapp.net", "b@s.whatsapp.net"}; !sameIDs(m.ids, want) {
		t.Fatalf("archived %v", m.ids)
	}
	// Search filters the archived list too.
	l.setQuery("bo")
	m.sync(t, l)
	if want := []string{"b@s.whatsapp.net"}; !sameIDs(m.ids, want) {
		t.Fatalf("archived search %v", m.ids)
	}
	l.setQuery("")
	// Unarchiving from the archived view removes the row there.
	l.setArchived("a@s.whatsapp.net", false)
	m.sync(t, l)
	if want := []string{"b@s.whatsapp.net"}; !sameIDs(m.ids, want) {
		t.Fatalf("after unarchive %v", m.ids)
	}
	l.setArchivedView(false)
	m.sync(t, l)
	if l.position("a@s.whatsapp.net") < 0 || l.archivedCount() != 1 {
		t.Fatalf("main after unarchive %v", m.ids)
	}
}

func TestChatListOptimisticSetters(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)

	l.setPinned("g@g.us", true, chatT0)
	m.sync(t, l)
	if m.ids[0] != "g@g.us" {
		t.Fatalf("pinned group not first: %v", m.ids)
	}
	l.setPinned("g@g.us", false, chatT0)
	if g, _ := l.chat("g@g.us"); g.Pinned || !g.PinnedAt.IsZero() {
		t.Fatalf("unpin %+v", g)
	}

	until := chatT0.Add(8 * time.Hour)
	l.setMute("a@s.whatsapp.net", true, until)
	if a, _ := l.chat("a@s.whatsapp.net"); !a.Muted || !a.MutedUntil.Equal(until) {
		t.Fatalf("mute %+v", a)
	}
	sp := m.sync(t, l)
	if len(sp.added) == 0 {
		t.Fatal("mute must rebind the row")
	}
	l.setMute("a@s.whatsapp.net", false, until)
	if a, _ := l.chat("a@s.whatsapp.net"); a.Muted || !a.MutedUntil.IsZero() {
		t.Fatalf("unmute %+v", a)
	}
}

func TestChatListOps(t *testing.T) {
	newList := func() *chatList {
		l := newChatList()
		l.set(testChats())
		return l
	}
	pinned := func(l *chatList) bool { c, _ := l.chat("a@s.whatsapp.net"); return c.Pinned }
	pin := func(l *chatList, on bool) int {
		prev, _ := l.chat("a@s.whatsapp.net")
		return l.beginOp("a@s.whatsapp.net", fieldPin,
			func() { l.setPinned("a@s.whatsapp.net", on, chatT0) },
			func() { l.setPinned("a@s.whatsapp.net", prev.Pinned, prev.PinnedAt) })
	}
	end := func(l *chatList, seq int, failed bool) bool {
		return l.endOp("a@s.whatsapp.net", fieldPin, seq, failed)
	}

	t.Run("success keeps the change", func(t *testing.T) {
		l := newList()
		s := pin(l, true)
		if !pinned(l) || end(l, s, false) || !pinned(l) || len(l.ops) != 0 {
			t.Fatal("success")
		}
	})
	t.Run("failure rolls back", func(t *testing.T) {
		l := newList()
		s := pin(l, true)
		if !end(l, s, true) || pinned(l) || len(l.ops) != 0 {
			t.Fatal("rollback")
		}
	})
	t.Run("both fail, newest first", func(t *testing.T) {
		l := newList()
		s1, s2 := pin(l, true), pin(l, false)
		if !end(l, s2, true) || !pinned(l) { // falls back to the pending pin
			t.Fatal("fallback to pending older change")
		}
		if !end(l, s1, true) || pinned(l) || len(l.ops) != 0 {
			t.Fatal("all failed: original value")
		}
	})
	t.Run("both fail, oldest first", func(t *testing.T) {
		l := newList()
		s1, s2 := pin(l, true), pin(l, false)
		if end(l, s1, true) || pinned(l) { // newer change still decides
			t.Fatal("older failure must not touch the newer change")
		}
		if !end(l, s2, true) || pinned(l) {
			t.Fatal("all failed: original value")
		}
	})
	t.Run("newest fails after older succeeded", func(t *testing.T) {
		l := newList()
		s1, s2 := pin(l, true), pin(l, false)
		end(l, s1, false)
		if !end(l, s2, true) || !pinned(l) {
			t.Fatal("must show the succeeded change")
		}
	})
	t.Run("unknown and repeated outcomes", func(t *testing.T) {
		l := newList()
		s := pin(l, true)
		if end(l, s+1, true) || l.endOp("zzz", fieldArchive, s, true) {
			t.Fatal("unknown op")
		}
		s2 := pin(l, false)
		end(l, s, false)
		if end(l, s, true) {
			t.Fatal("outcome recorded twice")
		}
		end(l, s2, false)
		if len(l.ops) != 0 {
			t.Fatalf("ops leak: %v", l.ops)
		}
	})
	t.Run("fields are independent", func(t *testing.T) {
		l := newList()
		pin(l, true)
		m := l.beginOp("a@s.whatsapp.net", fieldMute, func() {}, func() {})
		if len(l.ops) != 2 || l.endOp("a@s.whatsapp.net", fieldMute, m, true) != true || len(l.ops) != 1 {
			t.Fatal("independent chains")
		}
	})
}
