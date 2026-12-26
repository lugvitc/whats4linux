package gtkui

import (
	"fmt"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// manyChats are n chats, newest first: chat i is i minutes old.
func manyChats(n int) []model.Chat {
	out := make([]model.Chat, n)
	for i := range out {
		out[i] = model.Chat{ID: burstChat(i), Name: fmt.Sprintf("Chat %d", i), LastMessage: "old",
			LastAt: chatT0.Add(-time.Duration(i+1) * time.Minute)}
	}
	return out
}

func burstChat(i int) string { return fmt.Sprintf("%d@s.whatsapp.net", 1000+i) }

// arrival is new message n, in chat i.
func arrival(i, n int) model.Event {
	return model.Event{Type: model.EventNewMessage, Message: &model.Message{
		ID: fmt.Sprintf("m%d", n), ChatID: burstChat(i), Text: fmt.Sprintf("message %d", n),
		At: chatT0.Add(time.Duration(n) * time.Second),
	}}
}

// burstSidebar is a sidebar with n chats in a window, its rows bound.
func burstSidebar(t *testing.T, n int) (*Sidebar, *gtk.Window) {
	t.Helper()
	testUI(t)
	s, _ := newTestSidebar(t, newSidebarBackend())
	s.SetChats(manyChats(n))
	win := showInWindow(t, s.Root)
	pumpUntil(t, "rows bound", func() bool { return boundRows(s)[burstChat(0)] != nil })
	pumpFrames(t, win, 3)
	return s, win
}

// chatOnScreen reports where the row of id sits in the visible part of the
// list; ok is false when it is not shown there.
func chatOnScreen(s *Sidebar, id string) (y float64, ok bool) {
	r := boundRows(s)[id]
	if r == nil || !r.root.Mapped() {
		return 0, false
	}
	b, ok := r.root.ComputeBounds(s.view)
	if !ok {
		return 0, false
	}
	y = float64(b.Y())
	return y, y+float64(b.Height()) > 0 && y < float64(s.view.Height())
}

// One chat moving to the top rebuilds its own row, not all between.
func TestArrivalMovesOneRow(t *testing.T) {
	s, win := burstSidebar(t, 300)
	before := map[*chatRow]bool{}
	for _, r := range s.rows {
		before[r] = true
	}
	s.Apply(arrival(250, 1))
	if got := s.ids.String(0); got != burstChat(250) {
		t.Fatalf("first row %q", got)
	}
	pumpFrames(t, win, 3)
	fresh := 0
	for _, r := range s.rows {
		if !before[r] {
			fresh++
		}
	}
	if fresh > 3 {
		t.Fatalf("%d of %d rows were rebuilt for one moved chat", fresh, len(s.rows))
	}
	r := boundRows(s)[burstChat(250)]
	if r == nil || r.preview.Text() != "message 1" {
		t.Fatalf("moved row = %+v", r)
	}
	if n := s.ids.NItems(); n != 300 {
		t.Fatalf("%d rows", n)
	}
}

// At the top of the list a new message's chat appears in view, first.
func TestArrivalShowsAtTop(t *testing.T) {
	s, win := burstSidebar(t, 300)
	for n, chat := range []int{40, 250, 3} {
		s.Apply(arrival(chat, n+1))
		pumpFor(2 * arrivalGap)
		pumpFrames(t, win, 3)
		y, ok := chatOnScreen(s, burstChat(chat))
		if !ok || y < 0 {
			t.Fatalf("chat %d at y=%v, on screen %v; list scrolled to %v", chat, y, ok, s.view.VAdjustment().Value())
		}
		if v := s.view.VAdjustment().Value(); v != 0 {
			t.Fatalf("list scrolled to %v", v)
		}
	}
}

// Scrolled down, the chats being looked at stay where they are.
func TestArrivalKeepsScrolledView(t *testing.T) {
	s, win := burstSidebar(t, 300)
	s.view.VAdjustment().SetValue(4000)
	pumpFrames(t, win, 5)
	looking, at := "", 0.0
	for i := range 300 {
		if y, ok := chatOnScreen(s, burstChat(i)); ok && y >= 0 {
			looking, at = burstChat(i), y
			break
		}
	}
	if looking == "" {
		t.Fatal("no row in view")
	}
	s.Apply(arrival(290, 1)) // from below the view to above it
	pumpFrames(t, win, 5)
	if y, ok := chatOnScreen(s, looking); !ok || y != at {
		t.Fatalf("the first chat in view moved from %v to %v (on screen %v)", at, y, ok)
	}
}

// A burst (messages missed while offline) redraws the list a few times a
// second, not once per message; nothing is lost.
func TestArrivalBurstIsGrouped(t *testing.T) {
	s, _ := burstSidebar(t, 300)
	s.Apply(arrival(20, 1)) // the first shows at once
	if got := s.ids.String(0); got != burstChat(20) {
		t.Fatalf("first row %q", got)
	}
	for n := 2; n <= 400; n++ {
		s.Apply(arrival(n%60, n))
	}
	if s.ids.String(0) == burstChat(400%60) && s.arrivalTimer == 0 {
		t.Fatal("every message redrew the list")
	}
	pumpUntil(t, "the last message on top", func() bool { return s.ids.String(0) == burstChat(400%60) })
	if s.arrivalTimer != 0 {
		t.Fatal("timer left armed")
	}
	pumpUntil(t, "its row", func() bool {
		r := boundRows(s)[burstChat(400%60)]
		return r != nil && r.preview.Text() == "message 400"
	})
	if want := s.list.visible(); !sameIDs(s.list.shown, want) {
		t.Fatal("rows differ from the chats")
	}
	for _, r := range boundRows(s) {
		if c, _ := s.list.chat(r.id); r.preview.Text() != c.LastMessage {
			t.Fatalf("%s shows %q, want %q", r.id, r.preview.Text(), c.LastMessage)
		}
	}
	// Quiet again: the next message shows at once.
	pumpFor(2 * arrivalGap)
	s.Apply(arrival(5, 500))
	if got := s.ids.String(0); got != burstChat(5) {
		t.Fatalf("after the burst: first row %q", got)
	}
}

// What the user does redraws at once and takes the waiting changes along.
func TestArrivalBurstThenUserAction(t *testing.T) {
	s, _ := burstSidebar(t, 100)
	s.Apply(arrival(20, 1))
	s.Apply(arrival(30, 2))
	if s.arrivalTimer == 0 {
		t.Fatal("second message of a burst not held")
	}
	s.Select(burstChat(30))
	if s.arrivalTimer != 0 {
		t.Fatal("timer left armed after a full redraw")
	}
	if got := s.ids.String(0); got != burstChat(30) {
		t.Fatalf("first row %q", got)
	}
	// Logging out leaves nothing waiting.
	s.Apply(arrival(40, 3))
	s.Apply(arrival(41, 4))
	s.Reset()
	if s.arrivalTimer != 0 || s.ids.NItems() != 0 {
		t.Fatalf("after a reset: timer %d, %d rows", s.arrivalTimer, s.ids.NItems())
	}
	pumpFor(2 * arrivalGap)
	if s.ids.NItems() != 0 {
		t.Fatal("rows came back after a reset")
	}
}

// The open archive takes part: its list and the inbox under it both follow.
func TestArrivalBurstInArchive(t *testing.T) {
	testUI(t)
	s, _ := newTestSidebar(t, newSidebarBackend())
	chats := manyChats(20)
	for i := 10; i < 20; i++ {
		chats[i].Archived = true
	}
	s.SetChats(chats)
	s.ShowArchived(true)
	pumpFor(2 * arrivalGap)
	s.Apply(arrival(15, 1))
	s.Apply(arrival(16, 2))
	s.Apply(arrival(4, 3))
	pumpUntil(t, "both lists", func() bool {
		return s.archive.ids.String(0) == burstChat(16) && s.inbox.ids.String(0) == burstChat(4)
	})
}

// A night asleep: the first message of the morning refreshes the time of
// every row in view, also of those that keep their place.
func TestArrivalOnANewDay(t *testing.T) {
	testUI(t)
	s, _ := newTestSidebar(t, newSidebarBackend())
	now := chatT0
	s.c.Now = func() time.Time { return now }
	s.SetChats(manyChats(20))
	showInWindow(t, s.Root)
	pumpUntil(t, "rows bound", func() bool { return boundRows(s)[burstChat(0)] != nil })
	today := boundRows(s)[burstChat(0)].time.Text()

	now = now.Add(24 * time.Hour)
	s.Apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{
		ID: "m", ChatID: burstChat(15), Text: "good morning", At: now}})
	first, _ := s.list.chat(burstChat(0))
	want := view.ChatTimeLabel(first.LastAt, now)
	if want == today {
		t.Fatalf("the label %q does not tell the days apart", want)
	}
	if got := boundRows(s)[burstChat(0)].time.Text(); got != want {
		t.Fatalf("yesterday's chat says %q, want %q", got, want)
	}
}

// A chat opened while the list is out of view (Communities) or just before
// a message arrives is in view afterwards, wherever it is in the list.
func TestArrivalKeepsOpenedChatInView(t *testing.T) {
	testUI(t)
	s, _ := newTestSidebar(t, newSidebarBackend())
	s.SetChats(manyChats(300))
	pages := gtk.NewStack()
	pages.AddNamed(s.Root, "chats")
	pages.AddNamed(gtk.NewLabel("communities"), "other")
	win := showInWindow(t, pages)
	pumpFrames(t, win, 3)
	inView := func(what, id string) {
		t.Helper()
		pumpFrames(t, win, 5)
		if y, ok := chatOnScreen(s, id); !ok || y < 0 {
			t.Fatalf("%s: at y=%v, on screen %v", what, y, ok)
		}
	}

	pages.SetVisibleChildName("other")
	pumpFrames(t, win, 3)
	s.Select(burstChat(200))
	s.Apply(arrival(100, 1))
	pumpFor(2 * arrivalGap)
	s.Apply(arrival(110, 2))
	pages.SetVisibleChildName("chats")
	inView("opened while hidden", burstChat(200))

	// Now that it was seen, the top is the top again.
	s.view.ScrollTo(0, gtk.ListScrollNone, nil)
	pumpFor(2 * arrivalGap)
	pumpFrames(t, win, 3)
	s.Apply(arrival(250, 3))
	inView("message at the top", burstChat(250))

	pumpFor(2 * arrivalGap)
	s.Select(burstChat(220))
	s.Apply(arrival(120, 4)) // before the list was drawn again
	inView("opened just before", burstChat(220))

	s.view.ScrollTo(0, gtk.ListScrollNone, nil)
	pumpFor(2 * arrivalGap)
	pumpFrames(t, win, 3)
	s.Select(s.ids.String(3)) // in view already
	s.Apply(arrival(260, 5))
	inView("message while opening a chat near the top", burstChat(260))
}
