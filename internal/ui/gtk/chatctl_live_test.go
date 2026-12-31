package gtkui

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// ---- doubles for the live-behaviour tests ----

// liveBackend records MarkRead calls and answers ContactName lookups.
type liveBackend struct {
	stubBackend
	rmu      sync.Mutex
	reads    [][]string
	readErr  error
	names    map[string]string
	nameErr  error
	lookups  []string
	readDone chan struct{}
	self     string
}

func (b *liveBackend) Self(context.Context) (model.Profile, error) {
	if b.self == "" {
		return model.Profile{}, errors.New("not logged in")
	}
	return model.Profile{JID: b.self}, nil
}

func (b *liveBackend) MarkRead(_ context.Context, _ string, ids []string) error {
	b.rmu.Lock()
	b.reads = append(b.reads, slices.Clone(ids))
	err := b.readErr
	done := b.readDone
	b.rmu.Unlock()
	if done != nil {
		done <- struct{}{}
	}
	return err
}

func (b *liveBackend) ContactName(_ context.Context, jid string) (string, error) {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	b.lookups = append(b.lookups, jid)
	return b.names[jid], b.nameErr
}

func (b *liveBackend) readCalls() [][]string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	return slices.Clone(b.reads)
}

// fakeTimers is a manual afterFunc.
type fakeTimers struct{ ts []*fakeTimer }

type fakeTimer struct {
	d             time.Duration
	f             func()
	stopped, done bool
}

func (ft *fakeTimers) after(d time.Duration, f func()) func() {
	t := &fakeTimer{d: d, f: f}
	ft.ts = append(ft.ts, t)
	return func() { t.stopped = true }
}

// live returns the timers that are armed.
func (ft *fakeTimers) live() []*fakeTimer {
	var out []*fakeTimer
	for _, t := range ft.ts {
		if !t.stopped && !t.done {
			out = append(out, t)
		}
	}
	return out
}

// fire runs every armed timer once.
func (ft *fakeTimers) fire() {
	for _, t := range ft.live() {
		t.done = true
		t.f()
	}
}

func newLiveHarness(t *testing.T, b model.Backend) (*harness, *fakeTimers) {
	t.Helper()
	h := newHarness(t, b)
	ft := &fakeTimers{}
	h.k.after = ft.after
	return h, ft
}

// openLoaded opens chat and delivers its first page.
func (h *harness) openLoaded(chat model.Chat) {
	h.t.Helper()
	h.k.open(chat)
	h.pump(1)
	if !h.k.loaded {
		h.t.Fatal("first page not loaded")
	}
}

func rowByID(t *testing.T, rows []view.Row, id string) model.Message {
	t.Helper()
	for _, r := range rows {
		if r.Kind == view.RowMessage && r.Msg.ID == id {
			return *r.Msg
		}
	}
	t.Fatalf("no row %s", id)
	return model.Message{}
}

func lastTyping(t *testing.T, s *recSurface) string {
	t.Helper()
	if len(s.typing) == 0 {
		t.Fatal("no setTyping call")
	}
	return s.typing[len(s.typing)-1]
}

var groupChat = model.Chat{ID: "120363000000000001@g.us", Name: "Family", Kind: model.ChatGroup}

const (
	dadJID  = "919800000001@s.whatsapp.net"
	momJID  = "919800000002@s.whatsapp.net"
	unclJID = "919800000003@s.whatsapp.net"
)

// groupMsgs: 10 messages alternating between Dad, Mom and me.
func groupMsgs(end time.Time) []model.Message {
	all := mkMsgs(groupChat.ID, 10, end, "g")
	for i := range all {
		switch i % 3 {
		case 0:
			all[i].SenderID, all[i].SenderName = dadJID, "Dad"
		case 1:
			all[i].SenderID, all[i].SenderName = momJID, "+91 98000 00002" // number-only fallback
		default:
			all[i].FromMe, all[i].SenderID, all[i].SenderName = true, "me@s.whatsapp.net", "You"
		}
	}
	return all
}

// ---- edits and deletes ----

func TestControllerEditEvent(t *testing.T) {
	all := mkMsgs(chatA.ID, 5, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	all[2].FromMe, all[2].Status = true, model.StatusRead
	h, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h.openLoaded(chatA)
	calls := len(h.s.rows)

	edited := all[2]
	edited.Text, edited.Edited, edited.Status = "fixed *typo*", true, model.StatusSent
	edited.Text, edited.Entities = textfmt.Parse("fixed *typo*", nil)
	h.k.apply(model.Event{Type: model.EventMessageUpdate, ChatID: chatA.ID, MessageIDs: []string{edited.ID}, Message: &edited})
	got := h.s.last(t)
	if got.upd != updInPlace {
		t.Fatalf("upd %v", got.upd)
	}
	m := rowByID(t, got.rows, edited.ID)
	if m.Text != "fixed typo" || !m.Edited || len(m.Entities) != 1 || m.Status != model.StatusRead {
		t.Fatalf("edited row %+v", m)
	}
	calls = len(h.s.rows)

	// Ignored: other chat, no message (poll tally), unknown ID.
	other := edited
	other.ChatID = chatB.ID
	unknown := edited
	unknown.ID = "zz"
	for _, ev := range []model.Event{
		{Type: model.EventMessageUpdate, ChatID: chatB.ID, Message: &other},
		{Type: model.EventMessageUpdate, ChatID: chatA.ID, MessageIDs: []string{all[1].ID}},
		{Type: model.EventMessageUpdate, ChatID: chatA.ID, Message: &unknown},
	} {
		h.k.apply(ev)
	}
	if len(h.s.rows) != calls {
		t.Fatal("ignored edit published rows")
	}
}

func TestControllerDeleteEvent(t *testing.T) {
	all := mkMsgs(chatA.ID, 5, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	h, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h.openLoaded(chatA)

	h.k.apply(model.Event{Type: model.EventMessageDeleted, ChatID: chatA.ID, MessageIDs: []string{all[1].ID, all[3].ID}})
	got := h.s.last(t)
	if got.upd != updInPlace {
		t.Fatalf("upd %v", got.upd)
	}
	if !rowByID(t, got.rows, all[1].ID).Deleted || !rowByID(t, got.rows, all[3].ID).Deleted || rowByID(t, got.rows, all[2].ID).Deleted {
		t.Fatal("wrong rows deleted")
	}
	text, _, _ := view.BubbleRich(rowByID(t, got.rows, all[1].ID))
	if text != "🚫 This message was deleted" {
		t.Fatalf("deleted bubble %q", text)
	}
	calls := len(h.s.rows)
	h.k.apply(model.Event{Type: model.EventMessageDeleted, ChatID: chatA.ID, MessageIDs: []string{all[1].ID, "zz"}})
	h.k.apply(model.Event{Type: model.EventMessageDeleted, ChatID: chatB.ID, MessageIDs: []string{all[2].ID}})
	if len(h.s.rows) != calls {
		t.Fatal("no-op delete published rows")
	}
	// Before the first page: the change is kept but not published.
	h.k.open(chatB)
	n := len(h.s.rows)
	h.k.apply(model.Event{Type: model.EventMessageDeleted, ChatID: chatB.ID, MessageIDs: []string{"x"}})
	if len(h.s.rows) != n {
		t.Fatal("published before load")
	}
	h.pump(1)
}

func TestControllerClosedIgnoresEvents(t *testing.T) {
	h, _ := newLiveHarness(t, &stubBackend{})
	for _, ty := range []model.EventType{model.EventMessageUpdate, model.EventMessageDeleted, model.EventTyping} {
		h.k.apply(model.Event{Type: ty, ChatID: chatA.ID, SenderID: dadJID, Typing: true})
	}
	h.k.refresh()
	h.k.markVisible([]string{"x"}, true)
	if len(h.s.rows)+len(h.s.typing) != 0 {
		t.Fatal("closed controller touched the surface")
	}
	h.noPending()
}

// ---- typing ----

func TestControllerTyping(t *testing.T) {
	b := &liveBackend{stubBackend: stubBackend{fetch: pagedFetch(groupMsgs(time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)))}}
	h, ft := newLiveHarness(t, b)
	h.openLoaded(groupChat)
	if lastTyping(t, h.s) != "" {
		t.Fatal("typing line on open")
	}
	typing := func(sender string, on bool) {
		h.k.apply(model.Event{Type: model.EventTyping, ChatID: groupChat.ID, SenderID: sender, Typing: on})
	}
	typing(dadJID, true)
	if got := lastTyping(t, h.s); got != "Dad is typing…" {
		t.Fatalf("one typer %q", got)
	}
	if l := ft.live(); len(l) != 1 || l[0].d != view.TypingTimeout {
		t.Fatalf("expiry timer %+v", l)
	}
	// Mom only has a number-only sender name: the number is shown.
	typing(momJID, true)
	if got := lastTyping(t, h.s); got != "Dad and +919800000002 are typing…" {
		t.Fatalf("two typers %q", got)
	}
	if len(ft.live()) != 1 {
		t.Fatal("more than one expiry timer armed")
	}
	// The contact lookup answers later: the line is redrawn with the name.
	h.k.gotName(momJID, "Mom")
	h.pump(1) // the coalesced names restyle
	if got := lastTyping(t, h.s); got != "Dad and Mom are typing…" || h.s.renames != 1 {
		t.Fatalf("after lookup %q (renames %d)", got, h.s.renames)
	}
	h.k.gotName(momJID, "Mom") // same name: no redraw
	if h.s.renames != 1 {
		t.Fatal("same name redrawn")
	}
	typing(unclJID, true)
	if got := lastTyping(t, h.s); got != "3 people are typing…" {
		t.Fatalf("three %q", got)
	}
	// Dad's message arrives: he stops typing.
	m := model.Message{ID: "new1", ChatID: groupChat.ID, SenderID: dadJID, SenderName: "Dad", At: h.now, Kind: model.KindText, Text: "hi"}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
	if got := lastTyping(t, h.s); got != "Mom and +919800000003 are typing…" {
		t.Fatalf("after message %q", got)
	}
	// Paused removes; other chat ignored.
	typing(unclJID, false)
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: chatB.ID, SenderID: dadJID, Typing: true})
	if got := lastTyping(t, h.s); got != "Mom is typing…" {
		t.Fatalf("after paused %q", got)
	}
	// Expiry: the single timer fires after 6 s and clears the line.
	h.now = h.now.Add(view.TypingTimeout)
	ft.fire()
	if got := lastTyping(t, h.s); got != "" {
		t.Fatalf("after expiry %q", got)
	}
	if len(ft.live()) != 0 {
		t.Fatal("timer re-armed with nobody typing")
	}
	// A timer from a previous chat does nothing.
	typing(dadJID, true)
	stale := ft.live()[0]
	h.k.open(chatB)
	h.pump(1)
	n := len(h.s.typing)
	stale.stopped = false
	stale.f()
	if len(h.s.typing) != n {
		t.Fatal("stale typing timer ran")
	}
}

func TestControllerTypingDirectChat(t *testing.T) {
	h, ft := newLiveHarness(t, &stubBackend{})
	h.openLoaded(chatA)
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: chatA.ID, SenderID: chatA.ID, Typing: true})
	if got := lastTyping(t, h.s); got != "typing…" {
		t.Fatalf("direct %q", got)
	}
	// Refreshes keep it alive past the first TypingTimeout.
	h.now = h.now.Add(view.TypingTimeout - 2*time.Second)
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: chatA.ID, SenderID: chatA.ID, Typing: true})
	h.now = h.now.Add(4 * time.Second)
	ft.fire()
	if got := lastTyping(t, h.s); got != "typing…" {
		t.Fatalf("refreshed %q", got)
	}
	h.now = h.now.Add(view.TypingTimeout - 4*time.Second + time.Millisecond)
	ft.fire()
	if got := lastTyping(t, h.s); got != "" {
		t.Fatalf("expired %q", got)
	}
}

// ---- names ----

func TestControllerNames(t *testing.T) {
	b := &liveBackend{stubBackend: stubBackend{fetch: pagedFetch(groupMsgs(time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)))},
		names: map[string]string{unclJID: "Uncle Raj", momJID: "+91 98000 00002"}}
	h, _ := newLiveHarness(t, b)
	h.openLoaded(groupChat)
	// From the timeline.
	if n, ok := h.k.nameOf(dadJID); !ok || n != "Dad" {
		t.Fatalf("dad %q %v", n, ok)
	}
	// Unknown: looked up in the background; definitive results are remembered.
	if _, ok := h.k.nameOf(unclJID); ok {
		t.Fatal("uncle known before lookup")
	}
	h.k.nameOf(unclJID)
	// A number-only lookup result is not a name.
	if _, ok := h.k.nameOf(momJID); ok {
		t.Fatal("number-only name accepted")
	}
	// Two definitive missing outcomes (dad, mom) plus uncle's found
	// outcome and the coalesced names restyle.
	h.pump(4)
	if n, ok := h.k.nameOf(unclJID); !ok || n != "Uncle Raj" || h.s.renames != 1 {
		t.Fatalf("uncle %q %v renames %d", n, ok, h.s.renames)
	}
	if _, ok := h.k.nameOf(momJID); ok {
		t.Fatal("number-only lookup result accepted as name")
	}
	b.rmu.Lock()
	lookups := slices.Clone(b.lookups)
	b.rmu.Unlock()
	sort.Strings(lookups)
	if !slices.Equal(lookups, []string{dadJID, momJID, unclJID}) {
		t.Fatalf("lookups %v", lookups)
	}
	if _, ok := h.k.nameOf(""); ok {
		t.Fatal("empty jid named")
	}
	// Direct chat: the peer is the chat name.
	h.k.open(chatA)
	h.pump(1)
	if n, ok := h.k.nameOf(chatA.ID); !ok || n != "A" {
		t.Fatalf("peer %q %v", n, ok)
	}
	h.pump(1) // the lookup of chatA.ID found no name

	// Lookup errors are quiet and retryable; backends without lookups only
	// use the timeline.
	b.rmu.Lock()
	b.nameErr = errors.New("offline")
	b.rmu.Unlock()
	h.k.nameOf("x@s.whatsapp.net")
	h.pump(1) // transient failure outcome
	if h.k.looked["x@s.whatsapp.net"] || h.k.nameRetries["x@s.whatsapp.net"] == nil {
		t.Fatal("transient failure was not left retryable")
	}
	h.k.dropNameRetry("x@s.whatsapp.net")
	h2, _ := newLiveHarness(t, &stubBackend{})
	if _, ok := h2.k.nameOf(dadJID); ok {
		t.Fatal("stub named someone")
	}
	h2.noPending()
}

func TestControllerNameCachesBounded(t *testing.T) {
	h, _ := newLiveHarness(t, &stubBackend{})
	var msgs []model.Message
	for i := range maxNames + 5 {
		msgs = append(msgs, model.Message{SenderID: fmt.Sprintf("%d@s.whatsapp.net", i), SenderName: fmt.Sprintf("N%d", i)})
	}
	h.k.learnNames(msgs)
	if len(h.k.senderNames) > maxNames {
		t.Fatalf("sender names %d", len(h.k.senderNames))
	}
	for i := range maxNames + 5 {
		h.k.gotName(fmt.Sprintf("%d@s.whatsapp.net", i), "X")
	}
	h.pump(1) // one coalesced restyle for the burst
	if len(h.k.contactNames) > maxNames {
		t.Fatalf("contact names %d", len(h.k.contactNames))
	}
	b := &liveBackend{}
	h3, _ := newLiveHarness(t, b)
	for i := range maxNames + 5 {
		h3.k.lookup(fmt.Sprintf("%d@lid", i))
	}
	if len(h3.k.looked) > maxNames {
		t.Fatalf("looked %d", len(h3.k.looked))
	}
	h3.pump(maxNames + 5) // drain every definitive-miss callback so lookups exit
	h3.noPending()
}

func TestIsRealName(t *testing.T) {
	for name, want := range map[string]bool{
		"Dad": true, "Dadi 🙏": true, "अनन्या": true, "R2-D2": true,
		"Family\u200b": true,
		"":             false, "   ": false, "\u200b": false, "\u3164": false, "\u2800": false,
		"\ufe0f": false, "\u115f\u1160\uffa0": false, "\x00\x01": false,
		"Fam\xffily":      false,
		"+91 98000 00002": false, "+1 (415) 555-0123": false, "12345": false,
	} {
		if got := isRealName(name); got != want {
			t.Errorf("isRealName(%q) = %v", name, got)
		}
	}
}

// ---- read receipts ----

func TestControllerMarkReadBatching(t *testing.T) {
	all := groupMsgs(time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC))
	// Newest three incoming are unread: g0009 (Dad), g0007 (Mom), g0006 (Dad).
	b := &liveBackend{stubBackend: stubBackend{fetch: pagedFetch(all)}, readDone: make(chan struct{}, 8)}
	h, ft := newLiveHarness(t, b)
	chat := groupChat
	chat.Unread = 3
	h.openLoaded(chat)
	wantUnread := []string{"g0006", "g0007", "g0009"}
	var got []string
	for id := range h.k.unread {
		got = append(got, id)
	}
	sort.Strings(got)
	if !slices.Equal(got, wantUnread) {
		t.Fatalf("seeded unread %v", got)
	}

	// Not focused: nothing.
	h.k.markVisible([]string{"g0006", "g0007", "g0009"}, false)
	if len(ft.live()) != 0 || len(h.k.pendingRead) != 0 {
		t.Fatal("unfocused view marked read")
	}
	// Focused: only unread incoming among the visible (own g0008 and
	// already-read g0005 are skipped); one timer for the batch.
	h.k.markVisible([]string{"g0005", "g0008", "g0009"}, true)
	h.k.markVisible([]string{"g0007", "g0009"}, true)
	if l := ft.live(); len(l) != 1 || l[0].d != readDelay {
		t.Fatalf("batch timer %+v", l)
	}
	ft.fire()
	<-b.readDone
	if calls := b.readCalls(); len(calls) != 1 || !slices.Equal(calls[0], []string{"g0007", "g0009"}) {
		t.Fatalf("MarkRead calls %v", calls)
	}
	// Seen again: no second receipt.
	h.k.markVisible([]string{"g0007", "g0009"}, true)
	if len(ft.live()) != 0 {
		t.Fatal("re-marked read messages")
	}
	// A live incoming message is unread until seen; own messages never are.
	in := model.Message{ID: "live1", ChatID: chat.ID, SenderID: dadJID, At: h.now, Kind: model.KindText, Text: "x"}
	mine := model.Message{ID: "live2", ChatID: chat.ID, FromMe: true, At: h.now.Add(time.Second), Kind: model.KindText, Status: model.StatusPending}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in})
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &mine})
	h.k.markVisible([]string{"live1", "live2", "g0006"}, true)
	ft.fire()
	<-b.readDone
	if calls := b.readCalls(); len(calls) != 2 || !slices.Equal(calls[1], []string{"g0006", "live1"}) {
		t.Fatalf("second batch %v", calls)
	}
	// A failed receipt is retried once on a timer (not only on scroll);
	// meanwhile scrolling does not queue it again.
	b.rmu.Lock()
	b.readErr = errors.New("offline")
	b.rmu.Unlock()
	in2 := model.Message{ID: "live3", ChatID: chat.ID, SenderID: momJID, At: h.now.Add(2 * time.Second), Kind: model.KindText}
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &in2})
	h.k.markVisible([]string{"live3"}, true)
	ft.fire()
	<-b.readDone
	h.pump(1) // the failure
	if l := ft.live(); len(l) != 1 || l[0].d != readRetry {
		t.Fatalf("retry timer %+v", l)
	}
	h.k.markVisible([]string{"live3"}, true)
	if len(h.k.pendingRead) != 0 {
		t.Fatal("failed batch re-queued by scrolling before the retry")
	}
	ft.fire() // retry: fails again → unread, sent when next seen
	<-b.readDone
	h.pump(1)
	if calls := b.readCalls(); len(calls) != 4 || !slices.Equal(calls[3], []string{"live3"}) {
		t.Fatalf("retry calls %v", calls)
	}
	if _, ok := h.k.unread["live3"]; !ok || len(ft.live()) != 0 {
		t.Fatal("after the retry failed: not unread, or retried again on a timer")
	}
	// A repeated EventNewMessage for an acknowledged message is not queued.
	b.rmu.Lock()
	b.readErr = nil
	b.rmu.Unlock()
	dup := in
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &dup})
	if _, ok := h.k.unread[in.ID]; ok {
		t.Fatal("duplicate event re-queued an acknowledged message")
	}
	h.k.markUnread(in.ID) // e.g. a refresh seeing it again
	if _, ok := h.k.unread[in.ID]; ok {
		t.Fatal("acknowledged message queued again")
	}
	// Switching chats within the batch window still sends the batch (for
	// the old chat) instead of dropping it.
	h.k.markVisible([]string{"live3"}, true)
	pending := ft.live()
	h.k.open(chatB)
	<-b.readDone
	h.pump(1)
	if len(pending) != 1 || !pending[0].stopped {
		t.Fatal("batch timer not stopped on switch")
	}
	if calls := b.readCalls(); len(calls) != 5 || !slices.Equal(calls[4], []string{"live3"}) {
		t.Fatalf("switch flush %v", calls)
	}
	pending[0].stopped = false
	pending[0].f() // a stale timer that fires anyway does nothing
	if len(b.readCalls()) != 5 {
		t.Fatal("stale batch sent")
	}
	// Flushing pending IDs no longer in the timeline sends nothing.
	h.k.pendingRead = map[string]struct{}{"gone": {}}
	h.k.flushRead()
	h.k.flushRead()
	if len(b.readCalls()) != 5 {
		t.Fatal("receipt for a message not in the timeline")
	}
}

func TestControllerMarkReadErrorAfterSwitch(t *testing.T) {
	all := mkMsgs(chatA.ID, 3, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := &liveBackend{stubBackend: stubBackend{fetch: pagedFetch(all)}, readErr: errors.New("x"), readDone: make(chan struct{}, 1)}
	h, ft := newLiveHarness(t, b)
	chat := chatA
	chat.Unread = 1
	h.openLoaded(chat)
	h.k.markVisible([]string{"a0002"}, true)
	ft.fire()
	<-b.readDone
	h.k.open(chatB) // gen changes before the error is posted
	h.pump(2)       // chatB's first page and the error callback, in either order
	if len(h.k.unread) != 0 || len(ft.live()) != 0 {
		t.Fatal("error from an old chat re-marked unread or armed a retry")
	}
	// A retry timer of the old chat that fires anyway does nothing.
	h.k.open(chat)
	h.pump(1)
	h.k.markVisible([]string{"a0002"}, true)
	ft.fire()
	<-b.readDone
	h.pump(1)
	retry := ft.live()[0]
	h.k.open(chatB)
	h.pump(1)
	retry.stopped = false
	retry.f()
	if len(b.readCalls()) != 2 {
		t.Fatalf("stale retry sent: %v", b.readCalls())
	}
}

// ---- refresh after EventChatListRefresh ----

// mutableFetch serves a slice the test can change between calls.
type mutableFetch struct {
	mu  sync.Mutex
	all []model.Message
}

func (m *mutableFetch) set(all []model.Message) {
	m.mu.Lock()
	m.all = slices.Clone(all)
	m.mu.Unlock()
}

func (m *mutableFetch) fetch(chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	m.mu.Lock()
	all := slices.Clone(m.all)
	m.mu.Unlock()
	return pagedFetch(all)(chatID, limit, before)
}

func TestControllerRefreshMergesNewest(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	all := mkMsgs(chatA.ID, 20, end, "a")
	src := &mutableFetch{}
	src.set(all)
	b := &stubBackend{fetch: src.fetch}
	h, _ := newLiveHarness(t, b)
	h.openLoaded(chatA)

	// Two messages were stored while their events were dropped; one loaded
	// message was edited meanwhile.
	more := slices.Clone(all)
	more[5].Text, more[5].Edited = "edited", true
	more = append(more,
		model.Message{ID: "z1", ChatID: chatA.ID, SenderID: chatA.ID, At: end.Add(time.Minute), Kind: model.KindText, Text: "missed"},
		model.Message{ID: "z2", ChatID: chatA.ID, FromMe: true, At: end.Add(2 * time.Minute), Kind: model.KindText, Text: "mine", Status: model.StatusSent})
	src.set(more)
	h.k.refresh()
	h.pump(1)
	got := h.s.last(t)
	if got.upd != updNew {
		t.Fatalf("upd %v", got.upd)
	}
	ids := msgIDs(got.rows)
	if len(ids) != 22 || ids[20] != "z1" || ids[21] != "z2" {
		t.Fatalf("merged ids %v", ids)
	}
	if m := rowByID(t, got.rows, all[5].ID); m.Text != "edited" || !m.Edited {
		t.Fatalf("edit not merged %+v", m)
	}
	if _, ok := h.k.unread["z1"]; !ok {
		t.Fatal("missed incoming message not unread")
	}
	if _, ok := h.k.unread["z2"]; ok {
		t.Fatal("own message unread")
	}
	if len(b.fetches) != 2 || b.lastFetch(t).before != nil {
		t.Fatal("refresh did not fetch the newest page")
	}
}

func TestControllerRefreshCoalesces(t *testing.T) {
	all := mkMsgs(chatA.ID, 5, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := &stubBackend{fetch: pagedFetch(all)}
	h, _ := newLiveHarness(t, b)

	// Asked before the first page landed: runs once after it.
	h.k.open(chatA)
	h.k.refresh()
	h.k.refresh()
	h.pump(1) // first page → starts the deferred refresh
	// Three more asks while it is in flight: one follow-up.
	h.k.refresh()
	h.k.refresh()
	h.k.refresh()
	h.pump(1) // refresh result → follow-up
	h.pump(1) // follow-up result
	h.noPending()
	b.mu.Lock()
	n := len(b.fetches)
	b.mu.Unlock()
	if n != 3 {
		t.Fatalf("fetches %d, want 3 (first page, refresh, one follow-up)", n)
	}
	// An error is logged and clears the in-flight flag.
	b.mu.Lock()
	b.fetch = func(string, int, *model.Cursor) ([]model.Message, error) { return nil, errors.New("boom") }
	b.mu.Unlock()
	h.k.refresh()
	h.pump(1)
	if h.k.refreshing {
		t.Fatal("still refreshing after error")
	}
	// An empty page changes nothing; a stale result is dropped.
	b.mu.Lock()
	b.fetch = func(string, int, *model.Cursor) ([]model.Message, error) { return nil, nil }
	b.mu.Unlock()
	calls := len(h.s.rows)
	h.k.refresh()
	h.pump(1)
	if len(h.s.rows) != calls {
		t.Fatal("empty refresh published")
	}
	h.k.refresh()
	h.k.open(chatB)
	h.pump(2)
	if h.k.chat.ID != chatB.ID {
		t.Fatal("wrong chat")
	}
}

func TestControllerRefreshGapRestarts(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	old := mkMsgs(chatA.ID, 10, end, "a")
	src := &mutableFetch{}
	src.set(old)
	h, _ := newLiveHarness(t, &stubBackend{fetch: src.fetch})
	h.openLoaded(chatA)
	// More than a page arrived unseen: the newest page does not overlap.
	newer := slices.Clone(old)
	newer = append(newer, mkMsgs(chatA.ID, chatPageSize+5, end.Add(24*time.Hour), "n")...)
	src.set(newer)
	// An older page is in flight when the refresh restarts the timeline: it
	// is dropped (it belongs to the old window).
	if !h.k.loadOlder() {
		t.Fatal("older page not requested")
	}
	h.k.refresh()
	h.pump(2) // older page and refresh, in either order
	if h.k.loadingOlder {
		t.Fatal("older paging stuck after restart")
	}
	got := h.s.last(t)
	if got.upd != updReset {
		t.Fatalf("upd %v", got.upd)
	}
	ids := msgIDs(got.rows)
	if len(ids) != chatPageSize || ids[0] != "n0005" || !h.k.hasMore {
		t.Fatalf("restart ids %d first %s hasMore %v", len(ids), ids[0], h.k.hasMore)
	}
	if len(h.k.unread) != chatPageSize {
		t.Fatalf("unread %d", len(h.k.unread))
	}
}

// ---- ordering under load (Review Focus #3) ----

// 100 live messages with the same second arrive shuffled: the timeline is
// in (ts, id) order, as the store pages them.
func TestControllerBurstOrdering(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	base := mkMsgs(groupChat.ID, 5, end, "a")
	h, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(base)})
	h.openLoaded(groupChat)
	var burst []model.Message
	at := end.Add(time.Minute)
	for i := range 100 {
		burst = append(burst, model.Message{ID: fmt.Sprintf("3EB0%08X", uint32(i*2654435761)), ChatID: groupChat.ID,
			SenderID: fmt.Sprintf("91%010d@s.whatsapp.net", i%5), At: at, Kind: model.KindText, Text: "b"})
	}
	shuffled := slices.Clone(burst)
	rand.New(rand.NewPCG(3, 4)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	for i := range shuffled {
		m := shuffled[i]
		h.k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
	}
	want := append(slices.Clone(base), burst...)
	sort.SliceStable(want, func(i, j int) bool { return model.CursorOf(want[i]).Before(model.CursorOf(want[j])) })
	var wantIDs []string
	for _, m := range want {
		wantIDs = append(wantIDs, m.ID)
	}
	if got := msgIDs(h.s.last(t).rows); !slices.Equal(got, wantIDs) {
		t.Fatalf("order\n got %v\nwant %v", got, wantIDs)
	}
	// A late message older than the loaded window is left to paging.
	old := model.Message{ID: "ancient", ChatID: groupChat.ID, SenderID: dadJID, At: end.Add(-24 * time.Hour), Kind: model.KindText}
	n := len(h.k.msgs)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &old})
	if len(h.k.msgs) != n {
		t.Fatal("message older than the window inserted")
	}
}

// ---- scheduling ----

func TestControllerDefaultSchedule(t *testing.T) {
	h := newHarness(t, &stubBackend{})
	ran := make(chan int, 2)
	// Stopped after it was posted: the stop still wins on the main thread.
	stop := h.k.schedule(time.Millisecond, func() { ran <- 1 })
	var posted func()
	select {
	case posted = <-h.post:
	case <-time.After(5 * time.Second):
		t.Fatal("timer never posted")
	}
	stop()
	posted()
	// Not stopped: runs.
	h.k.schedule(time.Millisecond, func() { ran <- 2 })
	h.pump(1)
	if len(ran) != 1 || <-ran != 2 {
		t.Fatal("stopped timer ran or the other did not")
	}
	// Stopped before firing: never posts.
	stop = h.k.schedule(30*time.Millisecond, func() { ran <- 3 })
	stop()
	h.noPending()
	time.Sleep(40 * time.Millisecond)
	h.noPending()
}

// An edit from the backend carries store.Message, which never has a sender
// name: the group bubble keeps the loaded one instead of "~ Unknown".
func TestControllerEditKeepsSenderName(t *testing.T) {
	all := groupMsgs(time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC))
	h, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h.openLoaded(groupChat)
	edited := all[0] // Dad's
	edited.SenderName, edited.Text, edited.Edited = "", "fixed", true
	h.k.apply(model.Event{Type: model.EventMessageUpdate, ChatID: groupChat.ID, MessageIDs: []string{edited.ID}, Message: &edited})
	m := rowByID(t, h.s.last(t).rows, edited.ID)
	if m.SenderName != "Dad" || m.Text != "fixed" || !m.Edited {
		t.Fatalf("edited row %+v", m)
	}
}

// Typing presence from our own other devices is not shown.
func TestControllerIgnoresOwnTyping(t *testing.T) {
	b := &liveBackend{self: "919800000009@s.whatsapp.net"}
	h, _ := newLiveHarness(t, b)
	h.openLoaded(groupChat)
	deadline := time.Now().Add(5 * time.Second)
	for !h.k.isSelf(b.self) {
		if time.Now().After(deadline) {
			t.Fatal("own JID never loaded")
		}
		time.Sleep(time.Millisecond)
	}
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: groupChat.ID, SenderID: "919800000009:3@s.whatsapp.net", Typing: true})
	if got := lastTyping(t, h.s); got != "" {
		t.Fatalf("own typing shown: %q", got)
	}
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: groupChat.ID, SenderID: dadJID, Typing: true})
	if got := lastTyping(t, h.s); got == "" {
		t.Fatal("other member's typing hidden")
	}
	// Loaded once: a second open does not ask again.
	h.k.open(chatB)
	h.pump(1)
	if !h.k.selfAsked.Load() {
		t.Fatal("self lookup reset")
	}
	// Without a profile the lookup is retried on the next open.
	h2, _ := newLiveHarness(t, &liveBackend{})
	h2.openLoaded(chatA)
	for h2.k.selfAsked.Load() {
		time.Sleep(time.Millisecond)
	}
	if h2.k.isSelf("x@s.whatsapp.net") {
		t.Fatal("self without a profile")
	}
}

func TestSameUser(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"1@s.whatsapp.net", "1@s.whatsapp.net", true},
		{"1:4@s.whatsapp.net", "1@s.whatsapp.net", true},
		{"1@lid", "1@s.whatsapp.net", false},
		{"2@s.whatsapp.net", "1@s.whatsapp.net", false},
		{"", "", false},
	} {
		if got := sameUser(tc.a, tc.b); got != tc.want {
			t.Errorf("sameUser(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}

// A refresh after a failed first page seeds unread from the chat's unread
// count, not every incoming message; after a loaded page only messages
// newer than it are unread (a missing older one from a history batch is not).
func TestControllerRefreshUnreadSemantics(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	all := mkMsgs(chatA.ID, 10, end, "a")
	src := &mutableFetch{}
	fail := true
	var mu sync.Mutex
	b := &stubBackend{fetch: func(id string, n int, c *model.Cursor) ([]model.Message, error) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return nil, errors.New("boom")
		}
		return src.fetch(id, n, c)
	}}
	src.set(all)
	h, _ := newLiveHarness(t, b)
	chat := chatA
	chat.Unread = 2
	h.openLoaded(chat)
	mu.Lock()
	fail = false
	mu.Unlock()
	h.k.refresh()
	h.pump(1)
	if got := h.s.last(t); got.upd != updReset || len(msgIDs(got.rows)) != 10 {
		t.Fatalf("refresh after failure %v %d", got.upd, len(msgIDs(got.rows)))
	}
	var unread []string
	for id := range h.k.unread {
		unread = append(unread, id)
	}
	sort.Strings(unread)
	if !slices.Equal(unread, []string{"a0008", "a0009"}) {
		t.Fatalf("unread after failed first page %v", unread)
	}
	// Seeded once: another refresh into the same page changes nothing.
	h.k.refresh()
	h.pump(1)
	if len(h.k.unread) != 2 {
		t.Fatalf("unread grew to %d", len(h.k.unread))
	}
	// A missing older message (history) is not unread; a newer one is.
	older := model.Message{ID: "hist", ChatID: chatA.ID, SenderID: chatA.ID, At: end.Add(-90 * time.Second), Kind: model.KindText}
	newer := model.Message{ID: "new", ChatID: chatA.ID, SenderID: chatA.ID, At: end.Add(time.Minute), Kind: model.KindText}
	src.set(append(slices.Clone(all), older, newer))
	h.k.refresh()
	h.pump(1)
	if _, ok := h.k.unread["hist"]; ok {
		t.Fatal("older history message marked unread")
	}
	if _, ok := h.k.unread["new"]; !ok {
		t.Fatal("newer message not unread")
	}
	// An empty first page with an empty refresh seeds nothing.
	h.k.open(chatB)
	h.pump(1)
	h.k.mergeNewest([]model.Message{{ID: "x", ChatID: chatB.ID, FromMe: true}})
	if len(h.k.unread) != 0 {
		t.Fatal("own message unread")
	}
}
