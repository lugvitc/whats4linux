// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// pollSlowDetails answers each PollDetails call when the test sends a
// poll on the channel of that call.
type pollSlowDetails struct {
	stubBackend
	mu    sync.Mutex
	calls []chan model.Poll
}

func (b *pollSlowDetails) SendPoll(context.Context, string, model.NewPoll) (model.Message, error) {
	return model.Message{}, nil
}
func (b *pollSlowDetails) SendPollVote(context.Context, string, string, []string) error { return nil }
func (b *pollSlowDetails) PollDetails(ctx context.Context, _, _ string) (model.Poll, error) {
	ch := make(chan model.Poll, 1)
	b.mu.Lock()
	b.calls = append(b.calls, ch)
	b.mu.Unlock()
	select {
	case p := <-ch:
		return p, nil
	case <-ctx.Done():
		return model.Poll{}, ctx.Err()
	}
}
func (b *pollSlowDetails) call(i int) chan model.Poll {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i < len(b.calls) {
		return b.calls[i]
	}
	return nil
}
func (b *pollSlowDetails) ncalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.calls)
}

// pollTestDrain runs queued main-loop callbacks until cond holds (5 s).
func pollTestDrain(t *testing.T, q postQueue, cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case f := <-q:
			f()
		case <-deadline:
			t.Fatal("timed out")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func pollQ(q string, votes ...model.PollVote) model.Poll {
	return model.Poll{Question: q, Options: []string{"a", "b", "c"}, SelectableCount: 1, Votes: votes}
}

func TestPollStaleDetailsDropped(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	b := &pollSlowDetails{}
	q := make(postQueue, 64)
	c := testRowContext()
	c.Backend, c.Post = b, q.post
	h := c.Host()
	v := pollOpenVotes(h, model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, "p", nil)
	pollTestWaitFor(t, func() bool { return b.ncalls() == 1 })
	// Another aux-only update while the panel's read runs: coalesced.
	refreshPoll(h, model.Event{Type: model.EventMessageUpdate, ChatID: "g@g.us", MessageIDs: []string{"p"}})
	time.Sleep(20 * time.Millisecond)
	if b.ncalls() != 1 {
		t.Fatal("second read in flight for the same poll")
	}
	// The newest state arrives with an update carrying the message.
	newest := pollQ("newest")
	refreshPoll(h, model.Event{Type: model.EventMessageUpdate, ChatID: "g@g.us", MessageIDs: []string{"p"},
		Message: &model.Message{ID: "p", ChatID: "g@g.us", Kind: model.KindPoll, Poll: &newest}})
	if v.poll == nil || v.poll.Question != "newest" {
		t.Fatal("update with the message not shown")
	}
	// The first read completes late with older data: dropped, and the
	// coalesced re-read starts.
	b.call(0) <- pollQ("old")
	pollTestDrain(t, q, func() bool { return b.ncalls() == 2 })
	if v.poll.Question != "newest" || !v.gotPoll {
		t.Fatalf("stale read applied: %q", v.poll.Question)
	}
	b.call(1) <- pollQ("reread", model.PollVote{VoterID: "x@s.whatsapp.net", Options: []string{"b"}, At: extT0})
	pollTestDrain(t, q, func() bool { return v.poll.Question == "reread" })
	time.Sleep(20 * time.Millisecond)
	if b.ncalls() != 2 {
		t.Fatal("extra read")
	}
	// After logout (fresh state) a late completion is ignored.
	pollDetailsDone(h, &pollState{}, "g@g.us", "p", 9, pollQ("late"), nil)
	if v.poll.Question != "reread" {
		t.Fatal("late completion from another account applied")
	}
}

func TestPollVotesPanelReusesRows(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	c := testRowContext()
	h := c.Host()
	vote := func(id string, opt string, min int) model.PollVote {
		return model.PollVote{VoterID: id, Options: []string{opt}, At: extT0.Add(time.Duration(min) * time.Minute)}
	}
	v := pollOpenVotes(h, model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, "p", nil)
	v.setPoll(pollQ("Q", vote("1@s.whatsapp.net", "a", 1), vote("2@s.whatsapp.net", "a", 2), vote("3@s.whatsapp.net", "b", 3)))
	secA, secB := v.secs[0], v.secs[1]
	row1, row3 := secA.voters["1@s.whatsapp.net"], secB.voters["3@s.whatsapp.net"]
	av1, av3 := row1.avatar, row3.avatar
	gen1 := av1.gen
	if first := v.list.FirstChild(); !sameWidget(first, secA.box) {
		t.Fatal("most voted option not first")
	}
	// 2 moves to b, 4 votes b: b leads; rows of 1 and 3 are kept as is.
	v.setPoll(pollQ("Q", vote("1@s.whatsapp.net", "a", 1), vote("2@s.whatsapp.net", "b", 2), vote("3@s.whatsapp.net", "b", 3), vote("4@s.whatsapp.net", "b", 4)))
	if v.secs[0] != secA || v.secs[1] != secB {
		t.Fatal("sections recreated")
	}
	if secA.voters["1@s.whatsapp.net"] != row1 || row1.avatar != av1 || av1.gen != gen1 {
		t.Fatal("row or avatar of an unchanged voter recreated")
	}
	if secB.voters["3@s.whatsapp.net"] != row3 || row3.avatar != av3 {
		t.Fatal("row of voter 3 recreated")
	}
	if _, ok := secA.voters["2@s.whatsapp.net"]; ok {
		t.Fatal("voter who left the option kept")
	}
	if len(secB.voters) != 3 || !sameWidget(v.list.FirstChild(), secB.box) {
		t.Fatal("b not first with its 3 voters")
	}
	if secA.pill.Text() != "1 vote" || secB.pill.Text() != "3 votes ★" || !secB.pill.HasCSSClass("winner") || secA.pill.HasCSSClass("winner") {
		t.Fatalf("pills %q %q", secA.pill.Text(), secB.pill.Text())
	}
	// Voter rows in vote-time order: 2, 3, 4.
	var order []*gtk.Box
	for w := secB.rows.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
		for id, r := range secB.voters {
			if sameWidget(w, r.box) {
				order = append(order, r.box)
				_ = id
			}
		}
	}
	if len(order) != 3 || !sameWidget(order[0], secB.voters["2@s.whatsapp.net"].box) || !sameWidget(order[2], secB.voters["4@s.whatsapp.net"].box) {
		t.Fatal("voter order")
	}
	if !secA.none.Visible() == (len(secA.voters) == 0) || !v.secs[2].none.Visible() {
		t.Fatal("no-votes label")
	}
	// The first update always targets the avatar, even for a voter whose
	// name is empty; a repeat with the same name does not.
	r := v.newVoterRow("")
	g0 := r.avatar.gen
	v.updateVoterRow(r, model.PollVote{}, extT0)
	if !r.shown || r.avatar.gen != g0+1 || r.name.Text() != r.shownName {
		t.Fatalf("first update: shown=%v gen %d→%d name %q", r.shown, g0, r.avatar.gen, r.name.Text())
	}
	v.updateVoterRow(r, model.PollVote{}, extT0)
	if r.avatar.gen != g0+1 {
		t.Fatal("same name re-targeted the avatar")
	}
	// A poll that disappears shows the notice once; one that comes back
	// hides it.
	v.gotPoll, v.poll = true, nil
	v.render()
	v.render()
	if v.empty == nil || secA.box.Visible() {
		t.Fatal("not-available notice")
	}
	v.setPoll(pollQ("Q"))
	if v.empty != nil || !secA.box.Visible() {
		t.Fatal("notice kept")
	}
}

func TestPollCardReviewFixes(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	var pressed []bool
	var labels []string
	prevP, prevL := pollA11yPressed, pollA11yLabel
	pollA11yPressed = func(_ gtk.Widgetter, on bool) { pressed = append(pressed, on) }
	pollA11yLabel = func(_ gtk.Widgetter, l string) { labels = append(labels, l) }
	t.Cleanup(func() { pollA11yPressed, pollA11yLabel = prevP, prevL })

	c := testRowContext()
	c.Backend = &pollTestBackend{}
	w := newTimelineRow(c)
	m := pollTestMsg("p1", 1, pollTestVote("me@s.whatsapp.net", true, "Manali"))
	w.bind(msgRow(m), true)
	p := pollTestPart(w)
	if !slices.Equal(pressed, []bool{false, true, false, false}) || labels[0] != "Goa — 0 votes" || labels[1] != "Manali — 1 vote" {
		t.Fatalf("a11y pressed %v labels %q", pressed, labels)
	}
	if gtk.BaseWidget(p.rows[0].btn).AccessibleRole() != gtk.AccessibleRoleToggleButton {
		t.Fatal("option is not a toggle button")
	}
	// A remote poll with 15 options shows 12 and "3 more options".
	many := pollTestMsg("p2", 0)
	many.Poll.Options = nil
	for i := range 15 {
		many.Poll.Options = append(many.Poll.Options, string(rune('A'+i)))
	}
	w.bind(msgRow(many), true)
	if len(p.rows) != 12 || !p.moreOpts.Visible() || p.moreOpts.Text() != "3 more options" {
		t.Fatalf("rows %d more %q", len(p.rows), p.moreOpts.Text())
	}
	// "View votes": disabled with a tooltip without votes; enabled by a
	// confirmed vote of ours before its update arrives.
	if p.viewBtn.Sensitive() || p.viewBtn.TooltipText() != "No votes yet" {
		t.Fatal("view votes without votes")
	}
	pollStateOf(c.Host()).settled[pollKey(many.ChatID, many.ID)] = pollSent{sel: []int{0}, poll: many.Poll}
	p.render()
	if !p.viewBtn.Sensitive() || p.viewBtn.TooltipText() != "" {
		t.Fatal("confirmed vote does not enable View votes")
	}
	a := MessageActionCtx{Host: c.Host(), Msg: many}
	if acts := visibleMessageActions(extensions.msgActions, a); len(acts) != 1 {
		t.Fatal("message action disagrees with the card")
	}
}

func TestPollModalReviewFixes(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	registerContactShareExtensions()
	b := newPollTestFake(t)
	var d *pollDialog
	var toasts []string
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"open", func(u *ui) bool {
			u.c.Toast = func(s string) { toasts = append(toasts, s) }
			u.c.host().ComposerFocus()
			if !pollTestFocused(u, u.c.host().ComposerView()) {
				failf("composer not focused")
			}
			d = pollOpenDialog(u.c.host(), model.Chat{ID: fake.M6GroupID})
			if gtk.BaseWidget(d.modal.card).AccessibleRole() != gtk.AccessibleRoleDialog {
				failf("card role %v", gtk.BaseWidget(d.modal.card).AccessibleRole())
			}
			// One modal at a time, whichever kind.
			if contactShareOpen(u.c.host(), model.Chat{ID: fake.M6GroupID}, nil) != nil {
				failf("second modal opened")
			}
			return true
		}},
		uiStep{"keys", func(u *ui) bool {
			m := d.modal
			// Focus in the card: keys go to it, Escape too (an input
			// method or the entry's emoji chooser takes it first).
			if !m.focusInside() || m.windowKey(gdk.KEY_a, 0) || m.windowKey(gdk.KEY_Escape, 0) || m.closed {
				failf("key not passed to the card")
			}
			// Focus nowhere: keys are swallowed, Tab enters the card.
			u.window.SetFocus(nil)
			if !m.windowKey(gdk.KEY_a, 0) || !m.windowKey(gdk.KEY_Tab, 0) || !m.focusInside() {
				failf("focus outside: tab did not enter the card")
			}
			// Sending: fields insensitive; Escape while sending, then a
			// failure, toasts instead of vanishing.
			b.mu.Lock()
			b.sendErr = context.DeadlineExceeded
			b.mu.Unlock()
			d.question.SetText("Q?")
			d.opts[0].entry.SetText("x")
			d.opts[1].entry.SetText("y")
			d.submit()
			if d.question.Sensitive() || d.opts[0].entry.Sensitive() || d.multiple.Sensitive() || d.addBtn.Sensitive() {
				failf("fields editable while sending")
			}
			pollTestEscape(m)
			if !d.closed || pollStateOf(u.c.host()).modal != nil {
				failf("escape did not close")
			}
			if !pollTestFocused(u, u.c.host().ComposerView()) {
				failf("focus not given back to the composer")
			}
			return true
		}},
		uiStep{"failure toasted", func(u *ui) bool { return len(toasts) > 0 }},
		uiStep{"toast text", func(u *ui) bool {
			if toasts[0] != "You're offline" {
				failf("toast %q", toasts[0])
			}
			// The contact dialog can open now; its failure after close
			// toasts too.
			cd := contactShareOpen(u.c.host(), model.Chat{ID: fake.M6GroupID}, nil)
			if cd == nil {
				failf("contact dialog did not open after the poll dialog closed")
				return true
			}
			cd.close()
			cd.sent(context.DeadlineExceeded)
			if toasts[len(toasts)-1] != "You're offline" {
				failf("contact toast %q", toasts)
			}
			return true
		}},
	)...)
}
