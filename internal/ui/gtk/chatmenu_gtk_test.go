// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// menuCall is one recorded chat-state backend call.
type menuCall struct {
	op, chatID string
	on         bool
	until      time.Time
}

// menuBackend adds the chat-state API (and optionally timed mutes) to
// sidebarBackend.
type menuBackend struct {
	*sidebarBackend
	mu    sync.Mutex
	calls []menuCall
	err   error
	gate  chan struct{} // when set, calls block until it is closed
}

func newMenuBackend() *menuBackend { return &menuBackend{sidebarBackend: newSidebarBackend()} }

func (b *menuBackend) record(c menuCall) error {
	b.mu.Lock()
	gate, err := b.gate, b.err
	b.calls = append(b.calls, c)
	b.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return err
}

func (b *menuBackend) ToggleChatPin(_ context.Context, id string, on bool) error {
	return b.record(menuCall{op: "pin", chatID: id, on: on})
}
func (b *menuBackend) ToggleChatArchive(_ context.Context, id string, on bool) error {
	return b.record(menuCall{op: "archive", chatID: id, on: on})
}
func (b *menuBackend) ToggleChatMute(_ context.Context, id string, on bool) error {
	return b.record(menuCall{op: "mute", chatID: id, on: on})
}

func (b *menuBackend) lastCall() menuCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.calls) == 0 {
		return menuCall{}
	}
	return b.calls[len(b.calls)-1]
}

// timedBackend also supports MuteChatFor.
type timedBackend struct{ *menuBackend }

func (b timedBackend) MuteChatFor(_ context.Context, id string, until time.Time) error {
	return b.record(menuCall{op: "mutefor", chatID: id, on: true, until: until})
}

// shownSidebar puts the sidebar in a window and waits until every row is
// bound. The returned cleanup destroys the window.
func shownSidebar(t *testing.T, s *Sidebar, rows int) func() {
	t.Helper()
	// A grabbing (autohide) popup needs the serial of a real input event;
	// without one Wayland compositors may never configure it.
	s.menu.popover.SetAutohide(false)
	win := gtk.NewWindow()
	win.SetDefaultSize(380, 700)
	win.SetChild(s.Root)
	win.Present()
	if !iterate(func() bool { return len(boundRows(s)) == rows }) {
		t.Fatalf("bound rows = %d, want %d", len(boundRows(s)), rows)
	}
	// Let the compositor map the window (a popup needs a mapped parent).
	settle := time.Now().Add(300 * time.Millisecond)
	iterate(func() bool { return time.Now().After(settle) })
	return func() {
		win.Destroy()
		for i := 0; i < 10; i++ {
			glib.MainContextDefault().Iteration(false)
		}
	}
}

func iterate(cond func() bool) bool {
	ctx := glib.MainContextDefault()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() && time.Now().Before(deadline) {
		ctx.Iteration(false)
		time.Sleep(time.Millisecond)
	}
	return cond()
}

func boundRows(s *Sidebar) map[string]*chatRow {
	out := map[string]*chatRow{}
	for _, r := range s.rows {
		if r.id != "" && s.list.position(r.id) >= 0 {
			out[r.id] = r
		}
	}
	return out
}

func activate(t *testing.T, s *Sidebar, action string) {
	t.Helper()
	if !gtk.BaseWidget(s.Root).ActivateAction(chatMenuGroup+"."+action, nil) {
		t.Fatalf("action %s not found", action)
	}
}

func TestChatMenuPinArchiveMute(t *testing.T) {
	testUI(t)
	b := timedBackend{newMenuBackend()}
	s, q := newTestSidebar(t, b)
	q.runOne(t) // Self
	chats := testChats()
	chats[3].Unread = 2
	s.SetChats(chats)
	defer shownSidebar(t, s, 5)()

	if !s.OpenMenu("g@g.us") || !s.menu.popover.IsVisible() || s.menu.chatID != "g@g.us" {
		t.Fatal("menu did not open")
	}
	if gio.BaseMenuModel(s.menu.popover.MenuModel()).NItems() != 3 {
		t.Fatalf("menu items = %d", gio.BaseMenuModel(s.menu.popover.MenuModel()).NItems())
	}

	// Pin: optimistic move to the top, then the backend call.
	activate(t, s, actPin)
	if s.ids.String(0) != "g@g.us" {
		t.Fatalf("pinned group not first: %q", s.ids.String(0))
	}
	q.runOne(t)
	if c := b.lastCall(); c != (menuCall{op: "pin", chatID: "g@g.us", on: true}) {
		t.Fatalf("call %+v", c)
	}

	// Archive: gone from the main list, the Archived entry appears.
	activate(t, s, actArchive)
	if s.list.position("g@g.us") >= 0 || !s.archivedEntry.IsVisible() || s.archivedCount.Text() != "1" {
		t.Fatalf("archive: pos=%d entry=%v count=%q", s.list.position("g@g.us"), s.archivedEntry.IsVisible(), s.archivedCount.Text())
	}
	q.runOne(t)
	if c := b.lastCall(); c.op != "archive" || !c.on {
		t.Fatalf("call %+v", c)
	}
	group, _ := s.list.chat("g@g.us")
	group.Unread = 0
	s.list.apply(model.Event{Type: model.EventChatUpdate, Chat: &group})
	s.refresh()
	if !s.archivedEntry.IsVisible() || s.archivedCount.IsVisible() {
		t.Fatalf("zero unread: entry=%v count=%v", s.archivedEntry.IsVisible(), s.archivedCount.IsVisible())
	}

	// Mute for 8 hours, 1 week, forever; unmute.
	s.menu.chatID = "a@s.whatsapp.net"
	activate(t, s, "mute-8h")
	if c, _ := s.list.chat("a@s.whatsapp.net"); !c.Muted || !c.MutedUntil.Equal(chatT0.Add(8*time.Hour)) {
		t.Fatalf("8h mute %+v", c)
	}
	q.runOne(t)
	if c := b.lastCall(); c != (menuCall{op: "mutefor", chatID: "a@s.whatsapp.net", on: true, until: chatT0.Add(8 * time.Hour)}) {
		t.Fatalf("call %+v", c)
	}
	activate(t, s, "mute-1w")
	q.runOne(t)
	if c := b.lastCall(); !c.until.Equal(chatT0.Add(7 * 24 * time.Hour)) {
		t.Fatalf("call %+v", c)
	}
	activate(t, s, "mute-always")
	q.runOne(t)
	if c := b.lastCall(); c != (menuCall{op: "mute", chatID: "a@s.whatsapp.net", on: true}) {
		t.Fatalf("call %+v", c)
	}
	if !iterate(func() bool { r := boundRows(s)["a@s.whatsapp.net"]; return r != nil && r.muted.IsVisible() }) {
		t.Fatal("muted bell not shown")
	}
	activate(t, s, actUnmute)
	q.runOne(t)
	if c, _ := s.list.chat("a@s.whatsapp.net"); c.Muted || b.lastCall().on {
		t.Fatalf("unmute %+v %+v", c, b.lastCall())
	}

	// Actions for a chat that vanished do nothing.
	s.menu.chatID = "gone@s.whatsapp.net"
	n := len(b.calls)
	activate(t, s, actPin)
	activate(t, s, actArchive)
	activate(t, s, "mute-8h")
	s.menu.chatID = ""
	activate(t, s, actPin)
	if len(b.calls) != n {
		t.Fatal("backend called for unknown chat")
	}
	if s.OpenMenu("gone@s.whatsapp.net") {
		t.Fatal("menu opened for unknown chat")
	}
}

func TestChatMenuRollback(t *testing.T) {
	testUI(t)
	b := newMenuBackend() // no timed mutes
	b.err = errors.New("offline")
	s, q := newTestSidebar(t, b)
	q.runOne(t)
	var toasts []string
	s.c.Toast = func(text string) { toasts = append(toasts, text) }
	s.SetChats(testChats())

	s.menu.chatID = "b@s.whatsapp.net"
	activate(t, s, actPin)
	if c, _ := s.list.chat("b@s.whatsapp.net"); !c.Pinned {
		t.Fatal("not pinned optimistically")
	}
	q.runOne(t)
	if c, _ := s.list.chat("b@s.whatsapp.net"); c.Pinned || len(toasts) != 1 || toasts[0] != failPin {
		t.Fatalf("pin not rolled back: %+v %q", c, toasts)
	}
	activate(t, s, actArchive)
	q.runOne(t)
	if c, _ := s.list.chat("b@s.whatsapp.net"); c.Archived || s.list.position("b@s.whatsapp.net") < 0 || toasts[1] != failArchive {
		t.Fatalf("archive not rolled back: %+v %q", c, toasts)
	}
	activate(t, s, "mute-always")
	q.runOne(t)
	if c, _ := s.list.chat("b@s.whatsapp.net"); c.Muted || toasts[2] != failMute {
		t.Fatalf("mute not rolled back: %+v %q", c, toasts)
	}
	// Timed mutes are refused without MuteChatFor.
	activate(t, s, "mute-8h")
	if c, _ := s.list.chat("b@s.whatsapp.net"); c.Muted {
		t.Fatal("timed mute applied without backend support")
	}

	// A failure superseded by a newer change of the same field keeps the
	// newer state (the newer call decides).
	b.mu.Lock()
	b.gate = make(chan struct{})
	gate := b.gate
	b.mu.Unlock()
	activate(t, s, actPin) // pin (fails)
	activate(t, s, actPin) // unpin (fails too, but is the newest)
	close(gate)
	q.runOne(t)
	q.runOne(t)
	if c, _ := s.list.chat("b@s.whatsapp.net"); c.Pinned {
		t.Fatalf("newest change rolled back to the wrong state: %+v", c)
	}
	if len(toasts) != 5 {
		t.Fatalf("toasts %q", toasts)
	}
}

func TestChatMenuCancelledContextIsQuiet(t *testing.T) {
	testUI(t)
	b := newMenuBackend()
	b.err = context.Canceled
	s, q := newTestSidebar(t, b)
	q.runOne(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.c.Ctx = ctx
	toasts := 0
	s.c.Toast = func(string) { toasts++ }
	s.SetChats(testChats())
	s.menu.chatID = "b@s.whatsapp.net"
	activate(t, s, actPin)
	q.runOne(t)
	if toasts != 0 {
		t.Fatal("toast after shutdown")
	}
}

func TestChatMenuNeedsBackendSupport(t *testing.T) {
	testUI(t)
	s, q := newTestSidebar(t, newSidebarBackend()) // no chat-state API
	q.runOne(t)
	s.SetChats(testChats())
	defer shownSidebar(t, s, 5)()
	if s.OpenMenu("a@s.whatsapp.net") {
		t.Fatal("menu opened without backend support")
	}
	s.menu.chatID = "a@s.whatsapp.net"
	activate(t, s, actPin)
	activate(t, s, actArchive)
	activate(t, s, actUnmute)
	if c, _ := s.list.chat("a@s.whatsapp.net"); c.Pinned || c.Archived {
		t.Fatal("state changed without backend support")
	}
	if s.openMenuAt(nil, 0, 0) || s.openMenuAt(&chatRow{}, 0, 0) {
		t.Fatal("menu for unbound row")
	}
}

func TestChatMenuKeyboard(t *testing.T) {
	testUI(t)
	b := timedBackend{newMenuBackend()}
	s, q := newTestSidebar(t, b)
	q.runOne(t)
	s.SetChats(testChats())
	defer shownSidebar(t, s, 5)()

	if s.openMenuForFocused() {
		t.Fatal("menu opened with no focused row")
	}
	r := boundRows(s)["c@s.whatsapp.net"]
	parent := gtk.BaseWidget(r.root).Parent()
	if parent == nil || !gtk.BaseWidget(parent).GrabFocus() {
		t.Skip("cannot focus a list row on this display")
	}
	if !s.openMenuForFocused() || s.menu.chatID != "c@s.whatsapp.net" {
		t.Fatalf("keyboard menu for %q", s.menu.chatID)
	}
	s.menu.popover.Popdown()
}

func TestSidebarArchivedView(t *testing.T) {
	testUI(t)
	b := timedBackend{newMenuBackend()}
	s, q := newTestSidebar(t, b)
	q.runOne(t)
	chats := testChats()
	chats[0].Archived = true // Alice
	chats[1].Archived = true // Bob
	s.SetChats(chats)
	defer shownSidebar(t, s, 3)()

	if !s.archivedEntry.IsVisible() || s.archive != nil || s.archivedCount.Text() != "1" {
		t.Fatal("archived entry not shown")
	}
	s.archivedEntry.Emit("clicked")
	// The entry stays in the inbox page, under the archive drawer.
	if !s.Archived() || s.ids.NItems() != 2 || s.drawer.VisibleChildName() != sidebarArchive || !s.archivedHeader.IsAncestor(s.archive.root) {
		t.Fatalf("archived view: on=%v rows=%d", s.Archived(), s.ids.NItems())
	}
	if s.ids.String(0) != "a@s.whatsapp.net" {
		t.Fatalf("archived order %q", s.ids.String(0))
	}
	s.ShowArchived(true) // no-op
	if !iterate(func() bool { return len(boundRows(s)) == 2 }) {
		t.Fatal("archived rows not bound")
	}

	// The menu offers Unarchive there.
	if !s.OpenMenu("b@s.whatsapp.net") {
		t.Fatal("menu in archived view")
	}
	s.menu.popover.Popdown()

	// Search with no match in the archive shows the no-match text.
	s.search.SetText("zzz")
	if s.body.VisibleChildName() != sidebarEmpty || s.empty.Text() != emptyNoMatches {
		t.Fatalf("archived no-match = %q", s.empty.Text())
	}
	s.search.SetText("")

	// Unarchiving the last chat leaves the archived view (React).
	s.menu.chatID = "a@s.whatsapp.net"
	activate(t, s, actArchive)
	q.runOne(t)
	if !s.Archived() || s.archivedCount.Text() != "1" {
		t.Fatal("left the archive too early")
	}
	s.menu.chatID = "b@s.whatsapp.net"
	activate(t, s, actArchive)
	q.runOne(t)
	if s.Archived() || s.archivedEntry.IsVisible() || s.drawer.VisibleChildName() != sidebarList || s.ids.NItems() != 5 {
		t.Fatalf("still archived: on=%v rows=%d", s.Archived(), s.ids.NItems())
	}
	s.ShowArchived(true) // nothing archived: ignored
	if s.Archived() {
		t.Fatal("opened an empty archive")
	}

	// A remote archive (EventChatUpdate) brings the entry back; Escape and
	// the back button leave the archived view.
	c, _ := s.list.chat("g@g.us")
	c.Archived = true
	s.Apply(model.Event{Type: model.EventChatUpdate, Chat: &c})
	if !s.archivedEntry.IsVisible() || s.archivedCount.IsVisible() {
		t.Fatal("entry after remote archive")
	}
	s.ShowArchived(true)
	if !s.Archived() {
		t.Fatal("archived view")
	}
	s.archivedHeader.Emit("clicked")
	if s.Archived() {
		t.Fatal("archived header did not return to chats")
	}
	s.ShowArchived(true)
	s.ShowArchived(false)
	s.ShowArchived(false) // no-op
	if s.Archived() {
		t.Fatal("ShowArchived(false)")
	}
}

func TestSidebarEscapeLeavesArchive(t *testing.T) {
	testUI(t)
	s, q := newTestSidebar(t, newMenuBackend())
	q.runOne(t)
	chats := testChats()
	chats[0].Archived = true
	s.SetChats(chats)
	defer shownSidebar(t, s, 4)()

	escape := s.escape
	if escape() {
		t.Fatal("Escape handled outside the archive")
	}
	s.ShowArchived(true)
	if !escape() || s.Archived() {
		t.Fatal("Escape did not leave the archive")
	}
}

func TestSidebarRefreshAvatar(t *testing.T) {
	testUI(t)
	s, q := newTestSidebar(t, newMenuBackend())
	q.runOne(t) // Self → selfJID
	s.SetChats(testChats())
	defer shownSidebar(t, s, 5)()

	r := boundRows(s)["b@s.whatsapp.net"]
	other := boundRows(s)["a@s.whatsapp.net"]
	gen, otherGen, selfGen := r.avatar.gen, other.avatar.gen, s.self.gen
	s.RefreshAvatar("b@s.whatsapp.net")
	if r.avatar.gen == gen || other.avatar.gen != otherGen || r.avatar.id != "b@s.whatsapp.net" || r.avatar.name != "Bob" {
		t.Fatal("row avatar not reloaded (or the wrong one)")
	}
	s.RefreshAvatar("me@s.whatsapp.net")
	q.runOne(t) // the self profile fetch posts back and reloads the picture
	q.runOne(t)
	if s.self.gen == selfGen || s.self.name != "Aarav Mehta" {
		t.Fatal("self avatar not reloaded")
	}
	gen = r.avatar.gen
	s.RefreshAvatar("")
	s.RefreshAvatar("nobody@s.whatsapp.net")
	if r.avatar.gen != gen {
		t.Fatal("unrelated refresh reloaded a row")
	}
}

// The push name arrives after the first self fetch: the picture-update event
// for our own JID must reload the name too, not just the picture.
func TestSidebarRefreshAvatarSelfReloadsName(t *testing.T) {
	testUI(t)
	b := newMenuBackend()
	s, q := newTestSidebar(t, b)
	q.runOne(t)
	s.SetChats(testChats())
	defer shownSidebar(t, s, 5)()

	b.selfName = "Renamed Me"
	s.RefreshAvatar("me@s.whatsapp.net")
	// The avatar reload and the profile fetch both post; order is not fixed.
	for i := 0; i < 2; i++ {
		q.runOne(t)
	}
	if s.selfName != "Renamed Me" || s.self.name != "Renamed Me" {
		t.Fatalf("self name not refreshed: %q / %q", s.selfName, s.self.name)
	}
}

// Every bound chat-list row carries an accessible label for screen readers.
func TestSidebarRowsHaveAccessibleLabels(t *testing.T) {
	testUI(t)
	s, q := newTestSidebar(t, newMenuBackend())
	q.runOne(t)
	s.SetChats(testChats())
	defer shownSidebar(t, s, 5)()

	rows := boundRows(s)
	if len(rows) == 0 {
		t.Fatal("no bound rows")
	}
	for id, r := range rows {
		chat, _ := s.list.chat(id)
		if r.item == nil || r.a11y == "" || !strings.HasPrefix(r.a11y, chat.Name) || r.item.AccessibleLabel() != r.a11y {
			t.Errorf("row %s: label %q item %q", id, r.a11y, r.item.AccessibleLabel())
		}
	}
}
