package gtkui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// menuT0 is the clock of the menu tests.
var menuT0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// msgMenuBackend is a minimal backend for the menu's pure tests: optional
// GroupService and MessageActions are added by the wrappers below.
type msgMenuBackend struct{ model.Backend }

// menuGroupBackend answers GroupDetails with admin / err and counts calls.
type menuGroupBackend struct {
	msgMenuBackend
	mu    sync.Mutex
	admin bool
	err   error
	calls int
	gate  chan struct{} // nil = answer at once
}

func (b *menuGroupBackend) GroupDetails(ctx context.Context, chatID string) (model.GroupInfo, error) {
	b.mu.Lock()
	b.calls++
	gate, admin, err := b.gate, b.admin, b.err
	b.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return model.GroupInfo{}, err
	}
	return model.GroupInfo{JID: chatID, SelfIsAdmin: admin}, nil
}

func (b *menuGroupBackend) LeaveGroup(context.Context, string) error { return nil }

func (b *menuGroupBackend) callCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

// menuActionsBackend implements model.MessageActions (no-ops).
type menuActionsBackend struct{ msgMenuBackend }

func (menuActionsBackend) SendTextWith(context.Context, string, string, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}
func (menuActionsBackend) React(context.Context, string, string, string) error    { return nil }
func (menuActionsBackend) PinMessage(context.Context, string, string, bool) error { return nil }
func (menuActionsBackend) DeleteForMe(context.Context, string, []string) error    { return nil }
func (menuActionsBackend) Revoke(context.Context, string, string) error           { return nil }
func (menuActionsBackend) ListPinned(context.Context, string) ([]model.PinnedMessage, error) {
	return nil, nil
}
func (menuActionsBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, nil
}

// menuHost returns a Host on b whose Post queues callbacks for run.
func menuHost(b model.Backend, now *time.Time) (*Host, chan func()) {
	q := make(chan func(), 16)
	c := &Context{Ctx: context.Background(), Backend: b, Post: func(f func()) { q <- f },
		Now: func() time.Time { return *now }}
	return c.Host(), q
}

func menuRunPosted(t *testing.T, q chan func()) {
	t.Helper()
	select {
	case f := <-q:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("no posted callback")
	}
}

var (
	menuGroup  = model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	menuDirect = model.Chat{ID: "a@s.whatsapp.net", Kind: model.ChatDirect}
)

func TestDeleteChoices(t *testing.T) {
	now := menuT0
	own := func(age time.Duration) model.Message {
		return model.Message{ID: "1", FromMe: true, Kind: model.KindText, Text: "x", Status: model.StatusRead, At: now.Add(-age)}
	}
	other := model.Message{ID: "2", SenderID: "b@s.whatsapp.net", Kind: model.KindText, Text: "y", Status: model.StatusRead, At: now.Add(-time.Minute)}
	cases := []struct {
		name           string
		m              model.Message
		chat           model.Chat
		admin          bool
		everyone, mine bool
	}{
		{"own fresh", own(4 * time.Minute), menuDirect, false, true, true},
		{"own 59:59:59", own(view.RevokeWindow - time.Second), menuDirect, false, true, true},
		{"own at window", own(view.RevokeWindow), menuDirect, false, false, true},
		{"own old", own(3 * 24 * time.Hour), menuDirect, false, false, true},
		{"others direct", other, menuDirect, true, false, true},
		{"others group non-admin", other, menuGroup, false, false, true},
		{"others group admin", other, menuGroup, true, true, true},
		{"notice", model.Message{ID: "n", Kind: model.KindPinNotice, FromMe: true, At: now}, menuGroup, true, false, false},
		{"pending", func() model.Message { m := own(0); m.Status = model.StatusPending; return m }(), menuDirect, false, false, false},
		{"failed", func() model.Message { m := own(0); m.Status = model.StatusFailed; return m }(), menuDirect, false, false, true},
		{"revoked", func() model.Message { m := own(0); m.Deleted = true; return m }(), menuDirect, false, false, true},
		{"revoked kind", func() model.Message { m := own(0); m.Kind = model.KindDeleted; return m }(), menuDirect, false, false, true},
		{"zero message", model.Message{}, model.Chat{}, false, false, true},
		{"incoming without status", model.Message{ID: "z", Kind: model.KindText, At: now}, menuGroup, true, true, true},
	}
	for _, c := range cases {
		everyone, mine := deleteChoices(c.m, c.chat, c.admin, now)
		if everyone != c.everyone || mine != c.mine {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", c.name, everyone, mine, c.everyone, c.mine)
		}
	}
}

func TestDeleteErrorText(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{model.ErrExpired, "You can no longer delete this message for everyone"},
		{fmt.Errorf("revoke: %w", model.ErrExpired), "You can no longer delete this message for everyone"},
		{model.ErrNotAllowed, "You can't delete this message for everyone"},
		{fmt.Errorf("wrapped: %w", model.ErrNotAllowed), "You can't delete this message for everyone"},
		{model.ErrNotFound, "Couldn't delete message"},
		{context.DeadlineExceeded, "You're offline — try again when connected"},
		{fmt.Errorf("revoke: %w", model.ErrOffline), "You're offline — try again when connected"},
		// Offline is detected by model.ErrOffline, never by the error text.
		{errors.New("websocket not connected"), "Couldn't delete message"},
		{fmt.Errorf("send: %w", errors.New("client not ready")), "Couldn't delete message"},
		{errors.New(strings.Repeat("x", 1<<20)), "Couldn't delete message"},
	}
	for _, c := range cases {
		if got := deleteErrorText(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
	// Delete for me: offline or generic (no revoke wording).
	forMe := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{model.ErrNotAllowed, "Couldn't delete message"},
		{model.ErrNotFound, "Couldn't delete message"},
		{errors.New("not connected"), "Couldn't delete message"},
		{fmt.Errorf("x: %w", model.ErrOffline), "You're offline — try again when connected"},
		{context.DeadlineExceeded, "You're offline — try again when connected"},
	}
	for _, c := range forMe {
		if got := deleteForMeErrorText(c.err); got != c.want {
			t.Errorf("for me %v: %q, want %q", c.err, got, c.want)
		}
	}
}

func TestInfoNeedsRefresh(t *testing.T) {
	const chat, id = "g@g.us", "m1"
	many := make([]string, 10000)
	for i := range many {
		many[i] = fmt.Sprintf("x%d", i)
	}
	many[9999] = id
	cases := []struct {
		name            string
		ev              model.Event
		refresh, closes bool
	}{
		{"receipt", model.Event{Type: model.EventReceipt, ChatID: chat, MessageIDs: []string{id}}, true, false},
		{"status", model.Event{Type: model.EventMessageStatus, ChatID: chat, MessageIDs: []string{"o", id}}, true, false},
		{"receipt 10000 ids", model.Event{Type: model.EventReceipt, ChatID: chat, MessageIDs: many}, true, false},
		{"other message", model.Event{Type: model.EventReceipt, ChatID: chat, MessageIDs: []string{"o"}}, false, false},
		{"other chat", model.Event{Type: model.EventReceipt, ChatID: "x@g.us", MessageIDs: []string{id}}, false, false},
		{"no ids", model.Event{Type: model.EventMessageStatus, ChatID: chat}, false, false},
		{"reaction", model.Event{Type: model.EventReaction, ChatID: chat, MessageIDs: []string{id}}, false, false},
		{"removed", model.Event{Type: model.EventMessageRemoved, ChatID: chat, MessageIDs: []string{id}}, false, true},
		{"revoked", model.Event{Type: model.EventMessageDeleted, ChatID: chat, MessageIDs: []string{id}}, false, true},
		{"removed other", model.Event{Type: model.EventMessageRemoved, ChatID: chat, MessageIDs: []string{"o"}}, false, false},
		{"revoked other chat", model.Event{Type: model.EventMessageDeleted, ChatID: "z", MessageIDs: []string{id}}, false, false},
	}
	for _, c := range cases {
		if got := infoNeedsRefresh(c.ev, chat, id); got != c.refresh {
			t.Errorf("%s: refresh %v", c.name, got)
		}
		if got := infoClosedBy(c.ev, chat, id); got != c.closes {
			t.Errorf("%s: closes %v", c.name, got)
		}
	}
	// An empty chat ID never matches.
	ev := model.Event{Type: model.EventReceipt, MessageIDs: []string{id}}
	if infoNeedsRefresh(ev, "", id) || infoClosedBy(model.Event{Type: model.EventMessageRemoved, MessageIDs: []string{id}}, "", id) {
		t.Fatal("empty chat matched")
	}
}

func TestSelfIsAdminCache(t *testing.T) {
	now := menuT0

	// Unsupported backend: false at once, no call.
	h, _ := menuHost(msgMenuBackend{}, &now)
	var res []bool
	selfIsAdmin(h, menuGroup, func(a bool) { res = append(res, a) })
	if len(res) != 1 || res[0] {
		t.Fatalf("unsupported: %v", res)
	}

	// Non-group: false without a call.
	gb := &menuGroupBackend{admin: true}
	h, q := menuHost(gb, &now)
	res = nil
	selfIsAdmin(h, menuDirect, func(a bool) { res = append(res, a) })
	selfIsAdmin(h, model.Chat{Kind: model.ChatGroup}, func(a bool) { res = append(res, a) })
	if len(res) != 2 || res[0] || res[1] || gb.callCount() != 0 {
		t.Fatalf("non-group: %v calls %d", res, gb.callCount())
	}

	// Admin: one call, then cached; a nil done is allowed.
	res = nil
	selfIsAdmin(h, menuGroup, func(a bool) { res = append(res, a) })
	menuRunPosted(t, q)
	if len(res) != 1 || !res[0] || gb.callCount() != 1 {
		t.Fatalf("admin: %v calls %d", res, gb.callCount())
	}
	selfIsAdmin(h, menuGroup, func(a bool) { res = append(res, a) })
	selfIsAdmin(h, menuGroup, nil)
	if len(res) != 2 || !res[1] || gb.callCount() != 1 || adminCacheOf(h).calls != 1 {
		t.Fatalf("cached: %v calls %d", res, gb.callCount())
	}

	// Expired after the TTL; a clock that went backwards also refreshes.
	for _, at := range []time.Time{menuT0.Add(adminCacheTTL), menuT0.Add(-time.Second)} {
		now = at
		before := gb.callCount()
		selfIsAdmin(h, menuGroup, func(a bool) { res = append(res, a) })
		menuRunPosted(t, q)
		if gb.callCount() != before+1 {
			t.Fatalf("not refreshed at %v", at)
		}
	}
	now = menuT0

	// Concurrent requests share one call.
	gb2 := &menuGroupBackend{admin: true, gate: make(chan struct{})}
	h2, q2 := menuHost(gb2, &now)
	res = nil
	for range 3 {
		selfIsAdmin(h2, menuGroup, func(a bool) { res = append(res, a) })
	}
	close(gb2.gate)
	menuRunPosted(t, q2)
	if len(res) != 3 || !res[0] || !res[2] || gb2.callCount() != 1 {
		t.Fatalf("shared: %v calls %d", res, gb2.callCount())
	}

	// Errors answer false and are not cached.
	gb3 := &menuGroupBackend{err: model.ErrNotFound}
	h3, q3 := menuHost(gb3, &now)
	res = nil
	selfIsAdmin(h3, menuGroup, func(a bool) { res = append(res, a) })
	menuRunPosted(t, q3)
	selfIsAdmin(h3, menuGroup, func(a bool) { res = append(res, a) })
	menuRunPosted(t, q3)
	if len(res) != 2 || res[0] || res[1] || gb3.callCount() != 2 {
		t.Fatalf("error: %v calls %d", res, gb3.callCount())
	}

	// A panicking callback does not stop the others.
	gb4 := &menuGroupBackend{admin: true, gate: make(chan struct{})}
	h4, q4 := menuHost(gb4, &now)
	res = nil
	selfIsAdmin(h4, menuGroup, func(bool) { panic("boom") })
	selfIsAdmin(h4, menuGroup, func(a bool) { res = append(res, a) })
	close(gb4.gate)
	menuRunPosted(t, q4)
	if len(res) != 1 || !res[0] {
		t.Fatalf("after panic: %v", res)
	}

	// A lookup whose result is never posted is abandoned after adminStale:
	// its waiters get false and a new call starts; the late answer of the
	// old call is cached but runs nobody.
	gb5 := &menuGroupBackend{admin: true, gate: make(chan struct{})}
	h5, q5 := menuHost(gb5, &now)
	res = nil
	selfIsAdmin(h5, menuGroup, func(a bool) { res = append(res, a) })
	now = menuT0.Add(adminStale)
	selfIsAdmin(h5, menuGroup, func(a bool) { res = append(res, a) })
	if len(res) != 1 || res[0] || adminCacheOf(h5).calls != 2 {
		t.Fatalf("stale: %v calls %d", res, adminCacheOf(h5).calls)
	}
	close(gb5.gate)
	menuRunPosted(t, q5)
	menuRunPosted(t, q5)
	if len(res) != 2 || !res[1] || len(adminCacheOf(h5).waiting) != 0 {
		t.Fatalf("after stale: %v", res)
	}
	// A clock that went backwards also abandons the lookup.
	gb6 := &menuGroupBackend{admin: true, gate: make(chan struct{})}
	h6, q6 := menuHost(gb6, &now)
	res = nil
	selfIsAdmin(h6, menuGroup, func(a bool) { res = append(res, a) })
	now = now.Add(-time.Minute)
	selfIsAdmin(h6, menuGroup, func(a bool) { res = append(res, a) })
	close(gb6.gate)
	menuRunPosted(t, q6)
	menuRunPosted(t, q6)
	if len(res) != 2 || res[0] || !res[1] {
		t.Fatalf("clock back: %v", res)
	}
	now = menuT0

	// Logout abandons every lookup in flight; the late result runs nobody.
	gb7 := &menuGroupBackend{admin: true, gate: make(chan struct{})}
	h7, q7 := menuHost(gb7, &now)
	res = nil
	selfIsAdmin(h7, menuGroup, func(a bool) { res = append(res, a) })
	selfIsAdmin(h7, model.Chat{ID: "g2@g.us", Kind: model.ChatGroup}, func(a bool) { res = append(res, a) })
	onAdminLoggedOut(h7, model.Event{Type: model.EventLoggedOut})
	if len(res) != 2 || res[0] || res[1] || len(adminCacheOf(h7).waiting) != 0 {
		t.Fatalf("logout: %v", res)
	}
	close(gb7.gate)
	menuRunPosted(t, q7)
	menuRunPosted(t, q7)
	if len(res) != 2 {
		t.Fatalf("late result ran a waiter: %v", res)
	}
	// Logout without any lookup, and on a Host without the cache.
	onAdminLoggedOut(h7, model.Event{Type: model.EventLoggedOut})
	h8, _ := menuHost(msgMenuBackend{}, &now)
	onAdminLoggedOut(h8, model.Event{Type: model.EventLoggedOut})
	adminCacheOf(h8).drop("none")

	// No Host, no Post: false.
	res = nil
	selfIsAdmin(nil, menuGroup, func(a bool) { res = append(res, a) })
	noPost := (&Context{Backend: &menuGroupBackend{admin: true}}).Host()
	selfIsAdmin(noPost, menuGroup, func(a bool) { res = append(res, a) })
	if len(res) != 2 || res[0] || res[1] {
		t.Fatalf("no host/post: %v", res)
	}
}

func TestMenuVisibleAdapters(t *testing.T) {
	now := menuT0
	plain, _ := menuHost(msgMenuBackend{}, &now)
	acts, _ := menuHost(menuActionsBackend{}, &now)
	own := model.Message{ID: "1", FromMe: true, Kind: model.KindText, Text: "hi", Status: model.StatusRead, At: now}
	in := model.Message{ID: "2", SenderID: "b@s.whatsapp.net", Kind: model.KindText, Text: "yo", At: now}
	caption := model.Message{ID: "3", Kind: model.KindImage, Text: "a caption", At: now}
	photo := model.Message{ID: "4", Kind: model.KindImage, At: now}
	notice := model.Message{ID: "5", Kind: model.KindPinNotice, Text: "pinned", FromMe: true, At: now}
	revoked := model.Message{ID: "6", Kind: model.KindText, Text: "gone", Deleted: true, FromMe: true, Status: model.StatusRead, At: now}
	revokedKind := model.Message{ID: "7", Kind: model.KindDeleted, Text: "gone", At: now}
	pending := own
	pending.Status = model.StatusPending

	ctx := func(h *Host, m model.Message) MessageActionCtx {
		return MessageActionCtx{Host: h, Chat: menuDirect, Msg: m}
	}
	cases := []struct {
		name               string
		a                  MessageActionCtx
		copy, info, delete bool
	}{
		{"own", ctx(acts, own), true, true, true},
		{"own without actions", ctx(plain, own), true, false, false},
		{"incoming", ctx(acts, in), true, false, true},
		{"caption", ctx(acts, caption), true, false, true},
		{"photo", ctx(acts, photo), false, false, true},
		{"notice", ctx(acts, notice), false, false, false},
		{"revoked", ctx(acts, revoked), false, false, true},
		{"revoked kind", ctx(acts, revokedKind), false, false, true},
		{"pending", ctx(acts, pending), true, false, false},
		{"nil host", ctx(nil, own), true, false, false},
	}
	for _, c := range cases {
		if got := copyVisible(c.a); got != c.copy {
			t.Errorf("%s: copy %v", c.name, got)
		}
		if got := infoVisible(c.a); got != c.info {
			t.Errorf("%s: info %v", c.name, got)
		}
		if got := deleteVisible(c.a); got != c.delete {
			t.Errorf("%s: delete %v", c.name, got)
		}
	}
	if copyMessage(acts, model.Message{}) || copyText(nil, model.Message{}) != "" {
		t.Fatal("copied an empty text")
	}
}

func TestMenuRegistrations(t *testing.T) {
	isolateExtensions(t)
	registerMessageMenuCore()
	var ids []string
	for _, a := range extensions.msgActions {
		ids = append(ids, a.ID)
		if a.Icon == nil || a.Label == "" {
			t.Errorf("%s: no icon or label", a.ID)
		}
	}
	if strings.Join(ids, ",") != "message.retry,copy,info,delete" {
		t.Fatalf("actions %v", ids)
	}
	if !extensions.msgActions[3].Danger || extensions.msgActions[0].Danger || extensions.msgActions[1].Danger {
		t.Fatal("danger flags")
	}
	for _, name := range []string{"m3-menu", "m3-delete", "m3-msginfo", "m3-msginfo-direct"} {
		if extensions.shots[name] == nil {
			t.Errorf("screenshot action %s missing", name)
		}
	}
	for _, typ := range []model.EventType{model.EventReceipt, model.EventMessageStatus, model.EventMessageRemoved, model.EventMessageDeleted, model.EventLoggedOut} {
		if len(extensions.events[typ]) == 0 {
			t.Errorf("no handler for %v", typ)
		}
	}
}

func TestSectionStatus(t *testing.T) {
	cases := map[string]model.MessageStatus{
		view.TitleReadBy: model.StatusRead, view.TitleRead: model.StatusRead,
		view.TitlePlayedBy: model.StatusPlayed, view.TitlePlayed: model.StatusPlayed,
		view.TitleDeliveredTo: model.StatusDelivered, view.TitleDelivered: model.StatusDelivered,
		view.TitleSentTo: model.StatusSent, view.TitleSent: model.StatusSent, "": model.StatusSent,
	}
	for title, want := range cases {
		if got := sectionStatus(title); got != want {
			t.Errorf("%q: %v", title, got)
		}
	}
}

func TestSenderLabel(t *testing.T) {
	now := menuT0
	h, _ := menuHost(msgMenuBackend{}, &now)
	cases := []struct {
		m    model.Message
		want string
	}{
		{model.Message{SenderName: "Kavya", SenderID: "91@s.whatsapp.net"}, "Kavya"},
		{model.Message{SenderID: "919800030101@s.whatsapp.net"}, "+919800030101"},
		{model.Message{SenderID: "919800030101:12@s.whatsapp.net"}, "+919800030101"},
		{model.Message{SenderID: "237128834596345@lid"}, "~237128834596345"},
		{model.Message{}, "Unknown"},
	}
	for _, c := range cases {
		if got := senderLabel(h, c.m); got != c.want {
			t.Errorf("%+v: %q, want %q", c.m, got, c.want)
		}
	}
	if got := senderLabel(nil, model.Message{SenderID: "1@s.whatsapp.net"}); got != "+1" {
		t.Fatalf("nil host: %q", got)
	}
}

func TestHostNow(t *testing.T) {
	now := menuT0
	h, _ := menuHost(msgMenuBackend{}, &now)
	if !hostNow(h).Equal(menuT0) {
		t.Fatal("context clock ignored")
	}
	if d := time.Since(hostNow(nil)); d < 0 || d > time.Minute {
		t.Fatal("nil host clock")
	}
	if d := time.Since(hostNow((&Context{}).Host())); d < 0 || d > time.Minute {
		t.Fatal("no clock")
	}
}

// TestShotTargetsMatchFake keeps the screenshot targets in step with the
// fake's m3 fixture IDs.
func TestShotTargetsMatchFake(t *testing.T) {
	pairs := [][2]string{
		{shotM3DirectID, fake.M3DirectID}, {shotM3GroupID, fake.M3GroupID},
		{shotM3OwnRecent, fake.M3MsgOwnRecent}, {shotM3Receipts, fake.M3MsgReceipts},
		{shotM3ReceiptsDirect, fake.M3MsgReceiptsDirect},
	}
	for _, p := range pairs {
		if p[0] != p[1] {
			t.Errorf("shot target %q != fake %q", p[0], p[1])
		}
	}
}
