package fake

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

var fixedNow = time.Date(2026, 12, 11, 15, 30, 0, 0, time.UTC)

func newTB(t *testing.T, o Options) *Backend {
	t.Helper()
	if o.Now == nil {
		o.Now = func() time.Time { return fixedNow }
	}
	if o.AvatarDir == "" {
		o.AvatarDir = t.TempDir()
	}
	b, err := New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func chatByID(t *testing.T, chats []model.Chat, id string) model.Chat {
	t.Helper()
	for _, c := range chats {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("chat %s not found", id)
	return model.Chat{}
}

func waitEvent(t *testing.T, b *Backend, d time.Duration) model.Event {
	t.Helper()
	select {
	case ev, ok := <-b.Events():
		if !ok {
			t.Fatal("events channel closed")
		}
		return ev
	case <-time.After(d):
		t.Fatal("timed out waiting for event")
	}
	return model.Event{}
}

func TestScenarios(t *testing.T) {
	got := Scenarios()
	want := []string{"default", "empty", "huge", "login", "login-timeout", "offline", "live", "m3", "m4", "m5", "m6", "m6-call", "m6-video-call", "m6-group-call", "m6-group-video-call", "m6-voice-chat", "m6-call-links", "business"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Scenarios() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if Scenarios()[0] != "default" {
		t.Fatal("Scenarios must return a copy")
	}
	_, err := New(Options{Scenario: "nope", AvatarDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "default") {
		t.Fatalf("unknown scenario error = %v, want mention of default", err)
	}
	b, err := New(Options{AvatarDir: t.TempDir()}) // empty scenario name = default
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	chats, _ := b.ListChats(context.Background())
	if len(chats) != 25 {
		t.Fatalf("default chats = %d", len(chats))
	}
}

func TestDefaultFixtureShape(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Seed: 7})
	chats, err := b.ListChats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 25 {
		t.Fatalf("chats = %d, want 25", len(chats))
	}
	var groups, pinned, muted, unread, with128 int
	kinds := map[model.MessageKind]bool{}
	has60, hasDeva, hasTr, hasEmoji, hasURL := false, false, false, false, false
	ids := map[string]bool{}
	for _, c := range chats {
		if ids[c.ID] {
			t.Fatalf("duplicate chat id %s", c.ID)
		}
		ids[c.ID] = true
		if c.Kind == model.ChatGroup {
			groups++
			if !strings.HasSuffix(c.ID, "@g.us") {
				t.Errorf("group id %s", c.ID)
			}
		} else if !strings.HasSuffix(c.ID, "@s.whatsapp.net") {
			t.Errorf("direct id %s", c.ID)
		}
		if c.Pinned {
			pinned++
		}
		if c.Muted {
			muted++
		}
		if c.Unread > 0 {
			unread++
		}
		if c.Unread == 128 {
			with128++
		}
		kinds[c.LastKind] = true
		if utf8.RuneCountInString(c.Name) == 60 {
			has60 = true
		}
		for _, r := range c.Name {
			switch {
			case r >= 0x0900 && r <= 0x097F:
				hasDeva = true
			case r == 'ı' || r == 'ş' || r == 'ğ' || r == 'İ':
				hasTr = true
			case r >= 0x1F300:
				hasEmoji = true
			}
		}
		if len(c.LastMessage) == 500 && strings.HasPrefix(c.LastMessage, "https://") && !strings.ContainsAny(c.LastMessage, " \n") {
			hasURL = true
		}
	}
	if groups < 6 || pinned != 3 || muted != 2 || unread != 5 || with128 != 1 {
		t.Errorf("groups=%d pinned=%d muted=%d unread=%d with128=%d", groups, pinned, muted, unread, with128)
	}
	for k := model.KindText; k < model.KindUnsupported; k++ { // unsupported rows are hidden
		if !kinds[k] {
			t.Errorf("no chat with last kind %d", k)
		}
	}
	if !has60 || !hasDeva || !hasTr || !hasEmoji || !hasURL {
		t.Errorf("60=%v deva=%v tr=%v emoji=%v url=%v", has60, hasDeva, hasTr, hasEmoji, hasURL)
	}
	if c := chatByID(t, chats, LongURLChatID); len(c.LastMessage) != 500 {
		t.Errorf("LongURLChatID last message len %d", len(c.LastMessage))
	}
	_ = chatByID(t, chats, GroupChatID)
	if chats[0].Pinned == false {
		t.Error("pinned chats should sort first")
	}

	// alice: ~300 msgs over 6 days, runs of senders, multi-line, all statuses.
	var all []model.Message
	var cur *model.Cursor
	for {
		page, err := b.FetchMessages(ctx, AliceChatID, 200, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		all = append(page, all...)
		c := model.CursorOf(page[0])
		cur = &c
	}
	if len(all) < 280 || len(all) > 320 {
		t.Fatalf("alice messages = %d", len(all))
	}
	span := all[len(all)-1].At.Sub(all[0].At)
	if span < 5*24*time.Hour || span > 6*24*time.Hour+time.Hour {
		t.Errorf("alice span = %v", span)
	}
	status := map[model.MessageStatus]bool{}
	multi, run := false, false
	for i, m := range all {
		if m.FromMe {
			status[m.Status] = true
		}
		if strings.Contains(m.Text, "\n") {
			multi = true
		}
		if i > 0 {
			if all[i-1].SenderID == m.SenderID {
				run = true
			}
			if !model.CursorOf(all[i-1]).Before(model.CursorOf(m)) {
				t.Fatalf("messages not strictly ordered at %d", i)
			}
		}
	}
	for s := model.StatusPending; s <= model.StatusRead; s++ {
		if !status[s] {
			t.Errorf("alice missing status %d", s)
		}
	}
	if !multi || !run {
		t.Errorf("multi=%v run=%v", multi, run)
	}

	// family group has exactly 5 named senders besides me.
	senders := map[string]bool{}
	var cursor *model.Cursor
	for {
		page, _ := b.FetchMessages(ctx, GroupChatID, 200, cursor)
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			if !m.FromMe {
				if m.SenderName == "" {
					t.Fatal("unnamed group sender")
				}
				senders[m.SenderName] = true
			}
		}
		c := model.CursorOf(page[0])
		cursor = &c
	}
	if len(senders) != 5 {
		t.Errorf("group senders = %v", senders)
	}

	// deterministic
	b2 := newTB(t, Options{Seed: 7})
	chats2, _ := b2.ListChats(ctx)
	if !reflect.DeepEqual(chats, chats2) {
		t.Error("same seed must give identical ListChats")
	}
	m1, _ := b.FetchMessages(ctx, AliceChatID, 200, nil)
	m2, _ := b2.FetchMessages(ctx, AliceChatID, 200, nil)
	if !reflect.DeepEqual(m1, m2) {
		t.Error("same seed must give identical messages")
	}
	b3 := newTB(t, Options{Seed: 8})
	m3, _ := b3.FetchMessages(ctx, AliceChatID, 200, nil)
	if reflect.DeepEqual(m1, m3) {
		t.Error("different seed should differ")
	}

	// relative timestamps: a Today chat and an older-than-a-week chat exist.
	var today, old bool
	for _, c := range chats {
		if fixedNow.Sub(c.LastAt) < 3*time.Hour {
			today = true
		}
		if fixedNow.Sub(c.LastAt) > 8*24*time.Hour {
			old = true
		}
	}
	if !today || !old {
		t.Errorf("today=%v old=%v", today, old)
	}
	// ListChats returns a copy.
	chats[0].Name = "zzz"
	again, _ := b.ListChats(ctx)
	if again[0].Name == "zzz" {
		t.Error("ListChats must return a copy")
	}
}

func TestEmptyAndSelf(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "empty"})
	chats, err := b.ListChats(ctx)
	if err != nil || len(chats) != 0 {
		t.Fatalf("chats=%v err=%v", chats, err)
	}
	p, err := b.Self(ctx)
	if err != nil || p.JID == "" || p.Name == "" {
		t.Fatalf("self=%+v err=%v", p, err)
	}
	if _, err := b.FetchMessages(ctx, "nobody@s.whatsapp.net", 10, nil); err == nil {
		t.Error("unknown chat should error")
	}
	if _, err := b.SendText(ctx, "nobody@s.whatsapp.net", "hi"); err == nil {
		t.Error("unknown chat send should error")
	}
	if err := b.MarkRead(ctx, "nobody@s.whatsapp.net", nil); err == nil {
		t.Error("unknown chat mark read should error")
	}
}

func TestFetchMessagesPaging(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "huge"})
	chats, _ := b.ListChats(ctx)
	if len(chats) != 1 || chats[0].ID != HugeChatID {
		t.Fatalf("huge chats = %+v", chats)
	}
	first, err := b.FetchMessages(ctx, HugeChatID, 50, nil)
	if err != nil || len(first) != 50 {
		t.Fatalf("first page %d err=%v", len(first), err)
	}
	cur := model.CursorOf(first[0])
	second, err := b.FetchMessages(ctx, HugeChatID, 50, &cur)
	if err != nil || len(second) != 50 {
		t.Fatalf("second page %d err=%v", len(second), err)
	}
	if !model.CursorOf(second[49]).Before(cur) {
		t.Fatal("second page must be strictly older than cursor")
	}
	seen := map[string]bool{}
	for _, m := range append(append([]model.Message{}, second...), first...) {
		if seen[m.ID] {
			t.Fatalf("overlap %s", m.ID)
		}
		seen[m.ID] = true
	}
	for i := 1; i < len(second); i++ {
		if !model.CursorOf(second[i-1]).Before(model.CursorOf(second[i])) {
			t.Fatal("not oldest->newest")
		}
	}
	// Page through the entire chat and verify contiguity and ordering.
	var pages [][]model.Message
	var cursor *model.Cursor
	for {
		p, err := b.FetchMessages(ctx, HugeChatID, 200, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(p) == 0 {
			break
		}
		for i := 1; i < len(p); i++ {
			if !model.CursorOf(p[i-1]).Before(model.CursorOf(p[i])) {
				t.Fatal("page not strictly oldest->newest")
			}
		}
		if len(pages) > 0 && !model.CursorOf(p[len(p)-1]).Before(model.CursorOf(pages[len(pages)-1][0])) {
			t.Fatal("pages overlap or are out of order")
		}
		pages = append(pages, p)
		c := model.CursorOf(p[0])
		cursor = &c
	}
	idSet := map[string]bool{}
	for _, p := range pages {
		for _, m := range p {
			idSet[m.ID] = true
		}
	}
	total := len(idSet)
	for i := 0; i < 5000; i++ {
		if id := fmt.Sprintf("huge-%05d", i); !idSet[id] {
			t.Fatalf("missing %s (ids not contiguous)", id)
		}
	}
	if total != 5000 {
		t.Fatalf("total = %d, want 5000", total)
	}
	one, _ := b.FetchMessages(ctx, HugeChatID, 0, nil)
	if len(one) != 1 {
		t.Errorf("limit 0 -> %d", len(one))
	}
	neg, _ := b.FetchMessages(ctx, HugeChatID, -5, nil)
	if len(neg) != 1 {
		t.Errorf("limit -5 -> %d", len(neg))
	}
	capped, _ := b.FetchMessages(ctx, HugeChatID, 10_000, nil)
	if len(capped) != 200 {
		t.Errorf("limit 10000 -> %d", len(capped))
	}
	// cursor before everything
	old := model.Cursor{At: time.Unix(0, 0), ID: ""}
	none, _ := b.FetchMessages(ctx, HugeChatID, 10, &old)
	if len(none) != 0 {
		t.Errorf("cursor before all -> %d", len(none))
	}
}

func TestSendTextLifecycle(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{StatusStep: time.Millisecond})
	m, err := b.SendText(ctx, AliceChatID, "  hello there \n")
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != model.StatusPending || !strings.HasPrefix(m.ID, "fake-") || m.Text != "hello there" || !m.FromMe || m.ChatID != AliceChatID {
		t.Fatalf("bad message %+v", m)
	}
	want := []model.MessageStatus{model.StatusSent, model.StatusDelivered, model.StatusRead}
	for _, w := range want {
		ev := waitEvent(t, b, 2*time.Second)
		if ev.Type != model.EventMessageStatus || ev.ChatID != AliceChatID || ev.NewStatus != w || len(ev.MessageIDs) != 1 || ev.MessageIDs[0] != m.ID {
			t.Fatalf("event %+v, want status %d", ev, w)
		}
	}
	page, _ := b.FetchMessages(ctx, AliceChatID, 1, nil)
	if len(page) != 1 || page[0].ID != m.ID || page[0].Status != model.StatusRead {
		t.Fatalf("latest = %+v", page)
	}
	chats, _ := b.ListChats(ctx)
	c := chatByID(t, chats, AliceChatID)
	if c.LastMessage != "hello there" || !c.LastFromMe || c.LastStatus != model.StatusRead {
		t.Errorf("chat summary %+v", c)
	}
	m2, _ := b.SendText(ctx, AliceChatID, "again")
	if m2.ID == m.ID {
		t.Error("ids must be unique")
	}
	for _, bad := range []string{"", "   \n\t "} {
		if _, err := b.SendText(ctx, AliceChatID, bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if _, err := b.SendText(ctx, AliceChatID, strings.Repeat("a", 65537)); err == nil {
		t.Error("65537 bytes should be rejected")
	}
	if _, err := b.SendText(ctx, AliceChatID, strings.Repeat("a", 65536)); err != nil {
		t.Errorf("65536 bytes should be accepted: %v", err)
	}
}

func TestSendTextDefaultStepAndClose(t *testing.T) {
	b := newTB(t, Options{})
	if b.opts.StatusStep != 700*time.Millisecond || b.opts.LoginDelay != 6*time.Second {
		t.Fatalf("defaults: %+v", b.opts)
	}
	if _, err := b.SendText(context.Background(), AliceChatID, "x"); err != nil {
		t.Fatal(err)
	}
	// Close while status goroutine is pending must not hang or panic.
	done := make(chan struct{})
	go func() { _ = b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close hung")
	}
	if _, err := b.SendText(context.Background(), AliceChatID, "y"); err == nil {
		t.Error("send after close should error")
	}
}

func TestIncoming(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{IncomingEvery: time.Millisecond})
	chats, _ := b.ListChats(ctx)
	ids := map[string]model.Chat{}
	for _, c := range chats {
		ids[c.ID] = c
	}
	for i := 0; i < 5; i++ {
		ev := waitEvent(t, b, 2*time.Second)
		for ev.Type == model.EventNotify {
			ev = waitEvent(t, b, 2*time.Second)
		}
		if ev.Type != model.EventNewMessage || ev.Message == nil {
			t.Fatalf("event %+v", ev)
		}
		if _, ok := ids[ev.Message.ChatID]; !ok {
			t.Fatalf("unknown chat %s", ev.Message.ChatID)
		}
		if ev.Message.FromMe || ev.Message.Text == "" {
			t.Fatalf("bad incoming %+v", ev.Message)
		}
		if ids[ev.Message.ChatID].Kind == model.ChatGroup && ev.Message.SenderName == "" {
			t.Fatal("group incoming needs sender name")
		}
	}
	after, _ := b.ListChats(ctx)
	var delta int
	for _, c := range after {
		delta += c.Unread - ids[c.ID].Unread
	}
	if delta < 1 {
		t.Error("incoming should raise unread")
	}
}

// Simulated incoming messages notify like the real backend: never for the
// open chat of a focused window, archived or muted chats.
func TestIncomingNotify(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	chats, _ := b.ListChats(ctx)
	byID := map[string]model.Chat{}
	for _, c := range chats {
		byID[c.ID] = c
	}
	b.SetActiveChat(AliceChatID)
	check := func(focused bool) (notified, quiet int) {
		b.SetWindowFocused(focused)
		for range 200 {
			b.incoming()
			ev := waitEvent(t, b, time.Second)
			if ev.Type != model.EventNewMessage {
				t.Fatalf("event %+v", ev)
			}
			c := byID[ev.ChatID]
			now := time.Now()
			want := !c.Archived && !(c.Muted && (c.MutedUntil.IsZero() || c.MutedUntil.After(now))) &&
				!(focused && c.ID == AliceChatID)
			var got *model.Event
			select {
			case n := <-b.Events():
				got = &n
			default:
			}
			if want != (got != nil) {
				t.Fatalf("chat %s (focused=%v): notify=%v, want %v", c.ID, focused, got != nil, want)
			}
			if got == nil {
				quiet++
				continue
			}
			notified++
			n := got.Notification
			if got.Type != model.EventNotify || n == nil || n.ChatID != c.ID || n.MessageID != ev.Message.ID ||
				n.Title != c.Name || n.Body == "" {
				t.Fatalf("notify %+v %+v", got, n)
			}
			if c.Kind == model.ChatGroup && n.Body != ev.Message.SenderName+": "+ev.Message.Text {
				t.Fatalf("group body %q", n.Body)
			}
		}
		return notified, quiet
	}
	if n, q := check(true); n == 0 || q == 0 {
		t.Fatalf("focused: %d notified, %d quiet", n, q)
	}
	if n, _ := check(false); n == 0 {
		t.Fatal("background: nothing notified")
	}
}

func TestIncomingOnEmptyScenario(t *testing.T) {
	b := newTB(t, Options{Scenario: "empty", IncomingEvery: time.Millisecond})
	select {
	case ev := <-b.Events():
		t.Fatalf("unexpected event %+v", ev)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestEventsFullDoesNotBlock(t *testing.T) {
	b := newTB(t, Options{IncomingEvery: 100 * time.Microsecond})
	time.Sleep(150 * time.Millisecond) // overflow 256-slot buffer; must not deadlock
	done := make(chan struct{})
	go func() { _ = b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked on full channel")
	}
}

func TestLoginScenario(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "login", LoginDelay: 40 * time.Millisecond})
	b.qrEvery = 10 * time.Millisecond
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Login(ctx); err != nil { // idempotent
		t.Fatal(err)
	}
	ev := waitEvent(t, b, time.Second)
	if ev.Type != model.EventQR || ev.QR != "2@fake-qr-1" {
		t.Fatalf("first event %+v", ev)
	}
	sawRotation := false
	for {
		ev = waitEvent(t, b, time.Second)
		if ev.Type == model.EventQR {
			if ev.QR == "2@fake-qr-1" {
				t.Fatal("QR must change")
			}
			sawRotation = true
			continue
		}
		break
	}
	if ev.Type != model.EventStatus || ev.Status != model.LoginLoggedIn {
		t.Fatalf("final event %+v", ev)
	}
	if !sawRotation {
		t.Error("expected QR rotation before login")
	}
	chats, _ := b.ListChats(ctx)
	if len(chats) != 25 {
		t.Errorf("login scenario chats = %d", len(chats))
	}
}

func TestLoginImmediateAndErrors(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, b, time.Second)
	if ev.Type != model.EventStatus || ev.Status != model.LoginLoggedIn {
		t.Fatalf("event %+v", ev)
	}
	_ = b.Close()
	if err := b.Login(ctx); err == nil {
		t.Error("login after close should error")
	}
	l := newTB(t, Options{Scenario: "login"})
	_ = l.Close()
	if err := l.Login(ctx); err == nil {
		t.Error("login after close should error")
	}
}

func TestLinked(t *testing.T) {
	for scenario, want := range map[string]bool{"": true, "offline": true, "login": false, "login-timeout": false} {
		if got := newTB(t, Options{Scenario: scenario}).Linked(); got != want {
			t.Errorf("scenario %q: linked = %v", scenario, got)
		}
	}
	ctx := context.Background()
	b := newTB(t, Options{LoginDelay: time.Millisecond})
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if b.Linked() {
		t.Error("linked after Logout")
	}
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	for ev := waitEvent(t, b, time.Second); ev.Status != model.LoginLoggedIn; ev = waitEvent(t, b, time.Second) {
	}
	if !b.Linked() {
		t.Error("not linked after the QR code was scanned")
	}
}

func TestLoginStopsOnClose(t *testing.T) {
	b := newTB(t, Options{Scenario: "login", LoginDelay: time.Hour})
	b.qrEvery = time.Millisecond
	_ = b.Login(context.Background())
	time.Sleep(10 * time.Millisecond)
	done := make(chan struct{})
	go func() { _ = b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close hung with login goroutine")
	}
}

func TestCtxCancelled(t *testing.T) {
	b := newTB(t, Options{Scenario: "login"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	checks := map[string]func() error{
		"Login": func() error { return b.Login(ctx) },
		"Self":  func() error { _, e := b.Self(ctx); return e },
		"ListChats": func() error {
			_, e := b.ListChats(ctx)
			return e
		},
		"FetchMessages": func() error { _, e := b.FetchMessages(ctx, AliceChatID, 10, nil); return e },
		"SendText":      func() error { _, e := b.SendText(ctx, AliceChatID, "x"); return e },
		"MarkRead":      func() error { return b.MarkRead(ctx, AliceChatID, nil) },
		"AvatarPath":    func() error { _, e := b.AvatarPath(ctx, AliceChatID); return e },
	}
	for name, f := range checks {
		if err := f(); err != context.Canceled {
			t.Errorf("%s: err = %v, want context.Canceled", name, err)
		}
	}
}

func TestCloseIdempotent(t *testing.T) {
	b := newTB(t, Options{IncomingEvery: time.Millisecond})
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(time.Second)
	for {
		select {
		case _, ok := <-b.Events():
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("events channel not closed")
		}
	}
}

func TestAvatarPath(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "nested", "avatars")
	b := newTB(t, Options{AvatarDir: dir})
	chats, _ := b.ListChats(ctx)
	n := 0
	for _, c := range chats {
		p, err := b.AvatarPath(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if p == "" {
			continue
		}
		n++
		f, err := os.Open(p)
		if err != nil {
			t.Fatalf("open %s: %v", p, err)
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatalf("decode %s: %v", p, err)
		}
		if bd := img.Bounds(); bd.Dx() != 96 || bd.Dy() != 96 {
			t.Errorf("size %v", bd)
		}
	}
	if n != 4 {
		t.Fatalf("avatars = %d, want 4", n)
	}
	if p, err := b.AvatarPath(ctx, "stranger@s.whatsapp.net"); p != "" || err != nil {
		t.Errorf("unknown jid -> %q %v", p, err)
	}
}

func TestAvatarDirErrors(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{AvatarDir: filepath.Join(f, "sub")}); err == nil {
		t.Error("expected error when avatar dir cannot be created")
	}
	// Default dir: under the user cache dir, per scenario (M2).
	cache := t.TempDir()
	orig := userCacheDir
	t.Cleanup(func() { userCacheDir = orig })
	userCacheDir = func() (string, error) { return cache, nil }
	b, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := b.AvatarPath(ctx, AliceChatID)
	b.Close()
	want := filepath.Join(cache, "whats4linux", "fake", "default", "avatars")
	if err != nil || filepath.Dir(p) != want {
		t.Fatalf("default avatar %q %v, want under %s", p, err, want)
	}
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("avatar dir %v %v", fi, err)
	}
	if d, _ := defaultAvatarDir("huge", userCacheDir); d != filepath.Join(cache, "whats4linux", "fake", "huge", "avatars") {
		t.Fatalf("huge avatar dir %q", d)
	}
	userCacheDir = func() (string, error) { return "", errors.New("no home") }
	if _, err := New(Options{Scenario: "empty"}); err == nil {
		t.Fatal("no cache dir accepted")
	}
	// write failure: dir path occupied by a directory named like the avatar file
	if _, err := writeAvatar(t.TempDir(), "x@s.whatsapp.net", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := writeAvatar(filepath.Join(f, "sub"), "x", 0); err == nil {
		t.Error("expected write error")
	}
}

func TestMarkRead(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	chats, _ := b.ListChats(ctx)
	var target model.Chat
	for _, c := range chats {
		if c.Unread == 128 {
			target = c
		}
	}
	if target.ID == "" {
		t.Fatal("no 128-unread chat")
	}
	if err := b.MarkRead(ctx, target.ID, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	chats, _ = b.ListChats(ctx)
	if got := chatByID(t, chats, target.ID).Unread; got != 0 {
		t.Errorf("unread = %d", got)
	}
	// A chat marked unread loses its mark when read.
	b.mu.Lock()
	b.chats[target.ID].MarkedUnread = true
	b.mu.Unlock()
	if err := b.MarkRead(ctx, target.ID, nil); err != nil {
		t.Fatal(err)
	}
	chats, _ = b.ListChats(ctx)
	if chatByID(t, chats, target.ID).MarkedUnread {
		t.Error("MarkRead kept the mark")
	}
}

func TestSendKeepsMessagesOrderedWithEqualTimestamps(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{StatusStep: time.Hour})
	for i := 0; i < 3; i++ {
		if _, err := b.SendText(ctx, AliceChatID, "same instant"); err != nil {
			t.Fatal(err)
		}
	}
	page, _ := b.FetchMessages(ctx, AliceChatID, 3, nil)
	for i := 1; i < len(page); i++ {
		if !model.CursorOf(page[i-1]).Before(model.CursorOf(page[i])) {
			t.Fatalf("unordered: %+v", page)
		}
	}
}

func TestConcurrentCloseStrict(t *testing.T) {
	b := newTB(t, Options{IncomingEvery: time.Millisecond})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = b.Close()
			for {
				select {
				case _, ok := <-b.Events():
					if !ok {
						return
					}
				default:
					t.Error("Close returned before Events channel was closed")
					return
				}
			}
		}()
	}
	wg.Wait()
}

func allMessages(t *testing.T, b *Backend, chatID string) []model.Message {
	t.Helper()
	var all []model.Message
	var cur *model.Cursor
	for {
		page, err := b.FetchMessages(context.Background(), chatID, 200, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			return all
		}
		all = append(page, all...)
		c := model.CursorOf(page[0])
		cur = &c
	}
}

func checkEntities(t *testing.T, m model.Message) {
	t.Helper()
	for _, e := range m.Entities {
		if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(m.Text) ||
			!utf8.ValidString(m.Text[e.Offset:e.Offset+e.Length]) {
			t.Fatalf("message %s: bad entity %+v for %q", m.ID, e, m.Text)
		}
	}
}

func TestFixtureEntities(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Seed: 7})
	chats, _ := b.ListChats(ctx)
	seen := map[model.EntityType]bool{}
	var mention model.Entity
	var mentionMsg model.Message
	for _, c := range chats {
		for _, m := range allMessages(t, b, c.ID) {
			checkEntities(t, m)
			if strings.ContainsAny(m.Text, "*") {
				t.Errorf("message %s still has markup: %q", m.ID, m.Text)
			}
			if m.Kind == model.KindDeleted != m.Deleted {
				t.Errorf("message %s: kind %d deleted %v", m.ID, m.Kind, m.Deleted)
			}
			for _, e := range m.Entities {
				seen[e.Type] = true
				if e.Type == textfmt.Mention {
					mention, mentionMsg = e, m
				}
			}
		}
	}
	for _, typ := range []model.EntityType{textfmt.Bold, textfmt.URL, textfmt.Mention} {
		if !seen[typ] {
			t.Errorf("no fixture message with entity type %d", typ)
		}
	}
	if mentionMsg.ChatID != GroupChatID {
		t.Fatalf("mention in chat %q, want family group", mentionMsg.ChatID)
	}
	if mentionMsg.Text[mention.Offset:mention.Offset+mention.Length] != "@"+strings.TrimSuffix(mention.Data, "@s.whatsapp.net") {
		t.Errorf("mention covers %q, data %q", mentionMsg.Text[mention.Offset:mention.Offset+mention.Length], mention.Data)
	}
	members := map[string]bool{}
	for _, m := range allMessages(t, b, GroupChatID) {
		if !m.FromMe {
			members[m.SenderID] = true
		}
	}
	if !members[mention.Data] || mention.Data == mentionMsg.SenderID {
		t.Errorf("mention %q is not another group member (%v)", mention.Data, members)
	}
	if c := chatByID(t, chats, GroupChatID); c.LastMessage != "Don't forget Sunday lunch at 1, everyone!" {
		t.Errorf("group last message %q must be plain text", c.LastMessage)
	}
}

func TestSendTextMarkup(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{StatusStep: time.Hour})
	m, err := b.SendText(ctx, AliceChatID, " *hi* see https://example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if m.Text != "hi see https://example.com" || len(m.Entities) != 2 ||
		m.Entities[0].Type != textfmt.Bold || m.Entities[1].Type != textfmt.URL {
		t.Fatalf("got %q %+v", m.Text, m.Entities)
	}
	page, _ := b.FetchMessages(ctx, AliceChatID, 1, nil)
	if !reflect.DeepEqual(page[0], m) {
		t.Errorf("stored %+v, want %+v", page[0], m)
	}
	chats, _ := b.ListChats(ctx)
	if c := chatByID(t, chats, AliceChatID); c.LastMessage != "hi see https://example.com" || !reflect.DeepEqual(c.LastEntities, m.Entities) {
		t.Errorf("last message %q %+v", c.LastMessage, c.LastEntities)
	}
	// Plain text has no entities.
	if m, _ := b.SendText(ctx, AliceChatID, "plain"); m.Entities != nil {
		t.Errorf("plain entities %+v", m.Entities)
	}
	// Markup that leaves no visible text is rejected.
	if _, err := b.SendText(ctx, AliceChatID, "``` ```"); err == nil {
		t.Error("expected error for blank parsed text")
	}
}

func TestLogoutReturnsToQR(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{LoginDelay: 20 * time.Millisecond})
	b.qrEvery = time.Hour
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventStatus || ev.Status != model.LoginLoggedIn {
		t.Fatalf("event %+v", ev)
	}
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventLoggedOut || ev.Status != model.LoginLoggedOut {
		t.Fatalf("logout event %+v", ev)
	}
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventQR || ev.QR != "2@fake-qr-1" {
		t.Fatalf("after logout login should show QR, got %+v", ev)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventStatus || ev.Status != model.LoginLoggedIn {
		t.Fatalf("event %+v", ev)
	}
}

func TestLogoutDuringLoginStopsFlow(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "login", LoginDelay: time.Hour})
	b.qrEvery = time.Hour
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventQR {
		t.Fatalf("event %+v", ev)
	}
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventLoggedOut {
		t.Fatalf("event %+v", ev)
	}
	if err := b.Logout(ctx); err != nil { // logging out twice is harmless
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventLoggedOut {
		t.Fatalf("event %+v", ev)
	}
	// A new login restarts the QR sequence from the first code.
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventQR || ev.QR != "2@fake-qr-1" {
		t.Fatalf("event %+v", ev)
	}
	done := make(chan struct{})
	go func() { _ = b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close hung")
	}
}

func TestLogoutErrors(t *testing.T) {
	b := newTB(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.Logout(ctx); err != context.Canceled {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	_ = b.Close()
	if err := b.Logout(context.Background()); err != ErrClosed {
		t.Errorf("err = %v, want ErrClosed", err)
	}
}

// A Logout that wins the lock race against a firing QR tick or login timer
// must suppress the stale event.
func TestLoginLoopRespectsLogoutRace(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "login", LoginDelay: 5 * time.Millisecond})
	b.qrEvery = time.Millisecond
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	time.Sleep(30 * time.Millisecond) // both timers fire; the loop blocks on b.mu
	close(b.loginStop)
	b.started = false
	b.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	for {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventStatus {
				t.Fatalf("stale login event after logout: %+v", ev)
			}
			continue
		default:
		}
		break
	}
	if !b.needQR {
		t.Error("needQR must survive a cancelled login")
	}
}

func TestStopped(t *testing.T) {
	c := make(chan struct{})
	if stopped(c) {
		t.Error("open channel reported stopped")
	}
	close(c)
	if !stopped(c) {
		t.Error("closed channel not reported stopped")
	}
}

func TestMentionMemberAvoidsSender(t *testing.T) {
	for who, want := range map[int]string{-1: direct(100100), 0: direct(100101), 3: direct(100100)} {
		m := model.Message{Kind: model.KindImage, FileName: "x.jpg", Deleted: true, Edited: true, Forwarded: true}
		mentionMember(&m, who, 1)
		if m.Kind != model.KindText || m.FileName != "" || m.Deleted || m.Edited || m.Forwarded {
			t.Errorf("who=%d: not reset %+v", who, m)
		}
		if len(m.Entities) != 2 || m.Entities[0].Type != textfmt.Mention || m.Entities[0].Data != want {
			t.Errorf("who=%d: entities %+v, want mention of %s", who, m.Entities, want)
		}
	}
}

func TestLoginTimeoutScenario(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "login-timeout", LoginDelay: 20 * time.Millisecond})
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventQR || ev.QR != qrCode(1) {
		t.Fatalf("first event %+v", ev)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventStatus || ev.Status != model.LoginTimeout {
		t.Fatalf("expected timeout, got %+v", ev)
	}
	// Try again: a normal flow that logs in.
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Type != model.EventQR {
		t.Fatalf("retry event %+v", ev)
	}
	for {
		ev := waitEvent(t, b, time.Second)
		if ev.Type == model.EventStatus {
			if ev.Status != model.LoginLoggedIn {
				t.Fatalf("retry ended %+v", ev)
			}
			break
		}
	}
	if chats, err := b.ListChats(ctx); err != nil || len(chats) == 0 {
		t.Fatalf("login-timeout scenario chats %d %v", len(chats), err)
	}
}

func TestOfflineScenario(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "offline", LoginDelay: 20 * time.Millisecond})
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	for _, want := range []model.LoginStatus{model.LoginLoggedIn, model.LoginConnecting, model.LoginDisconnected} {
		if ev := waitEvent(t, b, time.Second); ev.Type != model.EventStatus || ev.Status != want {
			t.Fatalf("want %q, got %+v", want, ev)
		}
	}
	// A repeated Login announces logged_in again without a second attempt.
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, b, time.Second); ev.Status != model.LoginLoggedIn {
		t.Fatalf("repeat %+v", ev)
	}
	select {
	case ev := <-b.Events():
		t.Fatalf("unexpected %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	if chats, err := b.ListChats(ctx); err != nil || len(chats) == 0 {
		t.Fatalf("offline scenario chats %d %v", len(chats), err)
	}
	// Close while still connecting stops the timer.
	c := newTB(t, Options{Scenario: "offline", LoginDelay: time.Hour})
	if err := c.Login(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung with the offline timer")
	}
}
