package gtkui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// pinBackend is a stubBackend with model.MessageActions: ListPinned
// answers from pins (or err), PinMessage records calls and returns
// pinErr.
type pinBackend struct {
	stubBackend
	mu      sync.Mutex
	pins    map[string][]model.PinnedMessage
	err     error
	lists   []string
	pinned  []string // "chat/id/true|false"
	pinErr  error
	block   chan struct{} // ListPinned waits on it when set
	linkErr error
	link    map[string]string // message ID → poster path
	links   []string
	linkGo  chan struct{} // LinkPreviewImagePath waits on it when set
}

func newPinBackend() *pinBackend {
	return &pinBackend{pins: map[string][]model.PinnedMessage{}, link: map[string]string{}}
}

func (b *pinBackend) SendTextWith(context.Context, string, string, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}
func (b *pinBackend) React(context.Context, string, string, string) error { return nil }
func (b *pinBackend) PinMessage(_ context.Context, chatID, id string, pin bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := "false"
	if pin {
		s = "true"
	}
	b.pinned = append(b.pinned, chatID+"/"+id+"/"+s)
	return b.pinErr
}
func (b *pinBackend) ListPinned(ctx context.Context, chatID string) ([]model.PinnedMessage, error) {
	b.mu.Lock()
	b.lists = append(b.lists, chatID)
	block := b.block
	b.mu.Unlock()
	if block != nil {
		<-block
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return nil, b.err
	}
	return append([]model.PinnedMessage(nil), b.pins[chatID]...), ctx.Err()
}
func (b *pinBackend) DeleteForMe(context.Context, string, []string) error { return nil }
func (b *pinBackend) Revoke(context.Context, string, string) error        { return nil }
func (b *pinBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, nil
}
func (b *pinBackend) LinkPreviewImagePath(ctx context.Context, chatID, id string) (string, error) {
	b.mu.Lock()
	b.links = append(b.links, chatID+"/"+id)
	wait := b.linkGo
	b.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.linkErr != nil {
		return "", b.linkErr
	}
	return b.link[id], nil
}

func (b *pinBackend) nlists() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.lists)
}

func (b *pinBackend) nlinks() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.links)
}

// pinT0 is the tests' clock.
var pinT0 = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

// pinQueue collects Context.Post callbacks so the test runs them on its
// thread (race-safe: no GTK).
type pinQueue chan func()

func (q pinQueue) post(f func()) { q <- f }

func (q pinQueue) runOne(t *testing.T) {
	t.Helper()
	select {
	case f := <-q:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a posted callback")
	}
}

// pinTestHost is a Host without widgets on b; posted callbacks queue in q.
func pinTestHost(b model.Backend) (*Host, pinQueue) {
	q := make(pinQueue, 64)
	c := &Context{Ctx: context.Background(), Backend: b, Now: func() time.Time { return pinT0 },
		Dark: func() bool { return false }, Post: q.post}
	return c.Host(), q
}

func pins3() []model.PinnedMessage {
	return []model.PinnedMessage{
		{MessageID: "a", Text: "first"},
		{MessageID: "b", Text: "second"},
		{MessageID: "c", Text: "third"},
	}
}

func TestPinCycle(t *testing.T) {
	if p, n := pinCycle(nil, 3); p.MessageID != "" || n != 0 {
		t.Fatalf("no pins: %v %d", p, n)
	}
	one := pins3()[:1]
	for step := range 3 {
		if p, n := pinCycle(one, step); p.MessageID != "a" || n != 1 {
			t.Fatalf("one pin step %d: %v %d", step, p.MessageID, n)
		}
	}
	// Newest first, then wrap.
	var got []string
	step := 0
	for range 7 {
		var p model.PinnedMessage
		p, step = pinCycle(pins3(), step)
		got = append(got, p.MessageID)
	}
	if strings.Join(got, "") != "cbacbac" {
		t.Fatalf("cycle %v", got)
	}
	// A shrunk list wraps the old position; a negative one restarts.
	if p, n := pinCycle(pins3()[:2], 5); p.MessageID != "a" || n != 2 {
		t.Fatalf("shrunk %v %d", p.MessageID, n)
	}
	if p, n := pinCycle(pins3(), -4); p.MessageID != "c" || n != 1 {
		t.Fatalf("negative %v %d", p.MessageID, n)
	}
}

func TestPinBannerText(t *testing.T) {
	name := func(jid string) (string, bool) {
		if jid == "911@s.whatsapp.net" {
			return "Kavya", true
		}
		return "", false
	}
	cases := []struct {
		p    model.PinnedMessage
		want string
	}{
		{model.PinnedMessage{Text: "Launch is Friday\nsee   you", Entities: []model.Entity{{Type: textfmt.Bold, Offset: 10, Length: 6}}}, "Launch is Friday see you"},
		{model.PinnedMessage{Text: "   \n"}, "Pinned message"},
		{model.PinnedMessage{}, "Pinned message"},
		{model.PinnedMessage{Kind: model.KindImage}, "📷 Photo"},
		{model.PinnedMessage{Kind: model.KindImage, Text: "nice view"}, "nice view"},
		{model.PinnedMessage{Kind: model.KindUnsupported}, "Message"},
		{model.PinnedMessage{Kind: model.KindPoll, Text: "Lunch?"}, "📊 Lunch?"},
		{model.PinnedMessage{Text: "hi @911", Entities: []model.Entity{{Type: textfmt.Mention, Offset: 3, Length: 4, Data: "911@s.whatsapp.net"}}}, "hi @Kavya"},
	}
	for i, c := range cases {
		if got := pinBannerText(c.p, name); got != c.want {
			t.Fatalf("%d: %q, want %q", i, got, c.want)
		}
	}
	// Huge text: one line, capped, valid UTF-8.
	huge := strings.Repeat("é line\n", 1<<17) // ~1 MiB
	got := pinBannerText(model.PinnedMessage{Text: huge}, nil)
	if len(got) > pinTextMax+len("…") || strings.Contains(got, "\n") || !strings.HasSuffix(got, "…") {
		t.Fatalf("huge text: %d bytes", len(got))
	}
}

func TestOneLine(t *testing.T) {
	if got := oneLine(" a \t b\n\nc ", 100); got != "a b c" {
		t.Fatalf("%q", got)
	}
	if got := oneLine("ab\xffcd", 100); got != "ab�cd" {
		t.Fatalf("invalid UTF-8: %q", got)
	}
	// The cut lands on a rune boundary.
	if got := oneLine("ééééé", 5); got != "éé…" {
		t.Fatalf("cut %q", got)
	}
	if got := oneLine("", 5); got != "" {
		t.Fatalf("empty %q", got)
	}
}

func TestPinNoticeTextAndName(t *testing.T) {
	m := model.Message{Kind: model.KindPinNotice, SenderID: "911@s.whatsapp.net"}
	if got := pinNoticeText(m, true, "x"); got != "You pinned a message" {
		t.Fatal(got)
	}
	if got := pinNoticeText(model.Message{FromMe: true}, false, ""); got != "You pinned a message" {
		t.Fatal(got)
	}
	if got := pinNoticeText(m, false, "Kavya"); got != "Kavya pinned a message" {
		t.Fatal(got)
	}
	if got := pinNoticeText(m, false, "  "); got != "Someone pinned a message" {
		t.Fatal(got)
	}
	long := pinNoticeText(m, false, strings.Repeat("ñ", 200))
	if !strings.HasSuffix(long, "… pinned a message") || len(long) > 128+len("… pinned a message") {
		t.Fatalf("long name %q", long)
	}

	name := func(jid string) (string, bool) {
		if jid == "911@s.whatsapp.net" {
			return "Kavya", true
		}
		return " ", true
	}
	if got := pinNoticeName(m, name); got != "Kavya" {
		t.Fatal(got)
	}
	other := model.Message{SenderID: "922@s.whatsapp.net", SenderName: "Push Name"}
	if got := pinNoticeName(other, name); got != "Push Name" {
		t.Fatal(got)
	}
	other.SenderName = ""
	if got := pinNoticeName(other, nil); got != "+922" {
		t.Fatal(got)
	}
	if got := pinNoticeName(model.Message{SenderID: "123@lid"}, nil); got != "~123" {
		t.Fatal(got)
	}
	if got := pinNoticeName(model.Message{SenderName: " Bob "}, nil); got != "Bob" {
		t.Fatal(got)
	}
	if got := pinNoticeName(model.Message{}, nil); got != "" {
		t.Fatal(got)
	}
}

func TestPinStateLoad(t *testing.T) {
	b := newPinBackend()
	b.pins["g@g.us"] = pins3()
	h, q := pinTestHost(b)

	if ids := pinnedIDs(h, "g@g.us"); len(ids) != 0 {
		t.Fatalf("before load %v", ids)
	}
	loadPins(h, "g@g.us")
	q.runOne(t)
	if ids := pinnedIDs(h, "g@g.us"); len(ids) != 3 || !ids["b"] {
		t.Fatalf("after load %v", ids)
	}
	if ids := pinnedIDs(h, ""); len(ids) != 0 {
		t.Fatal("empty chat ID")
	}
	// The cache is a copy.
	b.mu.Lock()
	b.pins["g@g.us"][0].MessageID = "zzz"
	b.mu.Unlock()
	if p, _ := pinsOf(h, "g@g.us"); p[0].MessageID != "a" {
		t.Fatal("cache aliases the backend slice")
	}

	// A newer load wins over an older one still in flight.
	b.mu.Lock()
	b.pins["g@g.us"] = pins3()[:1]
	b.mu.Unlock()
	loadPins(h, "g@g.us")
	loadPins(h, "g@g.us")
	q.runOne(t)
	q.runOne(t)
	if p, _ := pinsOf(h, "g@g.us"); len(p) != 1 {
		t.Fatalf("newest load %v", p)
	}

	// An error keeps the cached pins.
	b.mu.Lock()
	b.err = errors.New("db gone")
	b.mu.Unlock()
	loadPins(h, "g@g.us")
	q.runOne(t)
	if p, ok := pinsOf(h, "g@g.us"); !ok || len(p) != 1 {
		t.Fatalf("error dropped the cache %v", p)
	}

	// No-ops: empty chat, nil Host, a backend without MessageActions.
	n := b.nlists()
	loadPins(h, "")
	loadPins(nil, "g@g.us")
	h2, _ := pinTestHost(&stubBackend{})
	loadPins(h2, "g@g.us")
	if b.nlists() != n {
		t.Fatal("no-op loads called the backend")
	}
}

func TestPinStateLogoutDropsLoad(t *testing.T) {
	b := newPinBackend()
	b.pins["g@g.us"] = pins3()
	b.block = make(chan struct{})
	h, q := pinTestHost(b)
	loadPins(h, "g@g.us")
	h.resetExt() // logout while the load runs
	close(b.block)
	q.runOne(t)
	if _, ok := pinsOf(h, "g@g.us"); ok {
		t.Fatal("a load of the old session was stored")
	}
}

func TestPinsChangedAndEviction(t *testing.T) {
	b := newPinBackend()
	h, _ := pinTestHost(b)
	st := pinStateOf(h)
	st.pins["other@g.us"] = pins3()
	// Not the open chat (no chat view): the entry is dropped, nothing loads.
	pinsChanged(h, model.Event{Type: model.EventPinsChanged, ChatID: "other@g.us"})
	if _, ok := st.pins["other@g.us"]; ok || b.nlists() != 0 {
		t.Fatal("closed chat not invalidated")
	}
	pinsChanged(h, model.Event{Type: model.EventPinsChanged})

	// Past the cap, other chats are evicted; the stored one stays.
	for i := range pinCacheChats + 3 {
		st.store(h, string(rune('A'+i%26))+strings.Repeat("x", i), pins3())
	}
	if len(st.pins) > pinCacheChats {
		t.Fatalf("cache holds %d chats", len(st.pins))
	}
}

func TestPinActionVisibleAndSet(t *testing.T) {
	b := newPinBackend()
	h, q := pinTestHost(b)
	toasts := []string{}
	h.c.Toast = func(s string) { toasts = append(toasts, s) }
	pinStateOf(h).pins["g@g.us"] = []model.PinnedMessage{{MessageID: "p"}}
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	msg := func(id string) model.Message {
		return model.Message{ID: id, ChatID: "g@g.us", Text: "x", Status: model.StatusRead}
	}
	ctx := func(m model.Message, c model.Chat) MessageActionCtx {
		return MessageActionCtx{Host: h, Chat: c, Msg: m}
	}

	if !pinActionVisible(ctx(msg("u"), grp), true) || pinActionVisible(ctx(msg("u"), grp), false) {
		t.Fatal("unpinned message: want Pin only")
	}
	if pinActionVisible(ctx(msg("p"), grp), true) || !pinActionVisible(ctx(msg("p"), grp), false) {
		t.Fatal("pinned message: want Unpin only")
	}
	// The chat ID falls back to the message's.
	if !pinActionVisible(ctx(msg("p"), model.Chat{Kind: model.ChatGroup}), false) {
		t.Fatal("chat ID fallback")
	}
	notice := msg("n")
	notice.Kind = model.KindPinNotice
	pending := msg("q")
	pending.Status = model.StatusPending
	pending.FromMe = true // our own unsent message
	// An incoming message's status carries no send state: pinnable.
	incoming := msg("i")
	incoming.Status = model.StatusPending
	if !pinActionVisible(ctx(incoming, grp), true) {
		t.Fatal("incoming message with a pending status: want Pin")
	}
	for _, c := range []MessageActionCtx{
		ctx(notice, grp), ctx(pending, grp),
		ctx(msg("u"), model.Chat{ID: "x@newsletter", Kind: model.ChatNewsletter}),
	} {
		if pinActionVisible(c, true) || pinActionVisible(c, false) {
			t.Fatalf("not pinnable but shown: %+v", c.Msg)
		}
	}
	h2, _ := pinTestHost(&stubBackend{})
	if pinActionVisible(MessageActionCtx{Host: h2, Chat: grp, Msg: msg("u")}, true) {
		t.Fatal("shown without MessageActions")
	}

	// Pin, unpin: the backend gets the calls; success shows no toast.
	setPinned(ctx(msg("u"), grp), true)
	setPinned(ctx(msg("p"), model.Chat{Kind: model.ChatGroup}), false)
	pinWaitFor(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.pinned) == 2 })
	b.mu.Lock()
	got := strings.Join(b.pinned, ",")
	b.pinErr = errors.New("offline")
	b.mu.Unlock()
	if !strings.Contains(got, "g@g.us/u/true") || !strings.Contains(got, "g@g.us/p/false") {
		t.Fatalf("calls %s", got)
	}
	// Failures toast.
	setPinned(ctx(msg("u"), grp), true)
	q.runOne(t)
	setPinned(ctx(msg("p"), grp), false)
	q.runOne(t)
	if strings.Join(toasts, "|") != "Couldn't pin message|Couldn't unpin message" {
		t.Fatalf("toasts %v", toasts)
	}
	// A cancelled context is not reported.
	b.mu.Lock()
	b.pinErr = context.Canceled
	b.mu.Unlock()
	setPinned(ctx(msg("u"), grp), true)
	pinWaitFor(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.pinned) == 5 })
	select {
	case <-q:
		t.Fatal("cancelled pin toasted")
	case <-time.After(50 * time.Millisecond):
	}
	setPinned(MessageActionCtx{Host: h2, Chat: grp, Msg: msg("u")}, true) // no MessageActions: nothing
}

// pinWaitFor polls cond for up to 5 s.
func pinWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestPinActionLabel: the registered menu shows "Pin" for an unpinned
// message and "Unpin" for a pinned one, both at Order 40.
func TestPinActionLabel(t *testing.T) {
	isolateExtensions(t)
	registerPinExtensions()
	b := newPinBackend()
	h, _ := pinTestHost(b)
	pinStateOf(h).pins["g@g.us"] = []model.PinnedMessage{{MessageID: "p"}}
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	labels := func(id string) []string {
		var out []string
		a := MessageActionCtx{Host: h, Chat: grp, Msg: model.Message{ID: id, ChatID: grp.ID, Status: model.StatusRead}}
		for _, act := range visibleMessageActions(extensions.msgActions, a) {
			if act.Order != 40 || act.Icon == nil {
				t.Fatalf("action %s order %d", act.ID, act.Order)
			}
			out = append(out, act.Label)
		}
		return out
	}
	if got := labels("u"); len(got) != 1 || got[0] != "Pin" {
		t.Fatalf("unpinned %v", got)
	}
	if got := labels("p"); len(got) != 1 || got[0] != "Unpin" {
		t.Fatalf("pinned %v", got)
	}
	if extensions.systemRows[model.KindPinNotice] == nil || len(extensions.banners) != 1 {
		t.Fatal("notice row or banner not registered")
	}
	if !ValidShow("m3-pins") {
		t.Fatal("m3-pins screenshot action")
	}
}

func TestLinkPreviewRegistered(t *testing.T) {
	isolateExtensions(t)
	registerLinkPreviewExtensions()
	specs := extensions.bubblePartsFor(SlotContent)
	if len(specs) != 1 || specs[0].ID != "linkpreview" || len(specs[0].Kinds) != 1 || specs[0].Kinds[0] != model.KindText {
		t.Fatalf("parts %+v", specs)
	}
	if !ValidShow("m3-linkpreview") {
		t.Fatal("m3-linkpreview screenshot action")
	}
}

func TestSnippetText(t *testing.T) {
	for _, s := range []string{"Pinned message", "📷 Photo", "🎥 Video", "🎵 Audio", "📄 Document", "Sticker",
		"📊 Poll", "👤 Contact", "📍 Location", "This message was deleted", "Message", "📄 report.pdf", "📊 Lunch?"} {
		if got := snippetText(s); got != s {
			t.Errorf("snippetText(%q) = %q", s, got)
		}
	}
}

// Expired pins are hidden from the banner state and the pin/unpin menu;
// a zero ExpiresAt never expires.
func TestExpiredPinsHidden(t *testing.T) {
	b := newPinBackend()
	h, _ := pinTestHost(b)
	st := pinStateOf(h)
	st.pins["g@g.us"] = []model.PinnedMessage{
		{MessageID: "old", ExpiresAt: pinT0.Add(-time.Second)},
		{MessageID: "now", ExpiresAt: pinT0}, // expires at this instant
		{MessageID: "forever"},
		{MessageID: "later", ExpiresAt: pinT0.Add(time.Hour)},
	}
	pins, ok := pinsOf(h, "g@g.us")
	if !ok || len(pins) != 2 || pins[0].MessageID != "forever" || pins[1].MessageID != "later" {
		t.Fatalf("active pins %+v", pins)
	}
	if ids := pinnedIDs(h, "g@g.us"); ids["old"] || ids["now"] || !ids["forever"] || !ids["later"] {
		t.Fatalf("pinned IDs %v", ids)
	}
	if len(st.pins["g@g.us"]) != 4 {
		t.Fatal("expired pins dropped from the cache (they are only hidden)")
	}
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	expired := model.Message{ID: "old", ChatID: "g@g.us", Text: "x", Status: model.StatusRead}
	if !pinActionVisible(MessageActionCtx{Host: h, Chat: grp, Msg: expired}, true) {
		t.Fatal("an expired pin offers Unpin instead of Pin")
	}
	// No expired pin: the cached slice itself is returned.
	all := []model.PinnedMessage{{MessageID: "a"}, {MessageID: "b", ExpiresAt: pinT0.Add(time.Minute)}}
	if got := activePins(all, pinT0); &got[0] != &all[0] {
		t.Fatal("copied without an expired pin")
	}
	if got := activePins(nil, pinT0); got != nil {
		t.Fatal("nil pins")
	}
	// Without a Context clock the system clock is used.
	if d := time.Since(pinClock(&Host{})); d < 0 || d > time.Minute {
		t.Fatalf("system clock off by %v", d)
	}
}

// A pin failure that arrives after the account changed shows no toast.
func TestSetPinnedToastDroppedAfterLogout(t *testing.T) {
	b := newPinBackend()
	b.pinErr = errors.New("offline")
	h, q := pinTestHost(b)
	toasts := 0
	h.c.Toast = func(string) { toasts++ }
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	msg := model.Message{ID: "u", ChatID: "g@g.us", Text: "x", Status: model.StatusRead}
	setPinned(MessageActionCtx{Host: h, Chat: grp, Msg: msg}, true)
	pinWaitFor(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.pinned) == 1 })
	h.resetExt() // logout
	q.runOne(t)
	if toasts != 0 {
		t.Fatal("toast of the old session shown")
	}
}
