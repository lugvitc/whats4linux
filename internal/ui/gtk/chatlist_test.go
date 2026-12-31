package gtkui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var chatT0 = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func testChats() []model.Chat {
	return []model.Chat{
		{ID: "a@s.whatsapp.net", Name: "Alice", LastAt: chatT0.Add(-1 * time.Minute)},
		{ID: "b@s.whatsapp.net", Name: "Bob", LastAt: chatT0.Add(-2 * time.Minute), Unread: 3},
		{ID: "p@s.whatsapp.net", Name: "Pinned Pat", LastAt: chatT0.Add(-9 * time.Hour), Pinned: true},
		{ID: "g@g.us", Name: "Group", Kind: model.ChatGroup, LastAt: chatT0.Add(-3 * time.Minute)},
		{ID: "c@s.whatsapp.net", Name: "Carol", LastAt: chatT0.Add(-4 * time.Minute), LastFromMe: true, LastStatus: model.StatusSent},
	}
}

// applySplice mirrors gtk.StringList.Splice on a Go slice.
func applySplice(cur []string, sp listSplice) []string {
	out := append([]string(nil), cur[:sp.pos]...)
	out = append(out, sp.added...)
	return append(out, cur[sp.pos+sp.removed:]...)
}

// fakeStringList tracks what the GTK StringList would contain.
type fakeStringList struct {
	ids []string
}

func (m *fakeStringList) sync(t *testing.T, l *chatList) listSplice {
	t.Helper()
	sp := l.diff()
	if sp.pos < 0 || sp.removed < 0 || sp.pos+sp.removed > len(m.ids) {
		t.Fatalf("invalid splice %+v on %d rows", sp, len(m.ids))
	}
	m.ids = applySplice(m.ids, sp)
	if want := l.visible(); !sameIDs(m.ids, want) {
		t.Fatalf("model %v != visible %v", m.ids, want)
	}
	return sp
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestChatListSetSortsPinnedFirst(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	want := []string{"p@s.whatsapp.net", "a@s.whatsapp.net", "b@s.whatsapp.net", "g@g.us", "c@s.whatsapp.net"}
	if got := l.visible(); !reflect.DeepEqual(got, want) {
		t.Fatalf("visible = %v, want %v", got, want)
	}
}

func TestChatListArchivedUnreadChatCount(t *testing.T) {
	l := newChatList()
	l.set([]model.Chat{
		{ID: "archive-a", Archived: true, Unread: 2},
		{ID: "archive-b", Archived: true, Unread: 3},
		{ID: "archive-read", Archived: true},
		{ID: "main", Unread: 5},
	})
	if got := l.archivedUnreadChatCount(); got != 2 {
		t.Fatalf("archived unread chat count = %d, want 2", got)
	}
}

func TestChatListInitialDiffAddsAll(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	sp := m.sync(t, l)
	if sp.pos != 0 || sp.removed != 0 || len(sp.added) != 5 {
		t.Fatalf("splice = %+v", sp)
	}
	if sp := m.sync(t, l); !sp.empty() {
		t.Fatalf("second diff without changes = %+v, want empty", sp)
	}
}

func TestChatListDiffEmptyLists(t *testing.T) {
	l := newChatList()
	var m fakeStringList
	if sp := m.sync(t, l); !sp.empty() {
		t.Fatalf("empty → empty splice = %+v", sp)
	}
	l.set(nil)
	if sp := m.sync(t, l); !sp.empty() {
		t.Fatalf("nil set splice = %+v", sp)
	}
}

func TestChatListStatusChangeRebindsOnlyThatRow(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)
	l.apply(model.Event{Type: model.EventMessageStatus, ChatID: "c@s.whatsapp.net", NewStatus: model.StatusRead})
	sp := m.sync(t, l)
	if sp.pos != 4 || sp.removed != 1 || !reflect.DeepEqual(sp.added, []string{"c@s.whatsapp.net"}) {
		t.Fatalf("splice = %+v", sp)
	}
	if c, _ := l.chat("c@s.whatsapp.net"); c.LastStatus != model.StatusRead {
		t.Fatalf("status = %v", c.LastStatus)
	}
}

func TestChatListMutedRebindsOnlyThatRow(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)
	if !l.apply(model.Event{Type: model.EventChatMuted, ChatID: "g@g.us", Muted: true}) {
		t.Fatal("apply muted reported no change")
	}
	sp := m.sync(t, l)
	if sp.pos != 3 || sp.removed != 1 || len(sp.added) != 1 {
		t.Fatalf("splice = %+v", sp)
	}
	if c, _ := l.chat("g@g.us"); !c.Muted {
		t.Fatal("not muted")
	}
}

// A mute event carrying the chat (the backend's) sets the mute end; a
// later unmute clears it.
func TestChatListMutedCarriesEnd(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	until := chatT0.Add(8 * time.Hour)
	l.apply(model.Event{Type: model.EventChatMuted, ChatID: "g@g.us", Muted: true,
		Chat: &model.Chat{ID: "g@g.us", Muted: true, MutedUntil: until}})
	if c, _ := l.chat("g@g.us"); !c.Muted || !c.MutedUntil.Equal(until) {
		t.Fatalf("timed mute %+v", c)
	}
	l.apply(model.Event{Type: model.EventChatMuted, ChatID: "g@g.us", Muted: false,
		Chat: &model.Chat{ID: "g@g.us", MutedUntil: until}})
	if c, _ := l.chat("g@g.us"); c.Muted || !c.MutedUntil.IsZero() {
		t.Fatalf("unmute %+v", c)
	}
}

func TestChatListUnknownChatEventsAreHarmless(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)
	l.apply(model.Event{Type: model.EventChatMuted, ChatID: "nope", Muted: true})
	l.apply(model.Event{Type: model.EventMessageStatus, ChatID: "nope", NewStatus: model.StatusRead})
	if sp := m.sync(t, l); !sp.empty() {
		t.Fatalf("splice = %+v", sp)
	}
}

func TestChatListIgnoredEvents(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	for _, ev := range []model.Event{
		{Type: model.EventChatListRefresh},
		{Type: model.EventQR, QR: "x"},
		{Type: model.EventStatus, Status: model.LoginLoggedIn},
		{Type: model.EventNewMessage},                            // nil message
		{Type: model.EventNewMessage, Message: &model.Message{}}, // no chat ID
	} {
		if l.apply(ev) {
			t.Errorf("apply(%+v) reported a change", ev)
		}
	}
}

func TestChatListNewMessageMovesChatToTopBelowPinned(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)
	l.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{
		ID: "m1", ChatID: "c@s.whatsapp.net", SenderName: "Carol", Text: "hi", At: chatT0,
	}})
	want := []string{"p@s.whatsapp.net", "c@s.whatsapp.net", "a@s.whatsapp.net", "b@s.whatsapp.net", "g@g.us"}
	if got := l.visible(); !reflect.DeepEqual(got, want) {
		t.Fatalf("visible = %v", got)
	}
	sp := m.sync(t, l)
	if sp.pos != 1 { // pinned row untouched
		t.Fatalf("splice = %+v", sp)
	}
	c, _ := l.chat("c@s.whatsapp.net")
	if c.Unread != 1 || c.LastMessage != "hi" {
		t.Fatalf("chat = %+v", c)
	}
}

func TestChatListNewMessageForOpenChatKeepsUnreadZero(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.selectChat("a@s.whatsapp.net")
	l.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "m", ChatID: "a@s.whatsapp.net", At: chatT0}})
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 0 {
		t.Fatalf("open chat unread = %d", c.Unread)
	}
}

func TestChatListNewMessageCreatesUnknownChat(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{
		ID: "m", ChatID: "new@s.whatsapp.net", SenderName: "Newton", Text: "hello", At: chatT0,
	}})
	c, ok := l.chat("new@s.whatsapp.net")
	if !ok || c.Name != "Newton" || c.Unread != 1 {
		t.Fatalf("chat = %+v, %v", c, ok)
	}
}

func TestNewChatName(t *testing.T) {
	for _, tc := range []struct {
		m    model.Message
		want string
	}{
		{model.Message{ChatID: "1@s.whatsapp.net", SenderName: "Ann"}, "Ann"},
		{model.Message{ChatID: "1@s.whatsapp.net", SenderName: "Ann", FromMe: true}, "1"},
		{model.Message{ChatID: "1@s.whatsapp.net"}, "1"},
		{model.Message{ChatID: "99@g.us", SenderName: "Ann"}, "99"},
		{model.Message{ChatID: "noat", SenderName: ""}, "noat"},
	} {
		if got := newChatName(tc.m); got != tc.want {
			t.Errorf("newChatName(%+v) = %q, want %q", tc.m, got, tc.want)
		}
	}
}

func TestChatListSelectClearsUnreadAndRebindsOldAndNew(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)

	c, ok := l.selectChat("b@s.whatsapp.net")
	if !ok || c.Unread != 0 || c.ID != "b@s.whatsapp.net" {
		t.Fatalf("selectChat = %+v, %v", c, ok)
	}
	sp := m.sync(t, l)
	if sp.pos != 2 || sp.removed != 1 {
		t.Fatalf("select splice = %+v", sp)
	}

	l.selectChat("c@s.whatsapp.net")
	sp = m.sync(t, l)
	// Old (pos 2) and new (pos 4) selection both rebind.
	if sp.pos != 2 || sp.removed != 3 {
		t.Fatalf("reselect splice = %+v", sp)
	}
	if l.selected != "c@s.whatsapp.net" {
		t.Fatalf("selected = %q", l.selected)
	}
}

func TestChatListSelectUnknownIsIgnored(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.selectChat("a@s.whatsapp.net")
	if _, ok := l.selectChat("missing"); ok {
		t.Fatal("unknown chat selected")
	}
	if _, ok := l.selectChat(""); ok {
		t.Fatal("empty ID selected")
	}
	if l.selected != "a@s.whatsapp.net" {
		t.Fatalf("selection changed to %q", l.selected)
	}
}

func TestChatListSearchFiltersLive(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)

	l.setQuery("CAR")
	m.sync(t, l)
	if !reflect.DeepEqual(m.ids, []string{"c@s.whatsapp.net"}) {
		t.Fatalf("ids = %v", m.ids)
	}
	l.setQuery("zzz")
	m.sync(t, l)
	if len(m.ids) != 0 {
		t.Fatalf("ids = %v", m.ids)
	}
	l.setQuery("")
	m.sync(t, l)
	if len(m.ids) != 5 {
		t.Fatalf("ids = %v", m.ids)
	}
}

func TestChatListSearchUnicodeAndLongQuery(t *testing.T) {
	l := newChatList()
	l.set([]model.Chat{
		{ID: "1@s", Name: "Mehmet Yılmaz"},
		{ID: "2@s", Name: "अनन्या शर्मा"},
		{ID: "3@s", Name: strings.Repeat("x", 60)},
	})
	var m fakeStringList
	for q, want := range map[string]int{
		"yıl":                    1,
		"शर्मा":                  1,
		strings.Repeat("x", 60):  1,
		strings.Repeat("x", 61):  0,
		strings.Repeat("🙂", 500): 0,
	} {
		l.setQuery(q)
		m.sync(t, l)
		if len(m.ids) != want {
			t.Errorf("query %q: %d rows, want %d", q, len(m.ids), want)
		}
	}
}

func TestChatListSetReplacesAndDedupes(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)

	dup := []model.Chat{
		{ID: "x@s", Name: "X", LastAt: chatT0},
		{ID: "x@s", Name: "X again", LastAt: chatT0.Add(-time.Hour)},
		{ID: "a@s.whatsapp.net", Name: "Alice", LastAt: chatT0.Add(-1 * time.Minute)},
	}
	l.set(dup)
	m.sync(t, l)
	if !reflect.DeepEqual(m.ids, []string{"x@s", "a@s.whatsapp.net"}) {
		t.Fatalf("ids = %v", m.ids)
	}
	if c, _ := l.chat("x@s"); c.Name != "X" {
		t.Fatalf("first duplicate should win, got %q", c.Name)
	}
}

func TestChatListSetIsolatedFromCaller(t *testing.T) {
	in := testChats()
	l := newChatList()
	l.set(in)
	in[0].Name = "mutated"
	if c, _ := l.chat("a@s.whatsapp.net"); c.Name != "Alice" {
		t.Fatalf("list aliased caller slice: %q", c.Name)
	}
}

func TestChatListHidesArchived(t *testing.T) {
	l := newChatList()
	chats := testChats()
	chats[0].Archived = true // Alice
	l.set(chats)
	var m fakeStringList
	m.sync(t, l)
	for _, id := range m.ids {
		if id == "a@s.whatsapp.net" {
			t.Fatalf("archived chat shown: %v", m.ids)
		}
	}
	if len(m.ids) != 4 {
		t.Fatalf("ids = %v", m.ids)
	}
	// WhatsApp's search finds archived chats too (TestChatListSearchIncludesArchived).
	l.setQuery("alice")
	m.sync(t, l)
	if want := []string{"a@s.whatsapp.net"}; !sameIDs(m.ids, want) {
		t.Fatalf("archived chat not found by search: %v", m.ids)
	}
	// Un-archiving on refresh brings it back.
	l.setQuery("")
	l.set(testChats())
	m.sync(t, l)
	if len(m.ids) != 5 {
		t.Fatalf("ids after unarchive = %v", m.ids)
	}
}

func TestChatListSetKeepsSelectedChatRead(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.selectChat("b@s.whatsapp.net")
	// A refresh from the backend still reports unread for the open chat.
	l.set(testChats())
	if c, _ := l.chat("b@s.whatsapp.net"); c.Unread != 0 {
		t.Fatalf("selected chat unread after refresh = %d", c.Unread)
	}
	// Other chats keep their counts.
	l.selectChat("a@s.whatsapp.net")
	l.set(testChats())
	if c, _ := l.chat("b@s.whatsapp.net"); c.Unread != 3 {
		t.Fatalf("unselected chat unread = %d, want 3", c.Unread)
	}
}

func TestChatListPosition(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	if l.position("a@s.whatsapp.net") != -1 {
		t.Fatal("position before diff should be -1")
	}
	l.diff()
	if got := l.position("a@s.whatsapp.net"); got != 1 {
		t.Fatalf("position = %d", got)
	}
	if got := l.position("missing"); got != -1 {
		t.Fatalf("missing position = %d", got)
	}
}

func TestChatListRandomizedDiffKeepsModelInSync(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	var m fakeStringList
	m.sync(t, l)
	ids := []string{"a@s.whatsapp.net", "b@s.whatsapp.net", "p@s.whatsapp.net", "g@g.us", "c@s.whatsapp.net", "z@s.whatsapp.net"}
	queries := []string{"", "a", "o", "zz", "group"}
	for i := 0; i < 300; i++ {
		id := ids[i%len(ids)]
		switch i % 5 {
		case 0:
			l.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{
				ID: "m", ChatID: id, SenderName: "S", At: chatT0.Add(time.Duration(i) * time.Second),
			}})
		case 1:
			l.apply(model.Event{Type: model.EventChatMuted, ChatID: id, Muted: i%2 == 0})
		case 2:
			l.selectChat(id)
		case 3:
			l.setQuery(queries[i%len(queries)])
		case 4:
			l.apply(model.Event{Type: model.EventMessageStatus, ChatID: id, NewStatus: model.StatusRead})
		}
		m.sync(t, l)
	}
}

// One rule for the open chat: a refresh (set) or an update (apply) zeroes
// its count but keeps the marked-unread dot; only selecting it (which
// calls MarkRead) clears the dot.
func TestOpenChatKeepsMarkUntilRead(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	if _, ok := l.selectChat("a@s.whatsapp.net"); !ok {
		t.Fatal("select")
	}
	marked := testChats()
	marked[0].MarkedUnread, marked[0].Unread = true, 2 // marked on the phone while open
	l.set(marked)
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 0 || !c.MarkedUnread {
		t.Fatalf("after refresh: %+v", c)
	}
	upd := marked[0]
	upd.Unread = 4
	l.apply(model.Event{Type: model.EventChatUpdate, Chat: &upd})
	if c, _ := l.chat("a@s.whatsapp.net"); c.Unread != 0 || !c.MarkedUnread {
		t.Fatalf("after update: %+v", c)
	}
	// Reopening it reads it.
	if c, _ := l.selectChat("a@s.whatsapp.net"); c.MarkedUnread || c.Unread != 0 {
		t.Fatalf("after select: %+v", c)
	}
}

// Real account (2026-12-13): searching for an archived chat said "No chats
// match your search". Like WhatsApp, the main list's search also finds
// archived chats, after the other matches (each group in list order);
// the archived view's search keeps to archived chats, and an empty query
// keeps them out of the main list.
func TestChatListSearchIncludesArchived(t *testing.T) {
	chats := testChats()
	chats[0].Archived = true // Alice
	chats[4].Archived = true // Carol
	l := newChatList()
	l.set(chats)
	var m fakeStringList
	m.sync(t, l)
	l.setQuery("a") // Alice, Pinned Pat, Carol (not Bob, not Group)
	m.sync(t, l)
	if want := []string{"p@s.whatsapp.net", "a@s.whatsapp.net", "c@s.whatsapp.net"}; !sameIDs(m.ids, want) {
		t.Fatalf("main search %v, want %v", m.ids, want)
	}
	if !l.archivedTag(l.byID["a@s.whatsapp.net"]) || l.archivedTag(l.byID["p@s.whatsapp.net"]) {
		t.Fatal("archived tag in the main list")
	}
	// The same rows in the archived view are rebound (no tag there).
	l.setArchivedView(true)
	sp := m.sync(t, l)
	if want := []string{"a@s.whatsapp.net", "c@s.whatsapp.net"}; !sameIDs(m.ids, want) {
		t.Fatalf("archived search %v", m.ids)
	}
	if sp.removed != 3 || len(sp.added) != 2 {
		t.Fatalf("view switch kept bound rows: %+v", sp)
	}
	if l.archivedTag(l.byID["a@s.whatsapp.net"]) {
		t.Fatal("archived tag in the archived view")
	}
	l.setArchivedView(false)
	l.setQuery("")
	m.sync(t, l)
	if want := []string{"p@s.whatsapp.net", "b@s.whatsapp.net", "g@g.us"}; !sameIDs(m.ids, want) {
		t.Fatalf("main list %v", m.ids)
	}
	// No match at all stays empty.
	l.setQuery("zzz")
	m.sync(t, l)
	if len(m.ids) != 0 {
		t.Fatalf("no-match search %v", m.ids)
	}
}

// Status updates and channel posts arrive as plain new messages too; they
// have their own tabs and must never add a row to the chat list.
func TestChatListIgnoresStatusAndChannelMessages(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	before := len(l.chats)
	for _, id := range []string{model.StatusBroadcastJID, "1203630@newsletter", "42@broadcast"} {
		l.apply(model.Event{Type: model.EventNewMessage, ChatID: id, Message: &model.Message{
			ID: "s-" + id, ChatID: id, SenderID: "b@s.whatsapp.net", Text: "story", At: chatT0,
		}})
		l.apply(model.Event{Type: model.EventChatUpdate, ChatID: id, Chat: &model.Chat{ID: id, Kind: model.ChatBroadcast, LastAt: chatT0}})
		if _, ok := l.chat(id); ok {
			t.Fatalf("%s got a chat-list row", id)
		}
	}
	if len(l.chats) != before {
		t.Fatalf("chat list grew from %d to %d", before, len(l.chats))
	}
}

func TestChatListDropsStrayStatusRow(t *testing.T) {
	l := newChatList()
	l.set(append(testChats(), model.Chat{ID: model.StatusBroadcastJID, Name: "status", LastAt: chatT0}))
	if !l.apply(model.Event{Type: model.EventChatUpdate, ChatID: model.StatusBroadcastJID, Chat: &model.Chat{ID: model.StatusBroadcastJID, Kind: model.ChatBroadcast}}) {
		t.Fatal("update of a stray status row reported no change")
	}
	if _, ok := l.chat(model.StatusBroadcastJID); ok {
		t.Fatal("stray status row kept")
	}
	if l.apply(model.Event{Type: model.EventChatUpdate, ChatID: model.StatusBroadcastJID, Chat: &model.Chat{ID: model.StatusBroadcastJID, Kind: model.ChatBroadcast}}) {
		t.Fatal("update of an absent status row reported a change")
	}
}
