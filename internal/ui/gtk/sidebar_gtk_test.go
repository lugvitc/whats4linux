// GTK display tests. They are excluded from -race builds: the race
// detector enables checkptr, which aborts the process ("fatal error:
// checkptr: pointer arithmetic result points to invalid allocation") on
// gotk4's unsafe.Pointer(uintptr) conversions. With v0.3.1 that was its
// GObject→Go box map (github.com/KarpelesLab/weak) on every toggle ref;
// v0.4.1 dropped that map, but its generated marshalers (Object.Cast →
// marshalBox, reached e.g. from callNewGroupBox) still trip it, checked
// 2026-12-13. The code under test is not at fault; the same tests run in
// the normal `go test` pass.

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// sidebarBackend is a minimal model.Backend for Sidebar tests.
type sidebarBackend struct {
	mu       sync.Mutex
	marked   []string
	markErr  error
	selfErr  error
	selfName string // overrides the default profile name when set
	markedCh chan string
}

func newSidebarBackend() *sidebarBackend {
	return &sidebarBackend{markedCh: make(chan string, 16)}
}

func (b *sidebarBackend) Linked() bool                 { return true }
func (b *sidebarBackend) Login(context.Context) error  { return nil }
func (b *sidebarBackend) Logout(context.Context) error { return nil }
func (b *sidebarBackend) Self(context.Context) (model.Profile, error) {
	name := "Aarav Mehta"
	if b.selfName != "" {
		name = b.selfName
	}
	return model.Profile{JID: "me@s.whatsapp.net", Name: name}, b.selfErr
}
func (b *sidebarBackend) ListChats(context.Context) ([]model.Chat, error) { return nil, nil }
func (b *sidebarBackend) FetchMessages(context.Context, string, int, *model.Cursor) ([]model.Message, error) {
	return nil, nil
}
func (b *sidebarBackend) SendText(context.Context, string, string) (model.Message, error) {
	return model.Message{}, nil
}
func (b *sidebarBackend) MarkRead(_ context.Context, chatID string, _ []string) error {
	b.mu.Lock()
	b.marked = append(b.marked, chatID)
	b.mu.Unlock()
	b.markedCh <- chatID
	return b.markErr
}
func (b *sidebarBackend) AvatarPath(context.Context, string) (string, error) { return "", nil }
func (b *sidebarBackend) Events() <-chan model.Event                         { return nil }
func (b *sidebarBackend) Close() error                                       { return nil }

func (b *sidebarBackend) markedCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.marked)
}

// testUI initialises GTK on the calling (locked) thread, or skips.
func testUI(t *testing.T) {
	t.Helper()
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		t.Skip("no display")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	prevScale := uiScalePercent
	t.Cleanup(func() { uiScalePercent = prevScale })
	if !gtk.InitCheck() {
		t.Skip("gtk init failed")
	}
	requireStreamsReleased(t)
}

// postQueue collects Context.Post callbacks so the test runs them on its thread.
type postQueue chan func()

func (q postQueue) post(f func()) { q <- f }

func (q postQueue) runOne(t *testing.T) {
	t.Helper()
	select {
	case f := <-q:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a posted callback")
	}
}

func newTestSidebar(t *testing.T, b model.Backend) (*Sidebar, postQueue) {
	t.Helper()
	q := make(postQueue, 64)
	c := &Context{
		Ctx:     context.Background(),
		Backend: b,
		Now:     func() time.Time { return chatT0 },
		Dark:    func() bool { return false },
		Post:    q.post,
	}
	s := NewSidebar(c)
	s.loadSelf()
	return s, q
}

func TestSidebarWidget(t *testing.T) {
	testUI(t)
	b := newSidebarBackend()
	s, q := newTestSidebar(t, b)

	// Header self avatar appears once Backend.Self answers.
	self := gtk.BaseWidget(s.self.Root)
	if self.IsVisible() {
		t.Fatal("self avatar visible before Self answered")
	}
	q.runOne(t)
	if !self.IsVisible() || s.self.name != "Aarav Mehta" || s.self.id != "me@s.whatsapp.net" {
		t.Fatalf("self avatar = %q/%q visible=%v", s.self.id, s.self.name, self.IsVisible())
	}

	// Blank until the chats arrive: nobody knows yet whether there are any.
	for _, when := range []string{"new", "redrawn"} {
		if got := s.body.VisibleChildName(); got != sidebarEmpty || s.empty.Text() != "" {
			t.Fatalf("%s: initial body = %q %q", when, got, s.empty.Text())
		}
		s.refresh()
	}

	s.SetChats(testChats())
	if n := s.ids.NItems(); n != 5 {
		t.Fatalf("rows = %d", n)
	}
	if s.body.VisibleChildName() != sidebarList {
		t.Fatal("list not shown")
	}
	if got := s.ids.String(0); got != "p@s.whatsapp.net" {
		t.Fatalf("first row = %q, want pinned chat", got)
	}

	// Live search.
	s.search.SetText("car")
	if n := s.ids.NItems(); n != 1 || s.ids.String(0) != "c@s.whatsapp.net" {
		t.Fatalf("search rows = %d", n)
	}
	s.search.SetText("zzz")
	if s.body.VisibleChildName() != sidebarEmpty || s.empty.Text() != emptyNoMatches {
		t.Fatalf("no-match body = %q %q", s.body.VisibleChildName(), s.empty.Text())
	}
	s.search.SetText("")
	if n := s.ids.NItems(); n != 5 {
		t.Fatalf("rows after clearing search = %d", n)
	}

	// Selecting an unread chat clears it, marks it read and notifies.
	var opened []model.Chat
	s.OnSelect = func(c model.Chat) { opened = append(opened, c) }
	s.Select("b@s.whatsapp.net")
	if len(opened) != 1 || opened[0].ID != "b@s.whatsapp.net" || opened[0].Unread != 0 {
		t.Fatalf("opened = %+v", opened)
	}
	if s.selectedUnread == 0 {
		t.Fatal("unread count before selection not kept for the chat view")
	}
	select {
	case id := <-b.markedCh:
		if id != "b@s.whatsapp.net" {
			t.Fatalf("marked %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MarkRead not called")
	}
	if c, _ := s.list.chat("b@s.whatsapp.net"); c.Unread != 0 {
		t.Fatalf("unread = %d", c.Unread)
	}

	// A read chat is not marked again; unknown chats are ignored.
	s.Select("a@s.whatsapp.net")
	s.Select("missing@s.whatsapp.net")
	s.Select("")
	if len(opened) != 2 || opened[1].ID != "a@s.whatsapp.net" {
		t.Fatalf("opened = %+v", opened)
	}
	time.Sleep(50 * time.Millisecond)
	if n := b.markedCount(); n != 1 {
		t.Fatalf("MarkRead calls = %d, want 1", n)
	}

	// Events: a message from an unknown chat adds a row; mute toggles.
	s.Apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{
		ID: "n1", ChatID: "new@s.whatsapp.net", SenderName: "Newton", Text: "yo", At: chatT0,
	}})
	if n := s.ids.NItems(); n != 6 || s.ids.String(1) != "new@s.whatsapp.net" {
		t.Fatalf("rows after new chat = %d, second = %q", n, s.ids.String(1))
	}
	s.Apply(model.Event{Type: model.EventChatMuted, ChatID: "g@g.us", Muted: true})
	if c, _ := s.list.chat("g@g.us"); !c.Muted {
		t.Fatal("mute not applied")
	}
	s.Apply(model.Event{Type: model.EventChatListRefresh})
	if n := s.ids.NItems(); n != 6 {
		t.Fatalf("refresh event changed rows: %d", n)
	}

	s.SetChats(nil)
	if s.ids.NItems() != 0 || s.body.VisibleChildName() != sidebarEmpty || s.empty.Text() != emptyNoChats {
		t.Fatal("empty list not shown")
	}
	s.Reset() // the next account's chats are not known either
	if s.body.VisibleChildName() != sidebarEmpty || s.empty.Text() != "" {
		t.Fatalf("after a logout: %q", s.empty.Text())
	}
}

func TestSidebarBackendErrorsAreLogged(t *testing.T) {
	testUI(t)
	b := newSidebarBackend()
	b.selfErr = errors.New("offline")
	b.markErr = errors.New("offline")
	s, q := newTestSidebar(t, b)
	s.SetChats(testChats())
	s.Select("b@s.whatsapp.net")
	<-b.markedCh
	select {
	case f := <-q:
		t.Fatalf("unexpected post %p after Self error", f)
	case <-time.After(100 * time.Millisecond):
	}
	if gtk.BaseWidget(s.self.Root).IsVisible() {
		t.Fatal("self avatar shown after Self error")
	}
}

func TestSidebarWithoutBackend(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	s.SetChats(testChats())
	s.Select("b@s.whatsapp.net") // no backend: no MarkRead, no panic
	if s.list.selected != "b@s.whatsapp.net" {
		t.Fatal("not selected")
	}
	if s.now().IsZero() {
		t.Fatal("now() without Context.Now")
	}
}

func TestChatRowBind(t *testing.T) {
	testUI(t)
	c := &Context{Now: func() time.Time { return chatT0 }}
	r := newChatRow(c)
	if gtk.BaseWidget(r.avatar.Root).IsVisible() {
		t.Fatal("avatar visible before bind")
	}
	chat := model.Chat{
		ID: "g@g.us", Name: "Dev Team", Kind: model.ChatGroup, LastSender: "Tomasz",
		LastMessage: "line one\nline two", LastAt: chatT0.Add(-time.Hour), Unread: 128,
		Pinned: true, Muted: true,
	}
	r.bind(chat, true, false, chatT0)
	if r.name.Text() != "Dev Team" || r.time.Text() != view.Clock(chat.LastAt) {
		t.Fatalf("name/time = %q %q", r.name.Text(), r.time.Text())
	}
	if r.preview.Text() != "Tomasz: line one line two" {
		t.Fatalf("preview = %q", r.preview.Text())
	}
	if !r.badge.IsVisible() || r.badge.Text() != "99+" {
		t.Fatalf("badge = %q visible=%v", r.badge.Text(), r.badge.IsVisible())
	}
	if !r.pin.IsVisible() || !r.muted.IsVisible() {
		t.Fatal("pin/muted icons hidden")
	}
	if !r.time.HasCSSClass("unread") || !r.root.HasCSSClass("selected") {
		t.Fatal("unread/selected classes missing")
	}
	if !gtk.BaseWidget(r.avatar.Root).IsVisible() || r.avatar.id != "g@g.us" {
		t.Fatal("avatar not bound")
	}

	// Rebinding to a read, unpinned, unmuted, unselected chat clears all of it.
	r.bind(model.Chat{ID: "a@s", Name: "Alice", LastMessage: "hi"}, false, false, chatT0)
	if r.badge.IsVisible() || r.pin.IsVisible() || r.muted.IsVisible() {
		t.Fatal("stale badge/pin/muted")
	}
	if r.time.HasCSSClass("unread") || r.root.HasCSSClass("selected") {
		t.Fatal("stale classes")
	}
	if r.time.Text() != "" || r.avatar.id != "a@s" {
		t.Fatalf("time=%q avatar=%q", r.time.Text(), r.avatar.id)
	}

	// Same chat again keeps the avatar (no reload).
	gen := r.avatar.gen
	r.bind(model.Chat{ID: "a@s", Name: "Alice", Unread: 1}, false, false, chatT0)
	if r.avatar.gen != gen {
		t.Fatal("avatar reloaded for unchanged chat")
	}
}

func TestSidebarRowsBindWhenShown(t *testing.T) {
	testUI(t)
	s, _ := newTestSidebar(t, newSidebarBackend())
	s.SetChats(testChats())
	s.Select("b@s.whatsapp.net")

	win := gtk.NewWindow()
	win.SetDefaultSize(380, 600)
	win.SetChild(s.Root)
	win.Present()
	ctx := glib.MainContextDefault()
	iterateUntil := func(cond func() bool) bool {
		deadline := time.Now().Add(5 * time.Second)
		for !cond() && time.Now().Before(deadline) {
			ctx.Iteration(false)
			time.Sleep(time.Millisecond)
		}
		return cond()
	}
	bound := func() map[string]*chatRow {
		out := map[string]*chatRow{}
		for _, r := range s.rows {
			if r.avatarID != "" {
				out[r.avatarID] = r
			}
		}
		return out
	}
	if !iterateUntil(func() bool { return len(bound()) == 5 }) {
		t.Fatalf("bound rows = %d, want 5", len(bound()))
	}
	rows := bound()
	if r := rows["b@s.whatsapp.net"]; r.name.Text() != "Bob" || !r.root.HasCSSClass("selected") || r.badge.IsVisible() {
		t.Fatalf("selected row: name=%q selected=%v badge=%v", r.name.Text(), r.root.HasCSSClass("selected"), r.badge.IsVisible())
	}
	if r := rows["p@s.whatsapp.net"]; !r.pin.IsVisible() || r.root.HasCSSClass("selected") {
		t.Fatal("pinned row not bound correctly")
	}

	// A status change rebinds that row with the new value.
	s.Apply(model.Event{Type: model.EventChatMuted, ChatID: "c@s.whatsapp.net", Muted: true})
	if !iterateUntil(func() bool { r := bound()["c@s.whatsapp.net"]; return r != nil && r.muted.IsVisible() }) {
		t.Fatal("muted row not rebound")
	}

	// Activating a row selects it.
	var opened string
	s.OnSelect = func(c model.Chat) { opened = c.ID }
	s.view.Emit("activate", uint(1))
	if opened != "a@s.whatsapp.net" {
		t.Fatalf("activate opened %q", opened)
	}

	// Factory callbacks ignore objects that are not list items.
	n := len(s.rows)
	other := coreglib.InternObject(gtk.NewLabel(""))
	s.setupRow(other)
	s.bindRow(other)
	s.teardownRow(other)
	if len(s.rows) != n {
		t.Fatalf("rows %d → %d after foreign object", n, len(s.rows))
	}
	win.Destroy()
	for i := 0; i < 10; i++ {
		ctx.Iteration(false)
	}
}

func TestSidebarNilCtx(t *testing.T) {
	testUI(t)
	b := newSidebarBackend()
	q := make(postQueue, 8)
	s := NewSidebar(&Context{Backend: b, Post: q.post}) // Ctx unset
	s.loadSelf()
	q.runOne(t) // Self answered without panicking
	s.SetChats(testChats())
	s.Select("b@s.whatsapp.net")
	select {
	case <-b.markedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("MarkRead not called")
	}
}

func TestObjectWrappers(t *testing.T) {
	if listItem(nil) != nil || stringObject(nil) != nil {
		t.Fatal("nil objects must not wrap")
	}
	obj := coreglib.InternObject(gtk.NewStringObject("chat@s.whatsapp.net"))
	so := stringObject(obj)
	if so == nil || so.String() != "chat@s.whatsapp.net" {
		t.Fatal("string object not wrapped")
	}
	if listItem(obj) != nil {
		t.Fatal("string object wrapped as list item")
	}
}

func TestSidebarSelectionKeepsAvatarWidgets(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	s.SetChats(testChats())
	defer shownSidebar(t, s, 5)()
	rows := boundRows(s)
	gens := make(map[string]int, len(rows))
	for id, row := range rows {
		gens[id] = row.avatar.gen
	}

	for _, id := range []string{"b@s.whatsapp.net", "c@s.whatsapp.net", "a@s.whatsapp.net"} {
		s.Select(id)
		for chatID, row := range rows {
			if boundRows(s)[chatID] != row || row.avatar.gen != gens[chatID] {
				t.Fatalf("select %s replaced or reloaded %s's avatar", id, chatID)
			}
		}
	}

	chats := testChats()
	for i := range chats {
		if chats[i].ID == "a@s.whatsapp.net" {
			chats[i].Name = "Alice renamed"
		}
	}
	s.SetChats(chats)
	if row := boundRows(s)["a@s.whatsapp.net"]; row != rows["a@s.whatsapp.net"] || row.avatar.gen != gens["a@s.whatsapp.net"] {
		t.Fatal("name update replaced or reloaded the avatar")
	}
}

func TestChatRowMediaIcon(t *testing.T) {
	testUI(t)
	r := newChatRow(&Context{Now: time.Now})
	c := model.Chat{ID: "group@g.us", Name: "Weekend plans", Kind: model.ChatGroup, LastFromMe: true, LastStatus: model.StatusSent, LastKind: model.KindImage}
	r.bind(c, false, false, chatT0)
	if !r.media.Visible() || !r.ticks.Visible() || r.sender.Text() != "You:" || r.preview.Text() != "Photo" {
		t.Fatalf("photo preview %q", r.a11y)
	}
	c.LastKind, c.LastFromMe, c.LastSender, c.LastMessage = model.KindVideo, false, "Sam", "📷 Beach day"
	r.bind(c, false, false, chatT0)
	if r.media.kind != model.KindVideo || r.sender.Text() != "Sam:" || r.ticks.Visible() || r.preview.Text() != c.LastMessage {
		t.Fatalf("caption preview %q", r.a11y)
	}
	r.bindWithActivity(c, false, false, chatT0, "typing…")
	if r.media.Visible() || r.sender.Visible() || r.ticks.Visible() {
		t.Fatal("typing kept media metadata")
	}
	c.LastKind = model.KindText
	r.bind(c, false, false, chatT0)
	if r.media.Visible() || r.preview.Text() != "Sam: 📷 Beach day" {
		t.Fatal("user emoji must be preserved")
	}
}

// Switching to Archived must not replace the inbox model or its bound rows.
// Count structural changes rather than depending on machine-specific timings.
func TestSidebarArchiveKeepsInbox(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := make([]model.Chat, 61)
	for i := range chats {
		chats[i] = model.Chat{ID: fmt.Sprintf("555%04d@s.whatsapp.net", i), Name: fmt.Sprintf("Chat %d", i), LastAt: chatT0.Add(-time.Duration(i) * time.Minute)}
	}
	chats[60].Archived = true
	s.SetChats(chats)
	defer shownSidebar(t, s, 60)()
	if s.archive != nil {
		t.Fatal("archive was built before first use")
	}
	inbox := s.view
	adj := inbox.VAdjustment()
	adj.SetValue(1200)
	pumpUntil(t, "scroll inbox", func() bool { return adj.Value() > 1000 })
	pumpFor(80 * time.Millisecond)
	offset := adj.Value()
	id := chats[17].ID
	row := boundRows(s)[id]
	gen := row.avatar.gen
	var changes int
	s.ids.ConnectItemsChanged(func(_, _, _ uint) { changes++ })
	s.archivedEntry.Emit("clicked")
	if s.drawer.TransitionType() != gtk.StackTransitionTypeOverRight || s.drawer.TransitionDuration() != motionPage {
		t.Fatal("opening archive should slide it over the inbox")
	}
	pumpUntil(t, "show archive", func() bool { return s.view.Mapped() && len(boundRows(s)) == 1 })
	if s.view == inbox || s.body.VisibleChildName() != sidebarArchive {
		t.Fatal("archive did not get its own list")
	}
	archive := s.view
	// Hidden rows still receive data updates, without changing their identities.
	changed := chats[17]
	changed.Name = "Updated"
	s.Apply(model.Event{Type: model.EventChatUpdate, Chat: &changed})
	if row.name.Text() != changed.Name {
		t.Fatal("inbox missed an update while archived")
	}
	s.Select(chats[60].ID)
	s.archivedHeader.Emit("clicked")
	if s.drawer.TransitionType() != gtk.StackTransitionTypeUnderLeft || s.drawer.TransitionDuration() != motionExit(motionPage) {
		t.Fatal("leaving archive should slide it out to the left")
	}
	pumpUntil(t, "return to inbox", func() bool { return inbox.Mapped() })
	pumpFor(80 * time.Millisecond)
	if s.view != inbox || changes != 0 || boundRows(s)[id] != row || row.avatar.gen != gen {
		t.Fatalf("inbox rows rebuilt, model changed %d times", changes)
	}
	if got := adj.Value(); got < offset-1 || got > offset+1 {
		t.Fatalf("scroll offset changed from %.1f to %.1f", offset, got)
	}
	if s.sel.Selected() != gtk.INVALID_LIST_POSITION {
		t.Fatal("archive selection leaked into inbox")
	}
	s.ShowArchived(true)
	if s.view != archive || s.sel.Selected() != 0 {
		t.Fatal("archive or its selection was not retained")
	}
	s.Reset()
	if s.Archived() || s.inbox.ids.NItems() != 0 || s.archive.ids.NItems() != 0 || len(s.archive.list.shownChat) > 0 || len(s.inbox.list.shownChat) > 0 {
		t.Fatal("logout retained chat data")
	}
}
