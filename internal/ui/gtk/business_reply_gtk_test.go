// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// bizReplyCall is one SendBusinessReply call.
type bizReplyCall struct {
	chat, id string
	action   int
	actionID string
}

// bizReplier blocks SendBusinessReply until the test answers.
type bizReplier struct {
	stubBackend
	mu     sync.Mutex
	calls  []bizReplyCall
	answer chan error
}

func (b *bizReplier) SendBusinessReply(_ context.Context, chat, id string, action int, actionID string) (model.Message, error) {
	b.mu.Lock()
	b.calls = append(b.calls, bizReplyCall{chat, id, action, actionID})
	b.mu.Unlock()
	return model.Message{ID: "r1"}, <-b.answer
}

func (b *bizReplier) ncalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.calls)
}

// bizAnnounced records businessReplyAnnounce calls for the test.
func bizAnnounced(t *testing.T) *[]string {
	t.Helper()
	var out []string
	prev := businessReplyAnnounce
	businessReplyAnnounce = func(_ *gtk.Label, msg string, urgent bool) {
		out = append(out, fmt.Sprintf("%s|%v", msg, urgent))
	}
	t.Cleanup(func() { businessReplyAnnounce = prev })
	return &out
}

// bizReplyRows is a context with a blocking replier and two rows (the
// second shows the same card, as a recycled duplicate would).
func bizReplyRows(t *testing.T) (*bizReplier, postQueue, *timelineRow, *timelineRow, *[]string) {
	t.Helper()
	rec := &bizReplier{answer: make(chan error)}
	q := make(postQueue, 16)
	c := testRowContext()
	c.Backend, c.Post = rec, q.post
	var toasts []string
	c.Toast = func(s string) { toasts = append(toasts, s) }
	w := bizTestRow(t, c)
	w2 := newTimelineRow(c)
	return rec, q, w, w2, &toasts
}

func TestCardReplySendsOnce(t *testing.T) {
	announced := bizAnnounced(t)
	rec, q, w, w2, _ := bizReplyRows(t)
	m := bizTestMsg("l", bizTestList)
	w.bind(msgRow(m), false)
	w2.bind(msgRow(m), false)
	p, p2 := bizTestPart(w), bizTestPart(w2)
	for _, r := range p.rows {
		if !r.btn.Sensitive() {
			t.Fatalf("%q insensitive before replying", r.label.Text())
		}
	}
	p.rows[1].btn.Emit("clicked")
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 1 })
	if want := (bizReplyCall{bizTestChat, "l", 1, "plan-annual"}); rec.calls[0] != want {
		t.Fatalf("call %+v, want %+v", rec.calls[0], want)
	}
	for _, part := range []*businessCardPart{p, p2} {
		if part.status.Text() != "Working…" || !part.status.Visible() || part.rows[0].btn.Sensitive() {
			t.Fatalf("in-flight state: %q", part.status.Text())
		}
	}
	// Clicks while sending are ignored (both rows, any button).
	p.rows[0].btn.Emit("clicked")
	p2.reply(p2.rows[2])
	time.Sleep(50 * time.Millisecond)
	if rec.ncalls() != 1 {
		t.Fatalf("%d calls while one was in flight", rec.ncalls())
	}
	rec.answer <- nil
	drainUntil(t, q, func() bool { return !businessStateOf(p.h).inflight[businessKey(bizTestChat, "l")] })
	for _, part := range []*businessCardPart{p, p2} {
		if part.status.Text() != "Sent: Annual" || part.status.HasCSSClass("error") || !part.rows[0].btn.Sensitive() {
			t.Fatalf("done state: %q", part.status.Text())
		}
	}
	if !slices.Equal(*announced, []string{"Sent: Annual|false"}) {
		t.Fatalf("announced %q", *announced)
	}
	// Another reply can follow.
	p.rows[2].btn.Emit("clicked")
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 2 })
	rec.answer <- nil
	drainUntil(t, q, func() bool { return p.status.Text() == "Sent: Talk to sales" })
}

func TestCardReplyErrorAnnounced(t *testing.T) {
	announced := bizAnnounced(t)
	rec, q, w, _, toasts := bizReplyRows(t)
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p := bizTestPart(w)
	p.rows[0].btn.Emit("clicked")
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 1 })
	rec.answer <- fmt.Errorf("x: %w", model.ErrNotAllowed)
	drainUntil(t, q, func() bool { return p.status.HasCSSClass("error") })
	if p.status.Text() != "You can't reply to this message" || !p.rows[0].btn.Sensitive() {
		t.Fatalf("error state %q", p.status.Text())
	}
	if !slices.Equal(*announced, []string{"You can't reply to this message|true"}) || len(*toasts) != 0 {
		t.Fatalf("announced %q toasts %q", *announced, *toasts)
	}
	// The row is recycled while the reply runs: the error is toasted.
	p.rows[0].btn.Emit("clicked")
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 2 })
	w.bind(msgRow(model.Message{ID: "x", ChatID: bizTestChat, Kind: model.KindText, Text: "x", At: extT0}), false)
	rec.answer <- model.ErrOffline
	drainUntil(t, q, func() bool { return len(*toasts) == 1 })
	if (*toasts)[0] != "You're offline" || len(*announced) != 1 {
		t.Fatalf("toasts %q announced %q", *toasts, *announced)
	}
	// A success of a scrolled-away card is not toasted.
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p.rows[0].btn.Emit("clicked")
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 3 })
	w.bind(msgRow(model.Message{ID: "x", ChatID: bizTestChat, Kind: model.KindText, Text: "x", At: extT0}), false)
	rec.answer <- nil
	drainUntil(t, q, func() bool { return !businessStateOf(p.h).inflight[businessKey(bizTestChat, "n")] })
	if len(*toasts) != 1 {
		t.Fatalf("success toasted: %q", *toasts)
	}
	// A result arriving after a logout (fresh state) is dropped.
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p.rows[0].btn.Emit("clicked")
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 4 })
	p.h.resetExt()
	rec.answer <- nil
	drain(q)
	if s := businessStateOf(p.h); len(s.status) != 0 || len(s.inflight) != 0 {
		t.Fatalf("stale result applied after logout: %+v", s)
	}
}

func TestCardReplyDisabledWhenLocked(t *testing.T) {
	rec, _, w, _, _ := bizReplyRows(t)
	chat := model.Chat{ID: bizTestChat, Kind: model.ChatDirect}
	w.chat = func() model.Chat { return chat }
	h := w.c.host()
	l := newSendLock(h).(*sendLock)
	l.chat = chat
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p := bizTestPart(w)
	if !p.rows[0].btn.Sensitive() {
		t.Fatal("reply insensitive before the lock")
	}
	l.apply(lockBlocked) // the listener re-renders bound cards
	if p.rows[0].btn.Sensitive() || !p.rows[1].btn.Sensitive() {
		t.Fatal("lock did not disable replies only")
	}
	p.reply(p.rows[0])
	if rec.ncalls() != 0 || businessStateOf(h).inflight[businessKey(bizTestChat, "n")] {
		t.Fatal("locked chat sent a reply")
	}
	l.apply(lockNone)
	if !p.rows[0].btn.Sensitive() {
		t.Fatal("unlock did not re-enable replies")
	}
	// Another chat's lock does not disable this card.
	l.chat = model.Chat{ID: "other@s.whatsapp.net"}
	l.apply(lockBlocked)
	if !p.rows[0].btn.Sensitive() {
		t.Fatal("another chat's lock disabled the card")
	}
}

// TestCardReplyDisabledInNonInteractiveChats pins M2: a card in a
// channel, status, broadcast list or community parent offers no reply.
func TestCardReplyDisabledInNonInteractiveChats(t *testing.T) {
	rec, _, w, _, _ := bizReplyRows(t)
	for _, chat := range []model.Chat{
		{ID: "1@newsletter", Kind: model.ChatNewsletter},
		{ID: "status@broadcast", Kind: model.ChatBroadcast},
		{ID: "1700@broadcast", Kind: model.ChatBroadcast},
		{ID: "9@g.us", Kind: model.ChatCommunity, IsParent: true},
		{ID: "8@g.us", Kind: model.ChatGroup, IsParent: true},
	} {
		w.chat = func() model.Chat { return chat }
		w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
		p := bizTestPart(w)
		if p.rows[0].btn.Sensitive() || !p.rows[1].btn.Sensitive() {
			t.Fatalf("%s: reply enabled or link disabled", chat.ID)
		}
		p.reply(p.rows[0])
		if rec.ncalls() != 0 {
			t.Fatalf("%s: replied", chat.ID)
		}
	}
	// A bot chat: the backend refuses replies there (model.BusinessReplyChat).
	w.chat = func() model.Chat { return model.Chat{ID: "1@bot", Kind: model.ChatDirect} }
	bot := bizTestMsg("b", bizTestNative)
	bot.ChatID, bot.SenderID = "1@bot", "1@bot"
	w.bind(msgRow(bot), false)
	if p := bizTestPart(w); p.rows[0].btn.Sensitive() || !p.rows[1].btn.Sensitive() {
		t.Fatal("bot chat: reply enabled or link disabled")
	} else if p.reply(p.rows[0]); rec.ncalls() != 0 {
		t.Fatal("bot chat: replied")
	}
	// Groups keep replies (plan §6).
	w.chat = func() model.Chat { return model.Chat{ID: "7@g.us", Kind: model.ChatGroup} }
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	if !bizTestPart(w).rows[0].btn.Sensitive() {
		t.Fatal("group card reply disabled")
	}
}

func TestCardReplyDisabledFromMe(t *testing.T) {
	rec, _, w, _, _ := bizReplyRows(t)
	own := bizTestMsg("o", bizTestNative)
	own.FromMe = true
	w.bind(msgRow(own), false)
	p := bizTestPart(w)
	if p.rows[0].btn.Sensitive() || !p.rows[1].btn.Sensitive() {
		t.Fatal("own card: reply enabled or link disabled")
	}
	p.reply(p.rows[0])
	if rec.ncalls() != 0 {
		t.Fatal("replied to our own card")
	}
	// A backend without BusinessReplier disables replies.
	w2 := newTimelineRow(testRowContext())
	w2.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	if bizTestPart(w2).rows[0].btn.Sensitive() {
		t.Fatal("reply enabled without a replier")
	}
	// A reply action without an ID is not replyable.
	p.Unbind()
	if p.replyEnabled(model.CardAction{Kind: model.ActionReply, Label: "x"}) {
		t.Fatal("reply without ID enabled")
	}
}

// End to end with the fake backend: the business chat's cards render,
// a reply button sends the reply (quoting the card) and the timeline
// shows it; AT-SPI sees the named buttons.
func TestCardReplyFakeEndToEnd(t *testing.T) {
	probe := newATSPIProbe(t)
	fb, err := fake.New(fake.Options{Scenario: "business", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	announced := bizAnnounced(t)
	var jumped atomic.Bool
	row := func(u *ui, id string) *businessCardPart {
		w := u.chatView.bound["m_"+id]
		if w == nil {
			return nil
		}
		return bizTestPart(w)
	}
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.BusinessChatID),
		patient(uiStep{"cards bound", func(u *ui) bool {
			p := row(u, fake.BizMsgButtons)
			return p != nil && p.bound && len(p.rows) == 2
		}}, 3),
		uiStep{"revoked and edited cards hidden", func(u *ui) bool {
			for _, id := range []string{fake.BizMsgRevoked, fake.BizMsgEdited, fake.BizMsgPlain} {
				if p := row(u, id); p != nil && p.bound {
					failf("%s shows a card", id)
				}
			}
			if p := row(u, fake.BizMsgOwn); p == nil || p.rows[0].btn.Sensitive() {
				failf("own card reply enabled")
			}
			return true
		}},
		uiStep{"jump to the card", func(u *ui) bool {
			u.c.host().JumpToMessage(fake.BusinessChatID, fake.BizMsgButtons, func(found bool) {
				if !found {
					failf("card message not found")
				}
				jumped.Store(true)
			})
			return true
		}},
		patient(uiStep{"jumped", func(*ui) bool { return jumped.Load() }}, 3),
		stepATSPI(probe, "reply button", func() []string { return []string{"exact", "Reply: Yes, please", "button"} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("focusable") || !r.has("sensitive") {
				failf("reply button over AT-SPI: %+v", r)
			}
		}),
		uiStep{"reply", func(u *ui) bool {
			row(u, fake.BizMsgButtons).rows[0].btn.Emit("clicked")
			return true
		}},
		patient(uiStep{"sent", func(u *ui) bool {
			p := row(u, fake.BizMsgButtons)
			return p != nil && p.status.Text() == "Sent: Yes, please"
		}}, 3),
		uiStep{"reply in the timeline", func(u *ui) bool {
			for _, r := range u.chatView.rows {
				if r.Msg != nil && r.Msg.FromMe && r.Msg.ReplyToID == fake.BizMsgButtons && r.Msg.Text == "Yes, please" {
					return true
				}
			}
			return false
		}},
		uiStep{"announced", func(u *ui) bool {
			if !slices.Contains(*announced, "Sent: Yes, please|false") {
				failf("announced %q", *announced)
			}
			return true
		}},
	)...)
}

// The real announcer accepts both priorities on a label (no seam).
func TestBusinessReplyAnnounceDefault(t *testing.T) {
	testUI(t)
	l := gtk.NewLabel("")
	businessReplyAnnounce(l, "Sent: Yes", false)
	businessReplyAnnounce(l, "You're offline", true)
}
