package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ---- doubles for the detached-window tests ----

// windowBackend serves FetchMessages, MessagesAround and MessagesAfter from
// one sorted history; gates (nil = open) hold a call until closed.
type windowBackend struct {
	liveBackend
	wmu        sync.Mutex
	all        []model.Message
	arounds    []string
	afters     []model.Cursor
	aroundErr  error
	afterErr   error
	aroundGate chan struct{}
	olderGate  chan struct{}
	newestGate chan struct{}
	afterGate  chan struct{}
	empty      bool // MessagesAround answers no messages and no error
	radius     int  // > 0 replaces the requested window radius
}

func newWindowBackend(all []model.Message) *windowBackend {
	b := &windowBackend{all: slices.Clone(all)}
	b.liveBackend.readDone = make(chan struct{}, 16)
	b.fetch = func(chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
		b.wmu.Lock()
		gate := b.olderGate
		if before == nil {
			gate = b.newestGate
		}
		cur := slices.Clone(b.all)
		b.wmu.Unlock()
		if gate != nil {
			<-gate
		}
		return pagedFetch(cur)(chatID, limit, before)
	}
	return b
}

func (b *windowBackend) add(ms ...model.Message) {
	b.wmu.Lock()
	defer b.wmu.Unlock()
	b.all = append(b.all, ms...)
	sort.SliceStable(b.all, func(i, j int) bool { return model.CursorOf(b.all[i]).Before(model.CursorOf(b.all[j])) })
}

func (b *windowBackend) MessagesAround(_ context.Context, _, id string, radius int) ([]model.Message, bool, bool, error) {
	b.wmu.Lock()
	b.arounds = append(b.arounds, id)
	gate, err, all := b.aroundGate, b.aroundErr, slices.Clone(b.all)
	b.wmu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, false, false, err
	}
	b.wmu.Lock()
	empty := b.empty
	if b.radius > 0 {
		radius = b.radius
	}
	b.wmu.Unlock()
	if empty {
		return nil, true, false, nil
	}
	i := slices.IndexFunc(all, func(m model.Message) bool { return m.ID == id })
	if i < 0 {
		return nil, false, false, model.ErrNotFound
	}
	if radius <= 0 {
		radius = model.DefaultWindowRadius
	}
	end := min(i+radius+1, len(all))
	return all[max(i-radius, 0):end], true, end < len(all), nil
}

func (b *windowBackend) MessagesAfter(_ context.Context, _ string, limit int, after model.Cursor) ([]model.Message, bool, error) {
	b.wmu.Lock()
	b.afters = append(b.afters, after)
	err, all, gate := b.afterErr, slices.Clone(b.all), b.afterGate
	b.wmu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, false, err
	}
	start := sort.Search(len(all), func(i int) bool { return after.Before(model.CursorOf(all[i])) })
	end := min(start+limit, len(all))
	return all[start:end], end < len(all), nil
}

func (b *windowBackend) counts() (arounds, afters, fetches int) {
	b.wmu.Lock()
	a, f := len(b.arounds), len(b.afters)
	b.wmu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	return a, f, len(b.fetches)
}

// winDone records the outcomes of a jump's done callback.
type winDone struct{ got []bool }

func (d *winDone) f(found bool) { d.got = append(d.got, found) }

func (d *winDone) want(t *testing.T, w ...bool) {
	t.Helper()
	if !slices.Equal(d.got, w) {
		t.Fatalf("done calls %v, want %v", d.got, w)
	}
}

// windowSetup opens chatA with 300 messages (a0000..a0299) loaded at the
// newest page.
func windowSetup(t *testing.T, unread int) (*harness, *fakeTimers, *windowBackend) {
	t.Helper()
	all := mkMsgs(chatA.ID, 300, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := newWindowBackend(all)
	h, ft := newLiveHarness(t, b)
	chat := chatA
	chat.Unread = unread
	h.openLoaded(chat)
	return h, ft, b
}

func lastDetached(t *testing.T, s *recSurface) bool {
	t.Helper()
	if len(s.detached) == 0 {
		t.Fatal("no setDetached call")
	}
	return s.detached[len(s.detached)-1]
}

func unreadIDs(k *chatController) []string {
	var out []string
	for id := range k.unread {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// ---- task 6: detached window ----

func TestShowWindowReplacesTimeline(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	var d winDone
	h.k.showWindow("a0100", d.f)
	h.pump(1)
	got := h.s.last(t)
	if got.upd != updWindow {
		t.Fatalf("upd %v, want window", got.upd)
	}
	ids := msgIDs(got.rows)
	if len(ids) != 51 || ids[0] != "a0075" || ids[50] != "a0125" {
		t.Fatalf("window ids %d [%s..%s]", len(ids), ids[0], ids[len(ids)-1])
	}
	if !h.k.hasMore || !h.k.hasNewer || !lastDetached(t, h.s) {
		t.Fatalf("hasMore %v hasNewer %v", h.k.hasMore, h.k.hasNewer)
	}
	if r := h.s.reveals; len(r) != 1 || r[0] != "m_a0100" {
		t.Fatalf("reveals %v", r)
	}
	d.want(t, true)
	// A target already in the timeline is revealed without a fetch.
	arounds, _, _ := b.counts()
	var d2 winDone
	h.k.showWindow("a0110", d2.f)
	d2.want(t, true)
	if a, _, _ := b.counts(); a != arounds {
		t.Fatal("window fetched for a loaded message")
	}
	if r := h.s.reveals; r[len(r)-1] != "m_a0110" {
		t.Fatalf("reveals %v", r)
	}
	// Older paging continues from the window's first message.
	if !h.k.loadOlder() {
		t.Fatal("older paging refused in a window")
	}
	h.pump(1)
	if f := b.lastFetch(t); f.before == nil || f.before.ID != "a0075" {
		t.Fatalf("older cursor %+v", f.before)
	}
	if ids := msgIDs(h.s.last(t).rows); ids[0] != "a0025" || ids[len(ids)-1] != "a0125" {
		t.Fatalf("after older page [%s..%s]", ids[0], ids[len(ids)-1])
	}
	// A window that reaches the newest message is not detached.
	var d3 winDone
	h.k.showWindow("a0290", d3.f)
	d3.want(t) // pending
	h.pump(1)
	d3.want(t, true)
	if h.k.hasNewer || lastDetached(t, h.s) {
		t.Fatal("window at the newest message is detached")
	}
}

func TestShowWindowGuardsAndErrors(t *testing.T) {
	// No chat open or no windower: false at once.
	var d winDone
	nb := &stubBackend{fetch: pagedFetch(nil)}
	h0 := newHarness(t, nb)
	h0.k.showWindow("x", d.f)
	h0.k.open(chatA)
	h0.pump(1)
	h0.k.showWindow("x", d.f)
	d.want(t, false, false)

	h, _, b := windowSetup(t, 0)
	calls := len(h.s.rows)
	// Unknown message: not found, timeline untouched.
	var d1 winDone
	h.k.showWindow("nope", d1.f)
	h.pump(1)
	d1.want(t, false)
	if len(h.s.rows) != calls || h.k.hasNewer {
		t.Fatal("not-found window changed the timeline")
	}
	// A failing backend: false, timeline untouched.
	b.wmu.Lock()
	b.aroundErr = errors.New("disk")
	b.wmu.Unlock()
	var d2 winDone
	h.k.showWindow("a0100", d2.f)
	h.pump(1)
	d2.want(t, false)
	if len(h.s.rows) != calls {
		t.Fatal("failed window changed the timeline")
	}
	// Closing (logout) ends a pending window load; the result is dropped.
	b.wmu.Lock()
	b.aroundErr = nil
	b.aroundGate = make(chan struct{})
	gate := b.aroundGate
	b.wmu.Unlock()
	var d3 winDone
	h.k.showWindow("a0100", d3.f)
	h.k.close()
	d3.want(t, false)
	close(gate)
	calls = len(h.s.rows)
	h.pump(1)
	if len(h.s.rows) != calls {
		t.Fatal("window published after close")
	}
}

func TestWindowDropsStaleOlderPage(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	b.wmu.Lock()
	b.olderGate = make(chan struct{})
	gate := b.olderGate
	b.wmu.Unlock()
	if !h.k.loadOlder() {
		t.Fatal("older page not requested")
	}
	var d winDone
	h.k.showWindow("a0100", d.f)
	h.pump(1) // the window
	d.want(t, true)
	if h.k.loadingOlder {
		t.Fatal("the old timeline's older page still blocks paging")
	}
	calls := len(h.s.rows)
	close(gate)
	h.pump(1) // the stale older page
	if len(h.s.rows) != calls {
		t.Fatal("older page of the replaced timeline published")
	}
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 51 || ids[0] != "a0075" {
		t.Fatalf("window changed by a stale page: %d from %s", len(ids), ids[0])
	}
	// A refresh in flight when the window arrives is deferred, not merged.
	b.wmu.Lock()
	b.olderGate = nil
	b.wmu.Unlock()
	h.k.showWindow("a0290", nil2(t)) // attached window
	h.pump(1)
	b.wmu.Lock()
	b.newestGate = make(chan struct{})
	gate = b.newestGate
	b.wmu.Unlock()
	h.k.refresh()
	h.k.showWindow("a0150", nil2(t))
	h.pump(1) // the window
	close(gate)
	h.pump(1) // the refresh result
	if !h.k.hasNewer {
		t.Fatal("not detached")
	}
	if ids := msgIDs(h.s.last(t).rows); ids[len(ids)-1] != "a0175" {
		t.Fatalf("newest page merged into the window: last %s", ids[len(ids)-1])
	}
	if !h.k.refreshAgain || h.k.refreshing {
		t.Fatal("the dropped refresh is not deferred")
	}
	h.noPending()
}

// nil2 is a done callback that ignores the outcome.
func nil2(*testing.T) func(bool) { return func(bool) {} }

func TestLoadNewerClearsDetached(t *testing.T) {
	h, ft, b := windowSetup(t, 0)
	if h.k.loadNewer() {
		t.Fatal("newer paging while attached")
	}
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	if !h.k.loadNewer() {
		t.Fatal("newer paging refused")
	}
	if h.k.loadNewer() {
		t.Fatal("second newer page while one is in flight")
	}
	h.pump(1)
	if _, a, _ := b.counts(); a != 1 || b.afters[0].ID != "a0125" {
		t.Fatalf("after cursors %v", b.afters)
	}
	got := h.s.last(t)
	if got.upd != updNewer {
		t.Fatalf("upd %v, want newer", got.upd)
	}
	if ids := msgIDs(got.rows); len(ids) != 101 || ids[100] != "a0175" || !h.k.hasNewer {
		t.Fatalf("after newer page: %d ids, last %s, detached %v", len(ids), ids[len(ids)-1], h.k.hasNewer)
	}
	// An error backs off before the next try.
	b.wmu.Lock()
	b.afterErr = errors.New("disk")
	b.wmu.Unlock()
	h.k.loadNewer()
	h.pump(1)
	if h.k.loadingNewer || h.k.loadNewer() {
		t.Fatal("newer paging not backed off after an error")
	}
	h.now = h.now.Add(olderRetryDelay + time.Millisecond)
	b.wmu.Lock()
	b.afterErr = nil
	b.wmu.Unlock()
	for h.k.hasNewer {
		if !h.k.loadNewer() {
			t.Fatal("newer paging stopped while detached")
		}
		h.pump(1)
	}
	if lastDetached(t, h.s) {
		t.Fatal("still detached at the newest message")
	}
	if ids := msgIDs(h.s.last(t).rows); ids[len(ids)-1] != "a0299" {
		t.Fatalf("last %s", ids[len(ids)-1])
	}
	if h.k.loadNewer() {
		t.Fatal("newer paging after reaching the newest")
	}
	// Attached again: live messages append and follow.
	in := model.Message{ID: "live", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now, Kind: model.KindText, Text: "x"}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	if got := h.s.last(t); got.upd != updNew || msgIDs(got.rows)[len(msgIDs(got.rows))-1] != "live" {
		t.Fatalf("live after reattach %v", got.upd)
	}
	_ = ft
}

func TestLoadNewerStaleAndGuards(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	h.k.loadNewer()
	h.k.showWindow("a0200", nil2(t)) // a new window before the page lands
	h.pump(2)                        // the newer page and the window, in either order
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 51 || ids[0] != "a0175" {
		t.Fatalf("stale newer page merged: %d from %s", len(ids), ids[0])
	}
	if h.k.loadingNewer {
		t.Fatal("stale newer page left paging blocked")
	}
	// No windower: no newer paging even if detached.
	h2 := newHarness(t, &stubBackend{fetch: pagedFetch(mkMsgs(chatA.ID, 3, h.now, "a"))})
	h2.k.open(chatA)
	h2.pump(1)
	h2.k.hasNewer = true
	if h2.k.loadNewer() {
		t.Fatal("newer paging without a windower")
	}
	_ = b
}

func TestLiveMessageWhileDetachedMarkedUnreadNotShown(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	calls := len(h.s.rows)
	in := model.Message{ID: "live1", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now, Kind: model.KindText, Text: "x"}
	mine := model.Message{ID: "live2", ChatID: chatA.ID, FromMe: true, At: h.now.Add(time.Second), Kind: model.KindText, Status: model.StatusSent}
	b.add(in, mine)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &mine}) // from our phone
	if len(h.s.rows) != calls || h.k.has("live1") || h.k.has("live2") {
		t.Fatal("live message shown in a detached window")
	}
	if got := unreadIDs(h.k); !slices.Equal(got, []string{"live1"}) {
		t.Fatalf("unread %v", got)
	}
	// A message of the window is still updated in place.
	edit := rowByID(t, h.s.last(t).rows, "a0100")
	edit.Text, edit.Edited = "edited", true
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &edit})
	got := h.s.last(t)
	if got.upd != updInPlace || rowByID(t, got.rows, "a0100").Text != "edited" {
		t.Fatalf("in-window update %v", got.upd)
	}
	// A retimed message of the window does not follow the bottom.
	re := rowByID(t, got.rows, "a0110")
	re.At = re.At.Add(30 * time.Second)
	h.k.apply(model.Event{Type: model.EventMessageUpdate, Message: &re})
	if got := h.s.last(t); got.upd != updInPlace {
		t.Fatalf("retime while detached upd %v", got.upd)
	}
	// Paging newer brings the live messages in order; the unread one is
	// acknowledged once seen.
	for h.k.hasNewer {
		h.k.loadNewer()
		h.pump(1)
	}
	ids := msgIDs(h.s.last(t).rows)
	if ids[len(ids)-2] != "live1" || ids[len(ids)-1] != "live2" {
		t.Fatalf("tail %v", ids[len(ids)-3:])
	}
}

func TestRefreshDeferredWhileDetached(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0200", nil2(t))
	h.pump(1)
	_, _, fetches := b.counts()
	h.k.refresh()
	h.k.refresh()
	h.noPending()
	if _, _, f := b.counts(); f != fetches || !h.k.refreshAgain {
		t.Fatalf("refresh while detached fetched (%d→%d) or was forgotten", fetches, f)
	}
	// Reaching the newest page runs the deferred refresh once.
	for h.k.hasNewer {
		h.k.loadNewer()
		h.pump(1)
	}
	h.pump(1) // the refresh
	if _, _, f := b.counts(); f != fetches+1 || h.k.refreshAgain {
		t.Fatalf("deferred refresh: fetches %d→%d, again %v", fetches, f, h.k.refreshAgain)
	}
	h.noPending()
}

func TestReturnToLatestKeepsReadState(t *testing.T) {
	h, ft, b := windowSetup(t, 3) // a0297..a0299 unread
	if got := unreadIDs(h.k); !slices.Equal(got, []string{"a0297", "a0298", "a0299"}) {
		t.Fatalf("seeded %v", got)
	}
	// a0299 seen and acknowledged; a0298 seen, its batch still waiting.
	h.k.markVisible([]string{"a0299"}, true)
	ft.fire()
	<-b.readDone
	h.k.markVisible([]string{"a0298"}, true)
	// The window replaces the timeline: the waiting batch goes out now.
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	<-b.readDone
	if calls := b.readCalls(); len(calls) != 2 || !slices.Equal(calls[1], []string{"a0298"}) {
		t.Fatalf("receipts %v", calls)
	}
	in := model.Message{ID: "live1", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now, Kind: model.KindText, Text: "x"}
	b.add(in)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})

	loading := len(h.s.loading)
	h.k.returnToLatest()
	if len(h.s.loading) != loading+1 || !h.s.loading[loading] {
		t.Fatal("no spinner while the newest page loads")
	}
	h.k.returnToLatest() // a second click while loading: ignored
	h.pump(1)
	h.noPending()
	if f := b.lastFetch(t); f.before != nil {
		t.Fatal("return did not fetch the newest page")
	}
	got := h.s.last(t)
	if got.upd != updReset || lastDetached(t, h.s) || h.k.hasNewer {
		t.Fatalf("return: upd %v detached %v", got.upd, h.k.hasNewer)
	}
	if ids := msgIDs(got.rows); ids[len(ids)-1] != "live1" || len(ids) != chatPageSize {
		t.Fatalf("latest page %d ids, last %s", len(ids), ids[len(ids)-1])
	}
	// Not re-seeded: acknowledged rows stay read.
	if got := unreadIDs(h.k); !slices.Equal(got, []string{"a0297", "live1"}) {
		t.Fatalf("unread after return %v", got)
	}
	// Attached: nothing to return to.
	calls := len(h.s.rows)
	h.k.returnToLatest()
	h.noPending()
	if len(h.s.rows) != calls {
		t.Fatal("return while attached refetched")
	}
}

func TestSendWhileDetachedReturnsFirst(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	b.send = func(chatID, text string) (model.Message, error) {
		m := model.Message{ID: "s1", ChatID: chatID, FromMe: true, At: h.now.Add(time.Hour), Kind: model.KindText, Text: text, Status: model.StatusPending}
		return m, nil
	}
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	_, _, fetches := b.counts()
	if !h.k.send("hi") {
		t.Fatal("send refused")
	}
	if h.k.hasNewer {
		t.Fatal("still detached after send")
	}
	h.pump(2) // newest page and send result, in either order
	if _, _, f := b.counts(); f != fetches+1 {
		t.Fatalf("fetches %d→%d", fetches, f)
	}
	ids := msgIDs(h.s.last(t).rows)
	if len(ids) != chatPageSize+1 || ids[len(ids)-1] != "s1" || ids[0] != "a0250" {
		t.Fatalf("after send: %d ids [%s..%s]", len(ids), ids[0], ids[len(ids)-1])
	}
	// Another path's send (media, poll): its pending echo returns too.
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	echo := model.Message{ID: "s2", ChatID: chatA.ID, FromMe: true, At: h.now.Add(2 * time.Hour), Kind: model.KindImage, Status: model.StatusPending}
	b.add(echo)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &echo})
	if h.k.hasNewer {
		t.Fatal("pending echo did not return to latest")
	}
	h.pump(1)
	if ids := msgIDs(h.s.last(t).rows); ids[len(ids)-1] != "s2" {
		t.Fatalf("echo not at the end: %v", ids[len(ids)-3:])
	}
}

func TestNewJumpSupersedesWindow(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	b.wmu.Lock()
	b.aroundGate = make(chan struct{})
	gate := b.aroundGate
	b.wmu.Unlock()
	var d1, d2 winDone
	h.k.showWindow("a0100", d1.f)
	h.k.showWindow("a0200", d2.f)
	d1.want(t, false)
	close(gate)
	h.pump(2)
	d2.want(t, true)
	d1.want(t, false)
	if ids := msgIDs(h.s.last(t).rows); len(ids) != 51 || ids[25] != "a0200" {
		t.Fatalf("window centre %s", ids[25])
	}
	if n := len(h.s.reveals); n != 1 || h.s.reveals[0] != "m_a0200" {
		t.Fatalf("reveals %v", h.s.reveals)
	}
	// A chat switch ends a pending window too.
	b.wmu.Lock()
	b.aroundGate = make(chan struct{})
	gate = b.aroundGate
	b.wmu.Unlock()
	var d3 winDone
	h.k.showWindow("a0050", d3.f)
	h.k.open(chatB)
	d3.want(t, false)
	close(gate)
	h.pump(2)
	if h.k.hasNewer || h.k.chat.ID != chatB.ID {
		t.Fatal("stale window applied to another chat")
	}
	// A plain jump to a loaded message of a window reveals it, still detached.
	h.k.open(chatA)
	h.pump(1)
	b.wmu.Lock()
	b.aroundGate = nil
	b.wmu.Unlock()
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	var d4 winDone
	h.k.jump("a0090", d4.f)
	d4.want(t, true)
	if !h.k.hasNewer {
		t.Fatal("jump inside the window reattached")
	}
}

// Opening a window before the chat's first page arrived waits for it: the
// late first page must not replace the window.
func TestWindowWaitsForFirstPage(t *testing.T) {
	all := mkMsgs(chatA.ID, 300, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := newWindowBackend(all)
	h, _ := newLiveHarness(t, b)
	h.k.open(chatA)
	var d winDone
	h.k.showWindow("a0100", d.f)
	h.pump(1) // first page → window request
	h.pump(1) // window
	d.want(t, true)
	if got := h.s.last(t); got.upd != updWindow || msgIDs(got.rows)[25] != "a0100" {
		t.Fatalf("window %v", got.upd)
	}
}

// ---- task 9: jumps beyond the loaded pages ----

func TestJumpFallsBackToWindow(t *testing.T) {
	all := mkMsgs(chatA.ID, 3000, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := newWindowBackend(all)
	h, _ := newLiveHarness(t, b)
	h.openLoaded(chatA)
	var d winDone
	h.k.jump("a0010", d.f)
	for range jumpPagesBeforeWindow {
		h.pump(1) // older pages
	}
	h.pump(1) // the window
	d.want(t, true)
	arounds, _, fetches := b.counts()
	if arounds != 1 || fetches != 1+jumpPagesBeforeWindow {
		t.Fatalf("arounds %d fetches %d", arounds, fetches)
	}
	if !h.k.hasNewer || h.s.reveals[len(h.s.reveals)-1] != "m_a0010" {
		t.Fatal("not revealed in a window")
	}

	// Not stored locally: older paging goes on (the phone may have it).
	h2, _ := newLiveHarness(t, b)
	h2.openLoaded(chatA)
	var d2 winDone
	h2.k.jump("gone", d2.f)
	for range jumpPagesBeforeWindow {
		h2.pump(1)
	}
	h2.pump(1) // window: not found
	for range maxJumpPages - jumpPagesBeforeWindow {
		h2.pump(1)
	}
	d2.want(t, false)
	h2.noPending()

	// Without a windower, paging is the only way (maxJumpPages).
	h3, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h3.openLoaded(chatA)
	var d3 winDone
	h3.k.jump("a0010", d3.f)
	for range maxJumpPages {
		h3.pump(1)
	}
	d3.want(t, false)

	// A window error ends the jump.
	b.wmu.Lock()
	b.aroundErr = fmt.Errorf("disk")
	b.wmu.Unlock()
	h4, _ := newLiveHarness(t, b)
	h4.openLoaded(chatA)
	var d4 winDone
	h4.k.jump("a0010", d4.f)
	for range jumpPagesBeforeWindow + 1 {
		h4.pump(1)
	}
	d4.want(t, false)
}

func TestWindowEdgeCases(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	// No messages and no error counts as not found.
	b.wmu.Lock()
	b.empty = true
	b.wmu.Unlock()
	var d winDone
	h.k.showWindow("a0100", d.f)
	h.pump(1)
	d.want(t, false)
	b.wmu.Lock()
	b.empty = false
	b.wmu.Unlock()

	// A live message that lands while an attached window is read is kept.
	b.wmu.Lock()
	b.aroundGate = make(chan struct{})
	gate := b.aroundGate
	b.radius = 60
	b.wmu.Unlock()
	h.k.showWindow("a0245", nil2(t))
	in := model.Message{ID: "late", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now, Kind: model.KindText, Text: "x"}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	close(gate)
	h.pump(1)
	if ids := msgIDs(h.s.last(t).rows); ids[len(ids)-1] != "late" || h.k.hasNewer {
		t.Fatalf("live message lost by an attached window: %v", ids[len(ids)-2:])
	}
	b.wmu.Lock()
	b.aroundGate, b.radius = nil, 0
	b.wmu.Unlock()

	// Typing ends when the typer's message arrives while detached.
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: chatA.ID, SenderID: chatA.ID, Typing: true})
	if lastTyping(t, h.s) == "" {
		t.Fatal("typing not shown")
	}
	in2 := model.Message{ID: "late2", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now.Add(time.Second), Kind: model.KindText}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in2})
	if lastTyping(t, h.s) != "" {
		t.Fatal("typing line kept after the typer's message")
	}
	// A message inside the window's range is inserted in place (history).
	hist := model.Message{ID: "hist", ChatID: chatA.ID, SenderID: chatA.ID, At: rowByID(t, h.s.last(t).rows, "a0100").At.Add(time.Second), Kind: model.KindText}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &hist})
	if got := h.s.last(t); got.upd != updInPlace || !h.k.has("hist") {
		t.Fatalf("in-range message: upd %v", got.upd)
	}

	// A newer page of a previous chat generation is dropped.
	b.wmu.Lock()
	b.afterGate = make(chan struct{})
	gate = b.afterGate
	b.wmu.Unlock()
	h.k.loadNewer()
	h.k.open(chatA)
	h.pump(1) // first page
	calls := len(h.s.rows)
	close(gate)
	h.pump(1)
	if len(h.s.rows) != calls || h.k.loadingNewer {
		t.Fatal("stale newer page applied")
	}

	// A plain jump waits for an older page in flight, then pages on.
	b.wmu.Lock()
	b.olderGate = make(chan struct{})
	gate = b.olderGate
	b.wmu.Unlock()
	h.k.loadOlder()
	var d2 winDone
	h.k.jump("a0230", d2.f)
	d2.want(t)
	close(gate)
	h.pump(1)
	d2.want(t, true)
	// A jump from a previous generation that comes back ends with false.
	b.wmu.Lock()
	b.olderGate = make(chan struct{})
	gate = b.olderGate
	b.wmu.Unlock()
	h.k.loadOlder()
	var d3 winDone
	h.k.jump("a0010", d3.f)
	j := h.k.jumping
	h.k.gen++ // as if reopened without ending the jump
	h.k.continueJump()
	d3.want(t, false)
	if h.k.jumping != nil || j == nil {
		t.Fatal("stale jump kept")
	}
	close(gate)
	h.pump(1)
}

// ---- review: detached windows and late results ----

// A send's result that lands after a search window opened (the send began
// while attached) is not appended to the detached window: newer paging
// would start after it and the history between the window and the sent
// message would never load. Paging brings it in order.
func TestSentResultWhileDetachedWaitsForPaging(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	gate := make(chan struct{})
	b.send = func(chatID, text string) (model.Message, error) {
		<-gate
		m := model.Message{ID: "s1", ChatID: chatID, FromMe: true, At: h.now.Add(time.Hour), Kind: model.KindText, Text: text, Status: model.StatusFailed}
		b.add(m)
		return m, nil
	}
	if !h.k.send("hi") { // attached: nothing to return from
		t.Fatal("send refused")
	}
	h.k.showWindow("a0100", nil2(t))
	h.pump(1) // the window
	if !h.k.hasNewer {
		t.Fatal("not detached")
	}
	calls := len(h.s.rows)
	close(gate)
	h.pump(1) // the send result
	if h.k.has("s1") || len(h.s.rows) != calls {
		t.Fatalf("send result shown in the detached window: %v", msgIDs(h.s.last(t).rows)[50:])
	}
	if !h.k.hasNewer {
		t.Fatal("send result reattached the window")
	}
	for h.k.hasNewer {
		if !h.k.loadNewer() {
			t.Fatal("newer paging stuck")
		}
		h.pump(1)
	}
	h.pump(1) // the reconciling refresh (the result was dropped while detached)
	h.noPending()
	ids := msgIDs(h.s.last(t).rows)
	if len(ids) != 226 || ids[0] != "a0075" || ids[len(ids)-2] != "a0299" || ids[len(ids)-1] != "s1" {
		t.Fatalf("timeline %d ids [%s..%s]", len(ids), ids[0], ids[len(ids)-1])
	}
	for i := 1; i < len(ids)-1; i++ {
		if ids[i] != fmt.Sprintf("a%04d", 75+i) {
			t.Fatalf("hole at %d: %s", i, ids[i])
		}
	}
}

// A send result for a message inside the window's range (or already
// shown) is updated in place and does not pull the window to the bottom.
func TestSentResultInsideWindowInPlace(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	at := rowByID(t, h.s.last(t).rows, "a0110").At.Add(time.Second)
	m := model.Message{ID: "s2", ChatID: chatA.ID, FromMe: true, At: at, Kind: model.KindText, Text: "x", Status: model.StatusSent}
	b.add(m)
	h.k.sent(h.k.gen, chatA.ID, "x", m, nil)
	if got := h.s.last(t); !h.k.has("s2") || got.upd != updInPlace {
		t.Fatalf("in-range send result: shown %v upd %v", h.k.has("s2"), got.upd)
	}
	// Attached: the result appends and follows the bottom.
	h2, _, _ := windowSetup(t, 0)
	m2 := model.Message{ID: "s3", ChatID: chatA.ID, FromMe: true, At: h2.now.Add(time.Hour), Kind: model.KindText, Status: model.StatusSent}
	h2.k.sent(h2.k.gen, chatA.ID, "x", m2, nil)
	if got := h2.s.last(t); got.upd != updSent || msgIDs(got.rows)[len(msgIDs(got.rows))-1] != "s3" {
		t.Fatalf("attached send result upd %v", got.upd)
	}
}

// A row that lands after the window's end without paging (a message of
// the window retimed by its send's server time) does not move the newer
// paging cursor: the messages between the window's end and it still load.
func TestStrayRowKeepsNewerCursor(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	re := rowByID(t, h.s.last(t).rows, "a0110")
	re.At = h.now.Add(2 * time.Hour) // after every stored message
	h.k.apply(model.Event{Type: model.EventMessageUpdate, Message: &re})
	if ids := msgIDs(h.s.last(t).rows); ids[len(ids)-1] != "a0110" {
		t.Fatalf("retimed row not at the end: %v", ids[len(ids)-2:])
	}
	// A live message between the window's end and the stray row is not
	// shown either: it is after the window.
	in := model.Message{ID: "live1", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now.Add(time.Hour), Kind: model.KindText, Text: "x"}
	b.add(in)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	if h.k.has("live1") {
		t.Fatal("live message after the window's end shown")
	}
	if !h.k.loadNewer() {
		t.Fatal("no newer page")
	}
	h.pump(1)
	if _, a, _ := b.counts(); a != 1 || b.afters[0].ID != "a0125" {
		t.Fatalf("newer cursor %v, want after a0125", b.afters)
	}
	if !h.k.has("a0126") || !h.k.has("a0175") {
		t.Fatal("history after the window's end not loaded")
	}
	if !h.k.loadNewer() {
		t.Fatal("no second newer page")
	}
	h.pump(1)
	if b.afters[1].ID != "a0175" {
		t.Fatalf("second newer cursor %v", b.afters[1])
	}
}

// waitAfters waits until the backend has read n newer pages.
func waitAfters(t *testing.T, b *windowBackend, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, a, _ := b.counts(); a >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("newer page %d never read", n)
		}
		time.Sleep(time.Millisecond)
	}
}

// A live message stored after the last newer page was read, and applied
// while the window was still detached, is not lost when that page
// reattaches the timeline: the attach reconciles with the newest page.
// It stays unread and its receipt goes out once it is seen.
func TestLiveMessageNotLostAtReattach(t *testing.T) {
	h, ft, b := windowSetup(t, 0)
	h.k.showWindow("a0230", nil2(t))
	h.pump(1)
	if !h.k.hasNewer {
		t.Fatal("not detached")
	}
	b.wmu.Lock()
	b.afterGate = make(chan struct{})
	gate := b.afterGate
	b.wmu.Unlock()
	if !h.k.loadNewer() {
		t.Fatal("no newer page")
	}
	waitAfters(t, b, 1) // the page was read; its post is held
	in := model.Message{ID: "live1", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now.Add(time.Hour), Kind: model.KindText, Text: "x"}
	b.add(in) // stored after the read
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	close(gate)
	h.pump(1) // the last newer page: attached
	if h.k.hasNewer {
		t.Fatal("still detached")
	}
	h.pump(1) // the reconciling refresh
	h.noPending()
	if !h.k.has("live1") {
		t.Fatalf("live1 lost: timeline ends at %s", h.k.msgs[len(h.k.msgs)-1].ID)
	}
	if got := unreadIDs(h.k); !slices.Equal(got, []string{"live1"}) {
		t.Fatalf("unread %v", got)
	}
	h.k.markVisible([]string{"a0299", "live1"}, true)
	ft.fire()
	<-b.readDone
	if calls := b.readCalls(); len(calls) != 1 || !slices.Equal(calls[0], []string{"live1"}) {
		t.Fatalf("receipts %v", calls)
	}
	if h.k.refreshAgain || h.k.refreshing {
		t.Fatal("refresh left pending")
	}
}

// The same race on the other attach paths: a window that reaches the
// newest message, and Return to latest.
func TestLiveMessageNotLostOnOtherAttaches(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	b.wmu.Lock()
	b.aroundGate = make(chan struct{})
	gate := b.aroundGate
	b.wmu.Unlock()
	h.k.showWindow("a0290", nil2(t)) // reaches the newest message
	deadline := time.Now().Add(5 * time.Second)
	for a, _, _ := b.counts(); a < 2; a, _, _ = b.counts() {
		if time.Now().After(deadline) {
			t.Fatal("window never read")
		}
		time.Sleep(time.Millisecond)
	}
	in := model.Message{ID: "live1", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now.Add(time.Hour), Kind: model.KindText, Text: "x"}
	b.add(in) // stored after the window was read
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	close(gate)
	h.pump(1) // the attached window
	if h.k.hasNewer {
		t.Fatal("detached")
	}
	h.pump(1) // the reconciling refresh
	h.noPending()
	if !h.k.has("live1") || !slices.Contains(unreadIDs(h.k), "live1") {
		t.Fatalf("live1 shown %v, unread %v", h.k.has("live1"), unreadIDs(h.k))
	}

	// Return to latest fetches the newest page anyway: no second fetch.
	b.wmu.Lock()
	b.aroundGate = nil
	b.wmu.Unlock()
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	in2 := model.Message{ID: "live2", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now.Add(2 * time.Hour), Kind: model.KindText, Text: "y"}
	b.add(in2)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in2})
	_, _, fetches := b.counts()
	h.k.returnToLatest()
	h.pump(1)
	h.noPending()
	if _, _, f := b.counts(); f != fetches+1 || !h.k.has("live2") || h.k.refreshAgain {
		t.Fatalf("return: fetches %d→%d, live2 %v, again %v", fetches, f, h.k.has("live2"), h.k.refreshAgain)
	}
}

// A refresh deferred while detached runs when a new window reaching the
// newest message attaches the timeline.
func TestDeferredRefreshRunsOnAttachedWindow(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	h.k.refresh()
	if !h.k.refreshAgain {
		t.Fatal("not deferred")
	}
	_, _, fetches := b.counts()
	h.k.showWindow("a0290", nil2(t))
	h.pump(1)
	if h.k.hasNewer {
		t.Fatal("detached")
	}
	h.pump(1) // the deferred refresh
	h.noPending()
	if _, _, f := b.counts(); f != fetches+1 || h.k.refreshAgain {
		t.Fatalf("deferred refresh: fetches %d→%d, again %v", fetches, f, h.k.refreshAgain)
	}
	// A detached window keeps it deferred.
	h.k.showWindow("a0100", nil2(t))
	h.pump(1)
	h.k.refresh()
	h.k.showWindow("a0150", nil2(t))
	h.pump(1)
	h.noPending()
	if !h.k.refreshAgain {
		t.Fatal("deferred refresh lost by a detached window")
	}
}

// Sending or Return to latest while a jump is pending ends it as
// superseded (the Host's jump count moves on, as for a newer jump), so its
// caller shows no "could not open" toast.
func TestUserSupersededJumpIsCancelled(t *testing.T) {
	h, _, b := windowSetup(t, 0)
	b.send = func(chatID, text string) (model.Message, error) {
		return model.Message{ID: "s1", ChatID: chatID, FromMe: true, At: h.now.Add(time.Hour), Kind: model.KindText, Text: text, Status: model.StatusSent}, nil
	}
	host := h.k.c.host()
	for _, act := range []struct {
		name string
		f    func()
	}{
		{"return to latest", h.k.returnToLatest},
		{"send", func() { h.k.send("hi") }},
	} {
		h.k.showWindow("a0100", nil2(t))
		h.pump(1) // detached
		b.wmu.Lock()
		b.aroundGate = make(chan struct{})
		gate := b.aroundGate
		b.wmu.Unlock()
		var d winDone
		h.k.showWindow("a0200", d.f) // a search result loading
		jumps := host.jumps
		act.f()
		d.want(t, false)
		if host.jumps == jumps || h.k.jumping != nil {
			t.Fatalf("%s: jump not cancelled as superseded (jumps %d→%d)", act.name, jumps, host.jumps)
		}
		close(gate)
		h.pump(2) // the dropped window and the newest page
		if act.name == "send" {
			h.pump(1) // the send result
		}
		if h.k.hasNewer {
			t.Fatalf("%s: a superseded window was shown", act.name)
		}
		b.wmu.Lock()
		b.aroundGate = nil
		b.wmu.Unlock()
	}
	// Nothing pending: nothing counted.
	jumps := host.jumps
	h.k.cancelJump()
	if host.jumps != jumps {
		t.Fatal("cancel without a jump counted one")
	}
}

// A send while a jump is still loading in an attached timeline (a search
// result's window in flight, a quote paging older history that may end in
// a window) supersedes it: the window must not land over the sent message.
func TestSendWhileAttachedCancelsLoadingJump(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start func(h *harness, b *windowBackend, done func(bool)) chan struct{}
	}{
		{"search window", func(h *harness, b *windowBackend, done func(bool)) chan struct{} {
			b.wmu.Lock()
			b.aroundGate = make(chan struct{})
			gate := b.aroundGate
			b.wmu.Unlock()
			h.k.showWindow("a0100", done)
			return gate
		}},
		{"paging jump", func(h *harness, b *windowBackend, done func(bool)) chan struct{} {
			b.wmu.Lock()
			b.olderGate = make(chan struct{})
			gate := b.olderGate
			b.wmu.Unlock()
			h.k.jump("a0100", done)
			return gate
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, b := windowSetup(t, 0)
			b.send = func(chatID, text string) (model.Message, error) {
				m := model.Message{ID: "s1", ChatID: chatID, FromMe: true, At: h.now.Add(time.Hour), Kind: model.KindText, Text: text, Status: model.StatusSent}
				b.add(m)
				return m, nil
			}
			host := h.k.c.host()
			var d winDone
			gate := tc.start(h, b, d.f)
			if h.k.jumping == nil || h.k.hasNewer {
				t.Fatal("no jump loading in an attached timeline")
			}
			jumps := host.jumps
			if !h.k.send("hi") {
				t.Fatal("send refused")
			}
			d.want(t, false)
			if host.jumps == jumps || h.k.jumping != nil {
				t.Fatalf("jump not cancelled as superseded (jumps %d→%d)", jumps, host.jumps)
			}
			close(gate)
			h.pump(2) // the send result and the dropped window / older page
			if h.k.hasNewer || !h.k.has("s1") {
				t.Fatalf("sent message hidden: detached %v, has s1 %v", h.k.hasNewer, h.k.has("s1"))
			}
		})
	}
}
