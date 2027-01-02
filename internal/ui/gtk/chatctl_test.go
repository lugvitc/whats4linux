package gtkui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// ---- test doubles ----

type fetchCall struct {
	chatID string
	limit  int
	before *model.Cursor
}

// stubBackend answers FetchMessages/SendText through hooks; the rest is inert.
type stubBackend struct {
	mu      sync.Mutex
	fetches []fetchCall
	sends   []string
	fetch   func(chatID string, limit int, before *model.Cursor) ([]model.Message, error)
	send    func(chatID, text string) (model.Message, error)
}

func (b *stubBackend) Linked() bool                                { return true }
func (b *stubBackend) Login(context.Context) error                 { return nil }
func (b *stubBackend) Logout(context.Context) error                { return nil }
func (b *stubBackend) Self(context.Context) (model.Profile, error) { return model.Profile{}, nil }
func (b *stubBackend) ListChats(context.Context) ([]model.Chat, error) {
	return nil, nil
}
func (b *stubBackend) MarkRead(context.Context, string, []string) error   { return nil }
func (b *stubBackend) AvatarPath(context.Context, string) (string, error) { return "", nil }
func (b *stubBackend) Events() <-chan model.Event                         { return nil }
func (b *stubBackend) Close() error                                       { return nil }

func (b *stubBackend) FetchMessages(_ context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	b.mu.Lock()
	var cp *model.Cursor
	if before != nil {
		c := *before
		cp = &c
	}
	b.fetches = append(b.fetches, fetchCall{chatID, limit, cp})
	f := b.fetch
	b.mu.Unlock()
	if f == nil {
		return nil, nil
	}
	return f(chatID, limit, before)
}

func (b *stubBackend) SendText(_ context.Context, chatID, text string) (model.Message, error) {
	b.mu.Lock()
	b.sends = append(b.sends, text)
	f := b.send
	b.mu.Unlock()
	if f == nil {
		return model.Message{}, errors.New("no send hook")
	}
	return f(chatID, text)
}

func (b *stubBackend) lastFetch(t *testing.T) fetchCall {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.fetches) == 0 {
		t.Fatal("no fetch call")
	}
	return b.fetches[len(b.fetches)-1]
}

type rowsCall struct {
	rows []view.Row
	upd  rowUpdate
}

// recSurface records what the controller asks the widgets to do.
type recSurface struct {
	rows     []rowsCall
	loading  []bool
	drafts   []string
	typing   []string
	renames  int
	rebinds  []string
	reveals  []string
	detached []bool
}

func (s *recSurface) setRows(rows []view.Row, upd rowUpdate) {
	s.rows = append(s.rows, rowsCall{rows, upd})
}
func (s *recSurface) setLoading(l bool)          { s.loading = append(s.loading, l) }
func (s *recSurface) restoreDraft(text string)   { s.drafts = append(s.drafts, text) }
func (s *recSurface) setTyping(text string)      { s.typing = append(s.typing, text) }
func (s *recSurface) namesChanged()              { s.renames++ }
func (s *recSurface) rebind(key string)          { s.rebinds = append(s.rebinds, key) }
func (s *recSurface) reveal(key string)          { s.reveals = append(s.reveals, key) }
func (s *recSurface) revealAnimated(key string)  { s.reveal(key) }
func (s *recSurface) setDetached(d bool)         { s.detached = append(s.detached, d) }
func (s *recSurface) last(t *testing.T) rowsCall { t.Helper(); return s.lastN(t, 1) }
func (s *recSurface) lastN(t *testing.T, n int) rowsCall {
	t.Helper()
	if len(s.rows) < n {
		t.Fatalf("want ≥%d setRows calls, got %d", n, len(s.rows))
	}
	return s.rows[len(s.rows)-n]
}

// harness wires a controller to a backend with a Post queue the test drains
// on its own goroutine (standing in for the GTK main loop).
type harness struct {
	t    *testing.T
	k    *chatController
	s    *recSurface
	post chan func()
	now  time.Time
	ctx  context.Context

	toastMu sync.Mutex
	toasts  []string
}

func newHarness(t *testing.T, b model.Backend) *harness {
	t.Helper()
	h := &harness{t: t, s: &recSurface{}, post: make(chan func(), 64),
		now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.ctx = ctx
	c := &Context{
		Ctx:     ctx,
		Backend: b,
		Now:     func() time.Time { return h.now },
		Dark:    func() bool { return false },
		Post:    func(f func()) { h.post <- f },
		Toast: func(text string) {
			h.toastMu.Lock()
			h.toasts = append(h.toasts, text)
			h.toastMu.Unlock()
		},
	}
	h.k = newChatController(c, h.s)
	return h
}

// pump runs the next n posted callbacks.
func (h *harness) pump(n int) {
	h.t.Helper()
	for range n {
		select {
		case f := <-h.post:
			f()
		case <-time.After(5 * time.Second):
			h.t.Fatal("timed out waiting for a posted callback")
		}
	}
}

func (h *harness) noPending() {
	h.t.Helper()
	select {
	case <-h.post:
		h.t.Fatal("unexpected posted callback")
	case <-time.After(20 * time.Millisecond):
	}
}

// msgs builds n text messages in chatID, one minute apart, ending at end.
func mkMsgs(chatID string, n int, end time.Time, prefix string) []model.Message {
	out := make([]model.Message, n)
	for i := range out {
		out[i] = model.Message{
			ID: fmt.Sprintf("%s%04d", prefix, i), ChatID: chatID, SenderID: chatID,
			At: end.Add(-time.Duration(n-1-i) * time.Minute), Kind: model.KindText,
			Text: fmt.Sprintf("m%d", i), Status: model.StatusRead,
		}
	}
	return out
}

// pagedFetch serves all from a sorted slice, like the fake backend.
func pagedFetch(all []model.Message) func(string, int, *model.Cursor) ([]model.Message, error) {
	return func(_ string, limit int, before *model.Cursor) ([]model.Message, error) {
		end := len(all)
		if before != nil {
			end = sort.Search(len(all), func(i int) bool { return !model.CursorOf(all[i]).Before(*before) })
		}
		start := max(end-limit, 0)
		return append([]model.Message(nil), all[start:end]...), nil
	}
}

func msgIDs(rows []view.Row) []string {
	var ids []string
	for _, r := range rows {
		if r.Kind == view.RowMessage {
			ids = append(ids, r.Msg.ID)
		}
	}
	return ids
}

var (
	chatA = model.Chat{ID: "a@s.whatsapp.net", Name: "A"}
	chatB = model.Chat{ID: "b@s.whatsapp.net", Name: "B"}
)

// ---- controller ----

func TestControllerOpenLoadsLatestPage(t *testing.T) {
	all := mkMsgs(chatA.ID, 120, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := &stubBackend{fetch: pagedFetch(all)}
	h := newHarness(t, b)

	if h.k.chatID() != "" {
		t.Fatal("chatID before open must be empty")
	}
	h.k.open(chatA)
	if h.k.chatID() != chatA.ID {
		t.Fatalf("chatID = %q", h.k.chatID())
	}
	// Open clears the list immediately and shows the spinner.
	if c := h.s.last(t); c.rows != nil || c.upd != updReset {
		t.Fatalf("open: first setRows = %+v", c)
	}
	if len(h.s.loading) != 1 || !h.s.loading[0] {
		t.Fatalf("loading = %v", h.s.loading)
	}
	h.pump(1)
	if f := b.lastFetch(t); f.chatID != chatA.ID || f.limit != chatPageSize || f.before != nil {
		t.Fatalf("fetch = %+v", f)
	}
	if h.s.loading[len(h.s.loading)-1] {
		t.Fatal("spinner still on after first page")
	}
	c := h.s.last(t)
	if c.upd != updReset {
		t.Fatalf("upd = %v, want reset", c.upd)
	}
	ids := msgIDs(c.rows)
	if len(ids) != chatPageSize || ids[0] != "a0070" || ids[len(ids)-1] != "a0119" {
		t.Fatalf("ids = %d [%s..%s]", len(ids), ids[0], ids[len(ids)-1])
	}
	if !h.k.loaded || !h.k.hasMore {
		t.Fatalf("loaded=%v hasMore=%v", h.k.loaded, h.k.hasMore)
	}
}

// I4: a short local history still pages: the cursor request is where the
// backend fetches on-demand history from the phone. Only an empty page stops.
func TestControllerShortHistoryRequestsMore(t *testing.T) {
	local := mkMsgs(chatA.ID, 10, time.Now(), "a")
	// The phone has nothing older: the cursor request comes back empty.
	b := &stubBackend{fetch: pagedFetch(local)}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	if !h.k.hasMore {
		t.Fatal("a short non-empty first page must keep paging")
	}
	calls := len(h.s.rows)
	if !h.k.loadOlder() {
		t.Fatal("scrolling up did not request older history")
	}
	h.pump(1)
	f := b.lastFetch(t)
	if f.before == nil || f.before.ID != "a0000" || !f.before.At.Equal(local[0].At) || f.limit != chatPageSize {
		t.Fatalf("older fetch = %+v, want cursor at a0000", f)
	}
	if h.k.hasMore || h.k.loadingOlder {
		t.Fatalf("empty page: hasMore=%v loadingOlder=%v", h.k.hasMore, h.k.loadingOlder)
	}
	if len(h.s.rows) != calls {
		t.Fatal("empty older page must not republish")
	}
	if h.k.loadOlder() {
		t.Fatal("loadOlder after an empty page")
	}
	// An empty first page (new chat) does not page either.
	b2 := &stubBackend{fetch: pagedFetch(nil)}
	h2 := newHarness(t, b2)
	h2.k.open(chatA)
	h2.pump(1)
	if h2.k.hasMore {
		t.Fatal("hasMore after an empty first page")
	}
}

func TestControllerLoadOlderPagesUntilExhausted(t *testing.T) {
	all := mkMsgs(chatA.ID, 120, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := &stubBackend{fetch: pagedFetch(all)}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)

	if !h.k.loadOlder() {
		t.Fatal("loadOlder did not start")
	}
	if h.k.loadOlder() {
		t.Fatal("second loadOlder while in flight must be refused")
	}
	h.pump(1)
	f := b.lastFetch(t)
	if f.before == nil || f.before.ID != "a0070" || !f.before.At.Equal(all[70].At) {
		t.Fatalf("cursor = %+v, want first loaded message a0070", f.before)
	}
	c := h.s.last(t)
	if c.upd != updOlder {
		t.Fatalf("upd = %v, want older", c.upd)
	}
	if ids := msgIDs(c.rows); len(ids) != 100 || ids[0] != "a0020" {
		t.Fatalf("after page 2: %d ids from %s", len(ids), ids[0])
	}
	if !h.k.hasMore {
		t.Fatal("hasMore false after a full page")
	}

	h.k.loadOlder()
	h.pump(1)
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 120 || ids[0] != "a0000" {
		t.Fatalf("after page 3: %d ids from %s", len(ids), ids[0])
	}
	if !h.k.hasMore {
		t.Fatal("a short non-empty page must keep paging")
	}
	if !h.k.loadOlder() {
		t.Fatal("loadOlder after a short page")
	}
	h.pump(1)
	if h.k.hasMore {
		t.Fatal("hasMore after an empty page")
	}
	if h.k.loadOlder() {
		t.Fatal("loadOlder after history exhausted")
	}
}

func TestControllerLoadOlderEmptyPageStops(t *testing.T) {
	all := mkMsgs(chatA.ID, 50, time.Now(), "a")
	b := &stubBackend{fetch: pagedFetch(all)}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	if !h.k.hasMore {
		t.Fatal("a full first page must assume more history")
	}
	calls := len(h.s.rows)
	h.k.loadOlder()
	h.pump(1)
	if h.k.hasMore || h.k.loadingOlder {
		t.Fatalf("hasMore=%v loadingOlder=%v", h.k.hasMore, h.k.loadingOlder)
	}
	if len(h.s.rows) != calls {
		t.Fatal("empty older page must not republish")
	}
}

func TestControllerLoadOlderErrorBacksOff(t *testing.T) {
	all := mkMsgs(chatA.ID, 80, time.Now(), "a")
	fail := true
	var mu sync.Mutex
	page := pagedFetch(all)
	b := &stubBackend{fetch: func(id string, n int, c *model.Cursor) ([]model.Message, error) {
		mu.Lock()
		defer mu.Unlock()
		if c != nil && fail {
			return nil, errors.New("boom")
		}
		return page(id, n, c)
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)

	h.k.loadOlder()
	h.pump(1)
	if h.k.loadingOlder {
		t.Fatal("loadingOlder stuck after error")
	}
	if h.k.loadOlder() {
		t.Fatal("retry must wait for the back-off")
	}
	h.now = h.now.Add(olderRetryDelay + time.Millisecond)
	mu.Lock()
	fail = false
	mu.Unlock()
	if !h.k.loadOlder() {
		t.Fatal("retry after back-off refused")
	}
	h.pump(1)
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 80 {
		t.Fatalf("ids = %d", len(ids))
	}
}

func TestControllerLoadOlderGuards(t *testing.T) {
	b := &stubBackend{fetch: pagedFetch(nil)}
	h := newHarness(t, b)
	if h.k.loadOlder() {
		t.Fatal("loadOlder with no chat open")
	}
	h.k.open(chatA)
	if h.k.loadOlder() {
		t.Fatal("loadOlder before first page")
	}
	h.pump(1)
	h.k.hasMore = true // even if the backend claims more, no anchor message
	if h.k.loadOlder() {
		t.Fatal("loadOlder with no messages")
	}
}

func TestControllerFirstPageError(t *testing.T) {
	b := &stubBackend{fetch: func(string, int, *model.Cursor) ([]model.Message, error) {
		return nil, errors.New("offline")
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	if !h.k.loaded || h.k.hasMore {
		t.Fatalf("loaded=%v hasMore=%v", h.k.loaded, h.k.hasMore)
	}
	if c := h.s.last(t); len(c.rows) != 0 || c.upd != updReset {
		t.Fatalf("rows after error = %+v", c)
	}
	if h.s.loading[len(h.s.loading)-1] {
		t.Fatal("spinner left on after error")
	}
}

func TestControllerStaleResultsDropped(t *testing.T) {
	a := mkMsgs(chatA.ID, 60, time.Now(), "a")
	bm := mkMsgs(chatB.ID, 5, time.Now(), "b")
	block := make(chan struct{})
	b := &stubBackend{fetch: func(id string, n int, c *model.Cursor) ([]model.Message, error) {
		if id == chatA.ID {
			<-block
			return pagedFetch(a)(id, n, c)
		}
		return pagedFetch(bm)(id, n, c)
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.k.open(chatB) // switch before A answers
	h.pump(1)       // B's page
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 5 || ids[0] != "b0000" {
		t.Fatalf("B ids = %v", ids)
	}
	calls := len(h.s.rows)
	close(block)
	h.pump(1) // A's late page
	if len(h.s.rows) != calls {
		t.Fatal("late page of a closed chat was published")
	}
	if h.k.chatID() != chatB.ID {
		t.Fatal("chat changed by stale result")
	}
}

func TestControllerStaleOlderPageDropped(t *testing.T) {
	a := mkMsgs(chatA.ID, 120, time.Now(), "a")
	block := make(chan struct{})
	b := &stubBackend{fetch: func(id string, n int, c *model.Cursor) ([]model.Message, error) {
		if c != nil {
			<-block
		}
		return pagedFetch(a)(id, n, c)
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	h.k.loadOlder()
	h.k.open(chatA) // same ID re-open is a new generation
	h.pump(1)
	calls := len(h.s.rows)
	close(block)
	h.pump(1)
	if len(h.s.rows) != calls {
		t.Fatal("older page from a previous generation was published")
	}
	if h.k.loadingOlder {
		t.Fatal("stale result must not touch the new generation's state")
	}
}

func TestControllerLiveMessageDuringLoad(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	page := mkMsgs(chatA.ID, 10, end, "a")
	block := make(chan struct{})
	b := &stubBackend{fetch: func(string, int, *model.Cursor) ([]model.Message, error) {
		<-block
		return page, nil
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	calls := len(h.s.rows)

	live := model.Message{ID: "live1", ChatID: chatA.ID, SenderID: chatA.ID, At: end.Add(time.Minute), Text: "hi"}
	dup := page[9]
	dup.Text = "edited copy"
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &live})
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &dup})
	if len(h.s.rows) != calls {
		t.Fatal("live messages published before the first page")
	}
	close(block)
	h.pump(1)
	rows := h.s.last(t).rows
	ids := msgIDs(rows)
	if len(ids) != 11 || ids[10] != "live1" || ids[9] != "a0009" {
		t.Fatalf("ids = %v", ids)
	}
	for _, r := range rows {
		if r.Kind == view.RowMessage && r.Msg.ID == "a0009" && r.Msg.Text != "edited copy" {
			t.Fatalf("live copy of a paged message lost: %q", r.Msg.Text)
		}
	}
}

func TestControllerApplyNewMessage(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	b := &stubBackend{fetch: pagedFetch(mkMsgs(chatA.ID, 5, end, "a"))}
	h := newHarness(t, b)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "x", ChatID: chatA.ID}})
	if len(h.s.rows) != 0 {
		t.Fatal("event applied with no chat open")
	}
	h.k.open(chatA)
	h.pump(1)
	calls := len(h.s.rows)

	h.k.apply(model.Event{Type: model.EventNewMessage}) // nil message
	other := model.Message{ID: "o", ChatID: chatB.ID}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &other})
	h.k.apply(model.Event{Type: model.EventChatMuted, ChatID: chatA.ID})
	if len(h.s.rows) != calls {
		t.Fatal("ignored events published rows")
	}

	m := model.Message{ID: "n1", ChatID: chatA.ID, SenderID: chatA.ID, At: end.Add(time.Minute), Text: "new"}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
	c := h.s.last(t)
	if c.upd != updNew {
		t.Fatalf("upd = %v", c.upd)
	}
	if ids := msgIDs(c.rows); len(ids) != 6 || ids[5] != "n1" {
		t.Fatalf("ids = %v", ids)
	}
	// Redelivery replaces in place.
	m.Text = "new!"
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 6 {
		t.Fatalf("redelivery duplicated: %v", ids)
	}
}

func TestControllerApplyStatus(t *testing.T) {
	msgs := mkMsgs(chatA.ID, 3, time.Now(), "a")
	for i := range msgs {
		msgs[i].FromMe, msgs[i].Status = true, model.StatusSent
	}
	b := &stubBackend{fetch: pagedFetch(msgs)}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)

	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatB.ID, MessageIDs: []string{"a0000"}, NewStatus: model.StatusRead})
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, NewStatus: model.StatusRead})
	if h.k.msgs[0].Status != model.StatusSent {
		t.Fatal("status changed by an ignored event")
	}
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"a0000", "a0002"}, NewStatus: model.StatusRead})
	c := h.s.last(t)
	if c.upd != updInPlace {
		t.Fatalf("upd = %v", c.upd)
	}
	got := map[string]model.MessageStatus{}
	for _, r := range c.rows {
		if r.Kind == view.RowMessage {
			got[r.Msg.ID] = r.Msg.Status
		}
	}
	if got["a0000"] != model.StatusRead || got["a0001"] != model.StatusSent || got["a0002"] != model.StatusRead {
		t.Fatalf("statuses = %v", got)
	}
	// Never downgrades.
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"a0000"}, NewStatus: model.StatusDelivered})
	if h.k.msgs[0].Status != model.StatusRead {
		t.Fatal("status downgraded")
	}
	if len(h.k.early) != 0 {
		t.Fatalf("known IDs remembered as early: %v", h.k.early)
	}
}

func TestControllerSend(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	b := &stubBackend{fetch: pagedFetch(mkMsgs(chatA.ID, 2, end, "a"))}
	b.send = func(chatID, text string) (model.Message, error) {
		return model.Message{ID: "s1", ChatID: chatID, FromMe: true, At: end.Add(time.Minute), Text: text, Status: model.StatusPending}, nil
	}
	h := newHarness(t, b)
	if h.k.send("hi") {
		t.Fatal("send accepted with no chat open")
	}
	h.k.open(chatA)
	h.pump(1)
	for _, blank := range []string{"", "   ", "\n\t \n"} {
		if h.k.send(blank) {
			t.Fatalf("blank %q accepted", blank)
		}
	}
	if !h.k.send("  hello\nworld \n") {
		t.Fatal("send refused")
	}
	h.pump(1)
	if len(b.sends) != 1 || b.sends[0] != "  hello\nworld \n" {
		t.Fatalf("sent %q, want the text as typed", b.sends)
	}
	c := h.s.last(t)
	if c.upd != updSent {
		t.Fatalf("upd = %v", c.upd)
	}
	last := c.rows[len(c.rows)-1]
	if last.Msg == nil || last.Msg.ID != "s1" || last.Msg.Status != model.StatusPending {
		t.Fatalf("last row = %+v", last)
	}
}

func TestControllerSendLongText(t *testing.T) {
	// The controller does not truncate; the backend decides (the fake caps
	// at 64 KiB). A rejected send restores the full draft.
	long := strings.Repeat("x", 70000)
	b := &stubBackend{fetch: pagedFetch(nil), send: func(_, text string) (model.Message, error) {
		if len(text) > 65536 {
			return model.Message{}, errors.New("too long")
		}
		return model.Message{}, nil
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	if !h.k.send(long) {
		t.Fatal("long text refused locally")
	}
	h.pump(1)
	if len(h.s.drafts) != 1 || h.s.drafts[0] != long {
		t.Fatal("rejected long draft not restored intact")
	}
}

func TestControllerSendErrorRestoresDraft(t *testing.T) {
	b := &stubBackend{fetch: pagedFetch(nil), send: func(string, string) (model.Message, error) {
		return model.Message{}, errors.New("offline")
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	calls := len(h.s.rows)
	h.k.send("draft")
	h.pump(1)
	if len(h.s.drafts) != 1 || h.s.drafts[0] != "draft" {
		t.Fatalf("drafts = %v", h.s.drafts)
	}
	if len(h.s.rows) != calls {
		t.Fatal("failed send published rows")
	}
	if len(h.toasts) != 1 {
		t.Fatalf("toasts = %v", h.toasts)
	}
}

// A send the backend stored and then failed to deliver stays in the
// timeline marked failed; the draft is not restored (no duplicate resend).
func TestControllerSendStoredFailure(t *testing.T) {
	b := &stubBackend{fetch: pagedFetch(nil), send: func(chatID, text string) (model.Message, error) {
		return model.Message{ID: "f1", ChatID: chatID, FromMe: true, Text: text, Status: model.StatusFailed}, errors.New("backend: send: timeout")
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	// The backend's pending echo arrives first.
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "f1", ChatID: chatA.ID, FromMe: true, Text: "x", Status: model.StatusPending}})
	if c := h.s.last(t); c.upd != updSent {
		t.Fatalf("pending echo upd = %v, want updSent", c.upd)
	}
	h.k.send("x")
	h.pump(1)
	if len(h.s.drafts) != 0 {
		t.Fatalf("draft restored for a stored failed message: %v", h.s.drafts)
	}
	rows := h.s.last(t).rows
	if n := len(rows); rows[n-1].Msg.ID != "f1" || rows[n-1].Msg.Status != model.StatusFailed || n != 2 {
		t.Fatalf("rows = %d, last = %+v", n, rows[n-1].Msg)
	}
	if len(h.toasts) != 1 || h.toasts[0] != "Message not sent" {
		t.Fatalf("toasts = %v", h.toasts)
	}
}

// The real backend echoes a send as EventNewMessage(pending) before SendText
// returns; the two (and any receipt) collapse into one row whose status
// never goes backwards.
func TestControllerPendingEchoDeduped(t *testing.T) {
	release := make(chan struct{})
	b := &stubBackend{fetch: pagedFetch(nil), send: func(chatID, text string) (model.Message, error) {
		<-release
		return model.Message{ID: "s1", ChatID: chatID, FromMe: true, Text: text, Status: model.StatusSent}, nil
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	h.k.send("hi")
	echo := model.Message{ID: "s1", ChatID: chatA.ID, FromMe: true, Text: "hi", Status: model.StatusPending}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &echo})
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"s1"}, NewStatus: model.StatusDelivered})
	close(release)
	h.pump(1)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &echo}) // a late duplicate echo
	rows := h.s.last(t).rows
	n := 0
	for _, r := range rows {
		if r.Msg != nil {
			n++
			if r.Msg.Status != model.StatusDelivered {
				t.Fatalf("status = %v, want delivered", r.Msg.Status)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d message rows, want 1", n)
	}
	// Someone else's message never forces a scroll.
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "in", ChatID: chatA.ID, Text: "yo", Status: model.StatusPending}})
	if c := h.s.last(t); c.upd != updNew {
		t.Fatalf("incoming upd = %v", c.upd)
	}
}

// activeBackend records SetActiveChat calls.
type activeBackend struct {
	stubBackend
	active chan string
}

func (b *activeBackend) SetActiveChat(chatID string) { b.active <- chatID }

func TestControllerSetsActiveChat(t *testing.T) {
	b := &activeBackend{stubBackend: stubBackend{fetch: pagedFetch(nil)}, active: make(chan string, 4)}
	h := newHarness(t, b)
	h.k.open(chatA)
	select {
	case got := <-b.active:
		if got != chatA.ID {
			t.Fatalf("active = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SetActiveChat not called")
	}
	h.pump(1)
}

func TestControllerSendAfterSwitch(t *testing.T) {
	block := make(chan struct{})
	fail := false
	b := &stubBackend{fetch: pagedFetch(nil), send: func(chatID, text string) (model.Message, error) {
		<-block
		if fail {
			return model.Message{}, errors.New("x")
		}
		return model.Message{ID: "s", ChatID: chatID, Text: text, FromMe: true}, nil
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	h.k.send("to A")
	h.k.open(chatB)
	h.pump(1) // B's first page
	calls := len(h.s.rows)
	block <- struct{}{}
	h.pump(1)
	if len(h.s.rows) != calls {
		t.Fatal("message sent to A shown in B")
	}

	// A failed send for a chat the user left does not restore into B.
	fail = true
	h.k.open(chatA)
	h.pump(1)
	h.k.send("again")
	h.k.open(chatB)
	h.pump(1)
	close(block)
	h.pump(1)
	if len(h.s.drafts) != 0 {
		t.Fatalf("draft restored into another chat: %v", h.s.drafts)
	}
}

func TestControllerSendResultForOtherChatIgnored(t *testing.T) {
	b := &stubBackend{fetch: pagedFetch(nil), send: func(_, text string) (model.Message, error) {
		return model.Message{ID: "s", ChatID: "someone-else", Text: text}, nil
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	calls := len(h.s.rows)
	h.k.send("x")
	h.pump(1)
	if len(h.s.rows) != calls {
		t.Fatal("a message for another chat was shown")
	}
}

func TestControllerEarlyStatusAppliedOnSendResult(t *testing.T) {
	release := make(chan struct{})
	b := &stubBackend{fetch: pagedFetch(nil), send: func(chatID, text string) (model.Message, error) {
		<-release
		return model.Message{ID: "s1", ChatID: chatID, FromMe: true, Text: text, Status: model.StatusPending}, nil
	}}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	h.k.send("hi")
	// The receipts beat SendText's reply.
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"s1"}, NewStatus: model.StatusDelivered})
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"s1"}, NewStatus: model.StatusSent})
	if h.k.early["s1"] != model.StatusDelivered {
		t.Fatalf("early = %v (must keep the highest)", h.k.early)
	}
	close(release)
	h.pump(1)
	last := h.s.last(t).rows
	if m := last[len(last)-1].Msg; m.Status != model.StatusDelivered {
		t.Fatalf("status = %v, want delivered", m.Status)
	}
	if len(h.k.early) != 0 {
		t.Fatal("early status not consumed")
	}
}

func TestControllerEarlyStatusNeverDowngradesAndIsBounded(t *testing.T) {
	b := &stubBackend{fetch: pagedFetch(nil)}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"z"}, NewStatus: model.StatusSent})
	m := model.Message{ID: "z", ChatID: chatA.ID, FromMe: true, Status: model.StatusRead}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
	if got := h.k.msgs[0].Status; got != model.StatusRead {
		t.Fatalf("early status downgraded message to %v", got)
	}

	ids := make([]string, maxEarlyStatus+50)
	for i := range ids {
		ids[i] = fmt.Sprintf("u%d", i)
	}
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: ids, NewStatus: model.StatusRead})
	if len(h.k.early) != maxEarlyStatus {
		t.Fatalf("early map size = %d, want cap %d", len(h.k.early), maxEarlyStatus)
	}
	h.k.open(chatB)
	if h.k.early != nil {
		t.Fatal("early statuses survive a chat switch")
	}
}

func TestControllerEarlyStatusAppliedToOlderPage(t *testing.T) {
	all := mkMsgs(chatA.ID, 60, time.Now(), "a")
	all[0].Status = model.StatusSent
	b := &stubBackend{fetch: pagedFetch(all)}
	h := newHarness(t, b)
	h.k.open(chatA)
	h.pump(1)
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"a0000"}, NewStatus: model.StatusRead})
	h.k.loadOlder()
	h.pump(1)
	if h.k.msgs[0].ID != "a0000" || h.k.msgs[0].Status != model.StatusRead {
		t.Fatalf("first = %+v", h.k.msgs[0])
	}
}

func TestControllerNowFallback(t *testing.T) {
	k := &chatController{}
	if d := time.Since(k.now()); d < 0 || d > time.Minute {
		t.Fatalf("now() fallback off by %v", d)
	}
}

// Against the real fake backend: the whole Alice history pages in without
// gaps or duplicates, and the huge chat pages too.
func TestControllerWithFakeBackend(t *testing.T) {
	for _, tc := range []struct {
		scenario, chat string
		want           int
	}{
		{"default", fake.AliceChatID, 300},
		{"huge", fake.HugeChatID, 5000},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			fb, err := fake.New(fake.Options{Scenario: tc.scenario, Seed: 1, AvatarDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer fb.Close()
			h := newHarness(t, fb)
			h.now = time.Now()
			h.k.open(model.Chat{ID: tc.chat})
			h.pump(1)
			for h.k.loadOlder() {
				h.pump(1)
			}
			if len(h.k.msgs) != tc.want {
				t.Fatalf("loaded %d messages, want %d", len(h.k.msgs), tc.want)
			}
			seen := map[string]bool{}
			for i, m := range h.k.msgs {
				if seen[m.ID] {
					t.Fatalf("duplicate %s", m.ID)
				}
				seen[m.ID] = true
				if i > 0 && model.CursorOf(m).Before(model.CursorOf(h.k.msgs[i-1])) {
					t.Fatalf("out of order at %d", i)
				}
			}
			h.noPending()
		})
	}
}

// ---- diffTimeline ----

func keysOf(rows []view.Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Key
	}
	return out
}

// applyDiff replays d on old's keys, as the list model does.
func applyDiff(old []string, d timelineDiff) []string {
	out := append([]string(nil), old[:d.pos]...)
	out = append(out, d.added...)
	return append(out, old[d.pos+d.removed:]...)
}

func TestDiffTimeline(t *testing.T) {
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	now := day(11, 23)
	mk := func(id string, at time.Time, fromMe bool) model.Message {
		return model.Message{ID: id, ChatID: "c", SenderID: "s", FromMe: fromMe, At: at, Text: id}
	}
	base := []model.Message{mk("b1", day(10, 9), false), mk("b2", day(10, 10), false), mk("b3", day(11, 9), true)}

	cases := []struct {
		name        string
		old, cur    []model.Message
		wantChanged []string
		wantPos     int
		wantRemoved int
		wantAdded   int
	}{
		{"initial", nil, base, nil, 0, 0, 5},
		{"clear", base, nil, nil, 0, 5, 0},
		{"no-op", base, base, nil, 5, 0, 0},
		{
			// Older message on the same day as b1: it goes under the existing
			// day separator and b1 stops being first in its group.
			name: "prepend same day",
			old:  base,
			cur:  append([]model.Message{mk("a1", day(10, 8), false)}, base...),
			// The separator key stays first; a1 is inserted after it, so the
			// splice never removes a row the list may be anchored to.
			wantChanged: []string{"m_b1"},
			wantPos:     1, wantRemoved: 0, wantAdded: 1,
		},
		{
			name:    "prepend older day",
			old:     base,
			cur:     append([]model.Message{mk("a1", day(9, 8), false)}, base...),
			wantPos: 0, wantRemoved: 0, wantAdded: 2,
		},
		{
			// A new message in b3's group: b3 stops being last in group.
			name:        "append same group",
			old:         base,
			cur:         append(append([]model.Message(nil), base...), mk("c1", day(11, 10), true)),
			wantChanged: []string{"m_b3"},
			wantPos:     5, wantRemoved: 0, wantAdded: 1,
		},
		{
			name:    "append new day",
			old:     base,
			cur:     append(append([]model.Message(nil), base...), mk("c1", day(12, 1), false)),
			wantPos: 5, wantRemoved: 0, wantAdded: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o, c := view.BuildRows(tc.old, now), view.BuildRows(tc.cur, now)
			d := diffTimeline(o, c)
			if d.pos != tc.wantPos || d.removed != tc.wantRemoved || len(d.added) != tc.wantAdded {
				t.Fatalf("diff = pos %d removed %d added %v", d.pos, d.removed, d.added)
			}
			if got, want := strings.Join(applyDiff(keysOf(o), d), ","), strings.Join(keysOf(c), ","); got != want {
				t.Fatalf("replayed keys\n got %s\nwant %s", got, want)
			}
			if strings.Join(d.changed, ",") != strings.Join(tc.wantChanged, ",") {
				t.Fatalf("changed = %v, want %v", d.changed, tc.wantChanged)
			}
		})
	}

	t.Run("status change in place", func(t *testing.T) {
		cur := append([]model.Message(nil), base...)
		cur[2].Status = model.StatusRead
		d := diffTimeline(view.BuildRows(base, now), view.BuildRows(cur, now))
		if d.removed != 0 || len(d.added) != 0 || len(d.changed) != 1 || d.changed[0] != "m_b3" {
			t.Fatalf("diff = %+v", d)
		}
	})
	t.Run("separator relabel at midnight", func(t *testing.T) {
		d := diffTimeline(view.BuildRows(base, now), view.BuildRows(base, day(12, 1)))
		if strings.Join(d.changed, ",") != "d_2026-12-10,d_2026-12-11" {
			t.Fatalf("changed = %v", d.changed)
		}
	})
	t.Run("full replace", func(t *testing.T) {
		other := []model.Message{mk("x", day(1, 1), false)}
		d := diffTimeline(view.BuildRows(base, now), view.BuildRows(other, now))
		if d.pos != 0 || d.removed != 5 || len(d.added) != 2 {
			t.Fatalf("diff = %+v", d)
		}
	})
}

func TestTimelineRowEqual(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := model.Message{ID: "1", ChatID: "c", SenderID: "s", SenderName: "S", At: at, Text: "t", FileName: "f"}
	r := view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &m, FirstInGroup: true}
	same := m
	same.At = at.In(time.FixedZone("X", 3600)) // same instant, other zone
	if !timelineRowEqual(r, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &same, FirstInGroup: true}) {
		t.Fatal("equal rows reported different")
	}
	mut := []func(*model.Message){
		func(x *model.Message) { x.ChatID = "d" },
		func(x *model.Message) { x.SenderID = "z" },
		func(x *model.Message) { x.SenderName = "Z" },
		func(x *model.Message) { x.FromMe = true },
		func(x *model.Message) { x.At = at.Add(time.Second) },
		func(x *model.Message) { x.Kind = model.KindImage },
		func(x *model.Message) { x.Text = "u" },
		func(x *model.Message) { x.FileName = "g" },
		func(x *model.Message) { x.Status = model.StatusRead },
		func(x *model.Message) { x.Edited = true },
		func(x *model.Message) { x.Forwarded = true },
		// M4: entities, deletion and reply target also change the bubble.
		func(x *model.Message) { x.Deleted = true },
		func(x *model.Message) { x.ReplyToID = "0" },
		func(x *model.Message) { x.ReplyToSender = "q" },
		func(x *model.Message) { x.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 1}} },
	}
	for i, f := range mut {
		x := m
		f(&x)
		if timelineRowEqual(r, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &x, FirstInGroup: true}) {
			t.Fatalf("mutation %d not detected", i)
		}
	}
	rowMut := []view.Row{
		{Kind: view.RowSeparator, Key: "m_1", Msg: &m, FirstInGroup: true},
		{Kind: view.RowMessage, Key: "m_2", Msg: &m, FirstInGroup: true},
		{Kind: view.RowMessage, Key: "m_1", Msg: &m},
		{Kind: view.RowMessage, Key: "m_1", Msg: &m, FirstInGroup: true, LastInGroup: true},
		{Kind: view.RowMessage, Key: "m_1", Msg: &m, FirstInGroup: true, Label: "x"},
		{Kind: view.RowMessage, Key: "m_1", FirstInGroup: true},
	}
	for i, o := range rowMut {
		if timelineRowEqual(r, o) {
			t.Fatalf("row mutation %d not detected", i)
		}
	}
	sep := view.Row{Kind: view.RowSeparator, Key: "d", Label: "Today"}
	if !timelineRowEqual(sep, sep) {
		t.Fatal("separator not equal to itself")
	}
	// Same entities in separate slices are equal.
	e1, e2 := m, m
	e1.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 1}}
	e2.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 1}}
	if !timelineRowEqual(view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &e1}, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &e2}) {
		t.Fatal("equal entities reported different")
	}
}

// M4: an edit that only changes formatting (same plain text) rebinds the row.
func TestDiffTimelineEntityOnlyEditRebinds(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	msgs := mkMsgs(chatA.ID, 3, now, "a")
	edited := append([]model.Message(nil), msgs...)
	edited[1].Edited = false // only the entities differ
	edited[1].Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 2}}
	d := diffTimeline(view.BuildRows(msgs, now), view.BuildRows(edited, now))
	if d.removed != 0 || len(d.added) != 0 || len(d.changed) != 1 || d.changed[0] != "m_"+edited[1].ID {
		t.Fatalf("diff = %+v", d)
	}
}

// Early statuses follow view.StatusAdvances: Failed only replaces Pending,
// both when remembered and when applied to an arriving message.
func TestControllerEarlyStatusFailedOnlyReplacesPending(t *testing.T) {
	h := newHarness(t, &stubBackend{fetch: pagedFetch(nil)})
	h.k.open(chatA)
	h.pump(1)
	st := func(id string, s model.MessageStatus) {
		h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{id}, NewStatus: s})
	}
	st("d", model.StatusDelivered)
	st("d", model.StatusFailed) // a delivered message cannot fail afterwards
	st("p", model.StatusPending)
	st("p", model.StatusFailed) // a pending one can
	st("f", model.StatusFailed)
	st("f", model.StatusSent) // Sent does not advance Failed
	if h.k.early["d"] != model.StatusDelivered || h.k.early["p"] != model.StatusFailed || h.k.early["f"] != model.StatusFailed {
		t.Fatalf("early = %v", h.k.early)
	}
	// Applying: a remembered Failed must not override a Sent message, but
	// does replace a Pending one.
	h.k.early = map[string]model.MessageStatus{"s": model.StatusFailed, "q": model.StatusFailed}
	got := h.k.withEarly([]model.Message{{ID: "s", Status: model.StatusSent}, {ID: "q", Status: model.StatusPending}})
	if got[0].Status != model.StatusSent || got[1].Status != model.StatusFailed {
		t.Fatalf("withEarly = %+v", got)
	}
	if len(h.k.early) != 0 {
		t.Fatalf("early not consumed: %v", h.k.early)
	}
}
