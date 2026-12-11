package gtkui

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// sidebarBackend is a minimal model.Backend for Sidebar tests.
type sidebarBackend struct {
	mu       sync.Mutex
	marked   []string
	markErr  error
	selfErr  error
	markedCh chan string
}

func newSidebarBackend() *sidebarBackend {
	return &sidebarBackend{markedCh: make(chan string, 16)}
}

func (b *sidebarBackend) Login(context.Context) error  { return nil }
func (b *sidebarBackend) Logout(context.Context) error { return nil }
func (b *sidebarBackend) Self(context.Context) (model.Profile, error) {
	return model.Profile{JID: "me@s.whatsapp.net", Name: "Aarav Mehta"}, b.selfErr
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
	if !gtk.InitCheck() {
		t.Skip("gtk init failed")
	}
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
	return NewSidebar(c), q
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

	// Empty until chats arrive.
	if got := s.body.VisibleChildName(); got != sidebarEmpty || s.empty.Text() != emptyNoChats {
		t.Fatalf("initial body = %q %q", got, s.empty.Text())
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
	r.bind(chat, true, chatT0)
	if r.name.Text() != "Dev Team" || r.time.Text() != "11:00" {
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
	r.bind(model.Chat{ID: "a@s", Name: "Alice", LastMessage: "hi"}, false, chatT0)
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
	r.bind(model.Chat{ID: "a@s", Name: "Alice", Unread: 1}, false, chatT0)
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

func TestTracePathFillsIcon(t *testing.T) {
	// A 10×10 square path filled on a 20×20 surface: inside painted, outside not.
	ops, err := parseSVGPath("M5 5h10v10H5z M0 0C0 1 1 1 1 0z")
	if err != nil {
		t.Fatal(err)
	}
	surf := cairo.CreateImageSurface(cairo.FormatARGB32, 20, 20)
	cr := cairo.Create(surf)
	cr.SetSourceRGBA(1, 0, 0, 1)
	tracePath(cr, ops)
	cr.Fill()
	surf.Flush()
	data, stride := surf.Data(), surf.Stride()
	alpha := func(x, y int) byte { return data[y*stride+x*4+3] } // ARGB32 little-endian: B G R A
	if alpha(10, 10) != 255 {
		t.Fatalf("inside alpha = %d", alpha(10, 10))
	}
	if alpha(2, 2) != 0 || alpha(17, 17) != 0 {
		t.Fatal("outside painted")
	}
}

func TestPaintIcon(t *testing.T) {
	ops, err := parseSVGPath(iconMenu.d) // three dots on the vertical center line
	if err != nil {
		t.Fatal(err)
	}
	surf := cairo.CreateImageSurface(cairo.FormatARGB32, 48, 24)
	cr := cairo.Create(surf)
	paintIcon(cr, ops, iconMenu.viewBox, 48, 24, [4]float64{0, 0, 0, 1})
	// Degenerate inputs paint nothing.
	paintIcon(cr, nil, 24, 48, 24, [4]float64{1, 0, 0, 1})
	paintIcon(cr, ops, 0, 48, 24, [4]float64{1, 0, 0, 1})
	paintIcon(cr, ops, 24, 0, 24, [4]float64{1, 0, 0, 1})
	surf.Flush()
	data, stride := surf.Data(), surf.Stride()
	px := func(x, y int) []byte { return data[y*stride+x*4 : y*stride+x*4+4] }
	// 24px icon centered in 48px: the middle dot (r=2) is centered at
	// (24, 11), so pixel [23,24]×[10,11] is fully covered; margins are empty.
	if p := px(23, 10); p[3] != 255 || p[2] != 0 {
		t.Fatalf("center pixel = %v, want opaque black", p)
	}
	if p := px(4, 12); p[3] != 0 {
		t.Fatalf("margin pixel = %v, want transparent", p)
	}
}

func TestCtxOf(t *testing.T) {
	if ctxOf(nil) == nil || ctxOf(&Context{}) == nil {
		t.Fatal("nil context not defaulted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ctxOf(&Context{Ctx: ctx}) != ctx {
		t.Fatal("context not passed through")
	}
}

func TestSidebarNilCtx(t *testing.T) {
	testUI(t)
	b := newSidebarBackend()
	q := make(postQueue, 8)
	s := NewSidebar(&Context{Backend: b, Post: q.post}) // Ctx unset
	q.runOne(t)                                         // Self answered without panicking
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

func TestBadgeText(t *testing.T) {
	for n, want := range map[int]string{1: "1", 9: "9", 10: "10", 99: "99", 100: "99+", 128: "99+", 1 << 30: "99+"} {
		if got := badgeText(n); got != want {
			t.Errorf("badgeText(%d) = %q, want %q", n, got, want)
		}
	}
}
