// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// pollTestLabels returns the visible label texts under w, in tree order.
func pollTestLabels(w gtk.Widgetter) []string {
	var out []string
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Visible() {
			return
		}
		if l, ok := w.Cast().(*gtk.Label); ok && l.Text() != "" {
			out = append(out, l.Text())
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(w))
	return out
}

func pollTestHas(w gtk.Widgetter, text string) bool {
	return slices.Contains(pollTestLabels(w), text)
}

// pollTestPart returns the poll part of row w (nil before it was made).
func pollTestPart(w *timelineRow) *pollPart {
	if w.parts == nil || w.parts.slots[SlotContent] == nil {
		return nil
	}
	p, _ := w.parts.slots[SlotContent].parts["poll"].(*pollPart)
	return p
}

var pollTestOpts = []string{"Goa", "Manali", "Jaipur", "Kerala"}

func pollTestMsg(id string, sc int, votes ...model.PollVote) model.Message {
	return model.Message{ID: id, ChatID: "grp@g.us", Kind: model.KindPoll, Text: "Where?", At: extT0,
		Poll: &model.Poll{Question: "Where?", Options: pollTestOpts, SelectableCount: sc, Votes: votes}}
}

func pollTestVote(voter string, me bool, opts ...string) model.PollVote {
	return model.PollVote{VoterID: voter, Options: opts, At: extT0, FromMe: me}
}

// pollRecorder blocks SendPollVote until the test answers.
type pollRecorder struct {
	stubBackend
	mu     sync.Mutex
	calls  [][]string
	answer chan error
}

func (b *pollRecorder) SendPoll(context.Context, string, model.NewPoll) (model.Message, error) {
	return model.Message{}, nil
}
func (b *pollRecorder) SendPollVote(_ context.Context, _, _ string, sel []string) error {
	b.mu.Lock()
	b.calls = append(b.calls, slices.Clone(sel))
	b.mu.Unlock()
	return <-b.answer
}
func (b *pollRecorder) PollDetails(context.Context, string, string) (model.Poll, error) {
	return model.Poll{}, model.ErrNotFound
}
func (b *pollRecorder) ncalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.calls)
}

func TestPollCardBind(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	c := testRowContext()
	c.Backend = &pollTestBackend{}
	w := newTimelineRow(c)

	// Single choice, 4 voters, ours on Manali.
	single := pollTestMsg("p1", 1,
		pollTestVote("a@s.whatsapp.net", false, "Goa"), pollTestVote("b@s.whatsapp.net", false, "Manali"),
		pollTestVote("c@s.whatsapp.net", false, "Goa"), pollTestVote("me@s.whatsapp.net", true, "Manali"))
	w.bind(msgRow(single), true)
	p := pollTestPart(w)
	if p == nil || !gtk.BaseWidget(p.Root()).Visible() || w.text.Visible() {
		t.Fatal("poll part not shown (or text not hidden)")
	}
	if p.question.Text() != "Where?" || p.subtitle.Text() != "Select one" {
		t.Fatalf("header %q %q", p.question.Text(), p.subtitle.Text())
	}
	if !slices.Equal(p.shown, []int{1}) || !p.rows[1].btn.HasCSSClass("selected") || p.rows[0].btn.HasCSSClass("selected") {
		t.Fatalf("selection %v", p.shown)
	}
	if !p.singleIcon.Visible() || p.multiIcon.Visible() || !p.rows[1].check.Visible() {
		t.Fatal("single-choice indicator")
	}
	if p.rows[0].count.Text() != "2" || !p.rows[0].count.Visible() || p.rows[2].count.Text() != "0" || !p.rows[2].bar.Visible() {
		t.Fatal("counts")
	}
	if got := p.rows[0].bar.Fraction(); got != 0.5 {
		t.Fatalf("fraction %v", got)
	}
	if !p.rows[0].avatars.Visible() || len(p.rows[0].avs) != 2 || p.rows[0].more.Visible() {
		t.Fatal("voter avatars")
	}
	if !p.viewBtn.Sensitive() || p.errLabel.Visible() {
		t.Fatal("view votes / error")
	}

	// Multi choice, 3 voters on one option → 2 avatars + "+1"; not us.
	multi := pollTestMsg("p2", 0,
		pollTestVote("a@s.whatsapp.net", false, "Goa", "Manali"), pollTestVote("b@s.whatsapp.net", false, "Goa"),
		pollTestVote("c@s.whatsapp.net", false, "Goa"))
	w.bind(msgRow(multi), true)
	if pollTestPart(w) != p {
		t.Fatal("part not reused")
	}
	if p.subtitle.Text() != "Select one or more" || !p.multiIcon.Visible() || p.singleIcon.Visible() || len(p.shown) != 0 {
		t.Fatal("multi header")
	}
	if p.rows[0].more.Text() != "+1" || !p.rows[0].more.Visible() || !p.viewBtn.Sensitive() { // others voted: results viewable (as the message action)
		t.Fatal("more / view votes before voting")
	}

	// Empty tracks and counts keep the layout stable before the first vote.
	w.bind(msgRow(pollTestMsg("p3", 1)), true)
	for _, r := range p.rows {
		if !r.bar.Visible() || r.bar.Fraction() != 0 || r.count.Text() != "0" || r.avatars.Visible() {
			t.Fatal("results shown without votes")
		}
	}

	// Two options only: extra rows hidden.
	two := pollTestMsg("p4", 1)
	two.Poll.Options = []string{"x", "y"}
	w.bind(msgRow(two), true)
	if gtk.BaseWidget(p.rows[2].btn).Visible() || !gtk.BaseWidget(p.rows[1].btn).Visible() {
		t.Fatal("option rows")
	}

	// nil Poll → part hidden, placeholder text shown.
	none := pollTestMsg("p5", 1)
	none.Poll = nil
	w.bind(msgRow(none), true)
	if gtk.BaseWidget(p.Root()).Visible() || !w.text.Visible() || p.bound {
		t.Fatal("nil poll still shown")
	}
}

func TestPollVoteInFlightRebind(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	rec := &pollRecorder{answer: make(chan error)}
	q := make(postQueue, 16)
	c := testRowContext()
	c.Backend, c.Post = rec, q.post
	w := newTimelineRow(c)
	w2 := newTimelineRow(c) // a second row showing the same poll

	m := pollTestMsg("p1", 1, pollTestVote("me@s.whatsapp.net", true, "Manali"))
	w.bind(msgRow(m), true)
	w2.bind(msgRow(m), true)
	p, p2 := pollTestPart(w), pollTestPart(w2)
	p.click(2) // Jaipur
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 1 })
	if !slices.Equal(rec.calls[0], []string{"Jaipur"}) {
		t.Fatalf("vote %v", rec.calls[0])
	}
	for _, part := range []*pollPart{p, p2} {
		if !slices.Equal(part.shown, []int{2}) || part.rows[0].btn.Sensitive() {
			t.Fatalf("optimistic state %v", part.shown)
		}
	}
	// A second click while sending is ignored (both rows).
	p.click(3)
	p2.click(0)
	time.Sleep(50 * time.Millisecond)
	if rec.ncalls() != 1 {
		t.Fatal("second vote sent while one was in flight")
	}
	// Another member's vote arrives: rebind with a new Poll keeps the
	// optimistic selection and shows the new tally.
	m2 := m
	m2.Poll = &model.Poll{Question: m.Poll.Question, Options: m.Poll.Options, SelectableCount: 1,
		Votes: append(slices.Clone(m.Poll.Votes), pollTestVote("x@s.whatsapp.net", false, "Goa"))}
	w.bind(msgRow(m2), true)
	if !slices.Equal(p.shown, []int{2}) || p.rows[0].count.Text() != "1" || p.rows[1].btn.Sensitive() {
		t.Fatalf("rebind lost state: %v", p.shown)
	}
	// Recycle w2 to a text row and back: still in flight.
	w2.bind(msgRow(model.Message{ID: "t", ChatID: "grp@g.us", Text: "hi"}), true)
	if p2.bound {
		t.Fatal("recycled part still bound")
	}
	w2.bind(msgRow(m2), true)
	if !slices.Equal(p2.shown, []int{2}) {
		t.Fatal("recycled row lost the vote in flight")
	}
	// Failure: back to the stored vote, error shown.
	rec.answer <- fmt.Errorf("backend: not ready: %w", model.ErrOffline)
	(<-q)()
	if !slices.Equal(p.shown, []int{1}) || !p.errLabel.Visible() || p.errLabel.Text() != "You're offline" || !p.rows[0].btn.Sensitive() {
		t.Fatalf("failure: %v %q", p.shown, p.errLabel.Text())
	}
	if !slices.Equal(p2.shown, []int{1}) || !p2.errLabel.Visible() {
		t.Fatal("second row not reverted")
	}

	// Success: the selection stays until the update changes the poll.
	p.click(2)
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 2 })
	if p.errLabel.Visible() {
		t.Fatal("error kept on a new vote")
	}
	rec.answer <- nil
	(<-q)()
	if !slices.Equal(p.shown, []int{2}) || !p.rows[0].btn.Sensitive() {
		t.Fatalf("success reverted: %v", p.shown)
	}
	// The update (our vote stored) arrives: the poll is the truth again.
	m3 := m2
	m3.Poll = &model.Poll{Question: m.Poll.Question, Options: m.Poll.Options, SelectableCount: 1,
		Votes: []model.PollVote{pollTestVote("me@s.whatsapp.net", true, "Jaipur"), pollTestVote("x@s.whatsapp.net", false, "Goa")}}
	w.bind(msgRow(m3), true)
	if !slices.Equal(p.shown, []int{2}) || p.rows[2].count.Text() != "1" {
		t.Fatalf("after update %v", p.shown)
	}
	if _, ok := pollStateOf(c.Host()).settled[pollKey("grp@g.us", "p1")]; ok {
		t.Fatal("settled state kept after the update")
	}

	// Withdraw (single choice, click the chosen option): empty vote.
	p.click(2)
	pollTestWaitFor(t, func() bool { return rec.ncalls() == 3 })
	if len(rec.calls[2]) != 0 || len(p.shown) != 0 {
		t.Fatalf("withdraw %v %v", rec.calls[2], p.shown)
	}
	rec.answer <- fmt.Errorf("x: %w", model.ErrNotFound)
	(<-q)()
	if p.errLabel.Text() != "This poll is no longer available" {
		t.Fatal(p.errLabel.Text())
	}
	// A late completion after logout (fresh state) changes nothing.
	pollVoteDone(c.Host(), "grp@g.us", "zz", nil, nil)
}

func TestPollMultiLimit(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	rec := &pollRecorder{answer: make(chan error, 1)}
	q := make(postQueue, 4)
	c := testRowContext()
	c.Backend, c.Post = rec, q.post
	w := newTimelineRow(c)
	m := pollTestMsg("p1", 2, pollTestVote("me@s.whatsapp.net", true, "Goa", "Manali"))
	w.bind(msgRow(m), true)
	p := pollTestPart(w)
	p.click(3) // limit 2 reached
	p.click(9) // out of range
	time.Sleep(30 * time.Millisecond)
	if rec.ncalls() != 0 {
		t.Fatal("vote over the limit sent")
	}
	// Without PollService the click shows an error.
	c.Backend = &stubBackend{}
	p.click(0)
	if p.errLabel.Text() != "Couldn't send your vote" {
		t.Fatal(p.errLabel.Text())
	}
}

func TestPollCardLayout(t *testing.T) {
	testUI(t)
	c := testRowContext()
	c.Backend = newPollTestFake(t)
	w := newTimelineRow(c)
	useAppCSS(t, w.root)
	m := pollTestMsg("layout", 0, pollTestVote("me@s.whatsapp.net", true, "Goa", "Manali"))
	m.FromMe = true
	m.Poll.Options = []string{"Goa", "Manali"}
	w.bind(msgRow(m), false)
	win := showInWindow(t, w.root)
	win.SetDefaultSize(580, 500)
	p := pollTestPart(w)
	pumpUntil(t, "poll allocated", func() bool { return p.viewBtn.Width() > 0 && w.row.Width() >= 500 })
	check := func() {
		t.Helper()
		if width := w.bubble.Width(); width != 336 || p.viewBtn.Width() != width {
			t.Fatalf("card width %d, results action %d", width, p.viewBtn.Width())
		}
		if w.metaParent != p.meta || w.body.Visible() {
			t.Fatal("poll timestamp outside the card")
		}
		footer, _ := w.footer.ComputeBounds(w.bubble)
		action, _ := p.viewBtn.ComputeBounds(w.bubble)
		if footer.Y()+footer.Height() > action.Y() {
			t.Fatal("poll timestamp must precede the results divider")
		}
		for _, r := range p.rows {
			label, _ := r.label.ComputeBounds(w.bubble)
			bar, _ := r.bar.ComputeBounds(w.bubble)
			if label.X() != bar.X() || bar.Height() != 8 {
				t.Fatalf("option at %v, track at %v height %v", label.X(), bar.X(), bar.Height())
			}
		}
	}
	check()
	end := time.Now().Add(-time.Minute)
	hidden := pollTestMsg("hidden", 1, pollTestVote("alice@s.whatsapp.net", false, "Goa"))
	hidden.Poll.HideVoterNames = true
	hidden.Poll.EndTime = end
	hidden.Poll.Question = "A longer question that should wrap without widening the results card"
	w.bind(msgRow(hidden), false)
	pumpFor(80 * time.Millisecond)
	check()
	if !p.hiddenLabel.Visible() || !p.endRow.Visible() || p.rows[0].btn.Sensitive() ||
		p.rows[0].avatars.Visible() || p.rows[0].count.Text() != "1" || !p.viewBtn.Sensitive() {
		t.Fatal("ended hidden poll must show totals without identities or voting controls")
	}
}

func TestPollCardRecycle(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	c := testRowContext()
	c.Backend = &pollTestBackend{}
	w := newTimelineRow(c)
	poll := pollTestMsg("p1", 1, pollTestVote("me@s.whatsapp.net", true, "Goa"))
	text := model.Message{ID: "t1", ChatID: "grp@g.us", Kind: model.KindText, Text: "hello"}
	for range 3 {
		w.bind(msgRow(poll), true)
		p := pollTestPart(w)
		if !gtk.BaseWidget(p.Root()).Visible() || w.text.Visible() || !p.bound || w.metaParent != p.meta || !w.tail.Visible() {
			t.Fatal("poll not shown")
		}
		w.bind(msgRow(text), true)
		if gtk.BaseWidget(p.Root()).Visible() || !w.text.Visible() || w.text.Text() != "hello" || p.bound ||
			w.metaParent != w.body || !w.tail.Visible() || w.row.HasCSSClass("poll-row") {
			t.Fatal("text row shows the poll")
		}
		if len(pollStateOf(c.Host()).parts) != 0 {
			t.Fatal("unbound part still registered")
		}
	}
	// A deleted poll binds nothing.
	del := poll
	del.Deleted = true
	w.bind(msgRow(del), true)
	if p := pollTestPart(w); gtk.BaseWidget(p.Root()).Visible() {
		t.Fatal("deleted poll shown")
	}
}

// pollTestFake is the m6 fake with SendPoll recorded and scripted.
type pollTestFake struct {
	*fake.Backend
	mu      sync.Mutex
	polls   []model.NewPoll
	sendErr error
}

func (b *pollTestFake) SendPoll(ctx context.Context, chatID string, p model.NewPoll) (model.Message, error) {
	b.mu.Lock()
	b.polls = append(b.polls, p)
	err := b.sendErr
	b.mu.Unlock()
	if err != nil {
		return model.Message{}, err
	}
	return b.Backend.SendPoll(ctx, chatID, p)
}

func newPollTestFake(t *testing.T) *pollTestFake {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return &pollTestFake{Backend: fb}
}

func TestPollVotesPanel(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	b := newPollTestFake(t)
	group := model.Chat{ID: fake.M6GroupID, Kind: model.ChatGroup}
	var v *pollVotesView
	ready := false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"open", func(u *ui) bool {
			v = pollOpenVotes(u.c.host(), group, fake.M6MsgPollSingle, func() { ready = true })
			return v != nil
		}},
		uiStep{"ready", func(u *ui) bool { return ready }},
		uiStep{"check", func(u *ui) bool {
			h := u.c.host()
			if h.SidePanelID() != pollVotesPanelPrefix+fake.M6MsgPollSingle {
				failf("panel %q", h.SidePanelID())
			}
			got := pollTestLabels(v.body)
			want := []string{"Where should we go in March?", "4 of 5 members voted"}
			if !slices.Equal(got[:2], want) {
				failf("head %q", got)
			}
			// Goa and Manali tie (2 votes ★ each), then the others in order.
			idx := func(s string) int { return slices.Index(got, s) }
			goa, manali, jaipur, kerala := idx("Goa \U0001F3D6️"), idx("Manali \U0001F3D4️"), idx("Jaipur \U0001F3F0"), idx("Kerala \U0001F334")
			if !(goa < manali && manali < jaipur && jaipur < kerala) || goa < 0 {
				failf("order %q", got)
			}
			if n := strings.Count(strings.Join(got, "|"), "2 votes ★"); n != 2 {
				failf("winner pills %d in %q", n, got)
			}
			if !slices.Contains(got, "You") || !slices.Contains(got, "Neha Gupta") || !slices.Contains(got, "No votes yet") {
				failf("voters %q", got)
			}
			// Live refresh: we switch our vote to Goa.
			if err := b.SendPollVote(context.Background(), fake.M6GroupID, fake.M6MsgPollSingle, []string{"Goa \U0001F3D6️"}); err != nil {
				failf("vote: %v", err)
			}
			return true
		}},
		uiStep{"refreshed", func(u *ui) bool {
			return pollTestHas(v.body, "3 votes ★") && !pollTestHas(v.body, "2 votes ★")
		}},
		uiStep{"chat switch closes", func(u *ui) bool {
			u.sidebar.Select(fake.M6CallPeerID)
			return u.c.host().SidePanelID() == "" && pollStateOf(u.c.host()).votes == nil
		}},
	)...)
}

func TestPollRefreshAuxOnly(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	b := newPollTestFake(t)
	var v *pollVotesView
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"open", func(u *ui) bool {
			v = pollOpenVotes(u.c.host(), model.Chat{ID: fake.M6GroupID, Kind: model.ChatGroup}, fake.M6MsgPollMulti, nil)
			return v != nil
		}},
		uiStep{"vote behind the UI's back", func(u *ui) bool {
			// Change the stored poll without its event, then send the
			// backend's aux-only update (no Message).
			if err := b.Backend.SendPollVote(context.Background(), fake.M6GroupID, fake.M6MsgPollMulti, []string{"Mon 9th"}); err != nil {
				failf("vote: %v", err)
			}
			return true
		}},
		uiStep{"settle", func(u *ui) bool { return pollTestHas(v.body, "1 vote") }},
		uiStep{"aux-only", func(u *ui) bool {
			u.handle(model.Event{Type: model.EventMessageUpdate, ChatID: fake.M6GroupID, MessageIDs: []string{fake.M6MsgPollMulti}})
			return true
		}},
		uiStep{"row refreshed", func(u *ui) bool {
			m, ok := u.c.host().Message(fake.M6GroupID, fake.M6MsgPollMulti)
			return ok && m.Poll != nil && len(m.Poll.Votes) == 4
		}},
	)...)
}

func TestPollDialogValidation(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	b := newPollTestFake(t)
	var d *pollDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"open", func(u *ui) bool {
			h := u.c.host()
			openPollVotes(h, model.Chat{ID: fake.M6GroupID, Kind: model.ChatGroup}, fake.M6MsgPollSingle)
			d = pollOpenDialog(h, model.Chat{ID: fake.M6GroupID})
			if d == nil {
				failf("dialog did not open")
				return true
			}
			if pollOpenDialog(h, model.Chat{ID: fake.M6GroupID}) != nil {
				failf("second dialog opened")
			}
			if d.send.Sensitive() || d.errLabel.Visible() || len(d.opts) != 2 || d.opts[0].remove.Visible() {
				failf("initial state")
			}
			if !pollTestFocused(u, d.question) {
				failf("question not focused")
			}
			d.question.SetText("Lunch?")
			d.opts[0].entry.SetText("Pizza")
			if d.send.Sensitive() {
				failf("send with one option")
			}
			d.opts[1].entry.SetText(" Pizza ")
			if d.send.Sensitive() || d.errLabel.Text() != "Options must be different" {
				failf("duplicates: %q", d.errLabel.Text())
			}
			d.opts[1].entry.SetText("Sushi")
			if !d.send.Sensitive() || d.errLabel.Visible() {
				failf("valid poll not sendable")
			}
			// Enter in the last option adds one; up to 12.
			d.opts[1].entry.Emit("activate")
			if len(d.opts) != 3 || !d.opts[0].remove.Visible() {
				failf("enter did not add: %d", len(d.opts))
			}
			for len(d.opts) < 12 {
				d.addBtn.Emit("clicked")
			}
			d.addOption(true)
			if d.count.Text() != "12 / 12" || len(d.opts) != 12 || d.addBtn.Visible() || d.opts[11].entry.PlaceholderText() != "Option 12" {
				failf("12 options: %d", len(d.opts))
			}
			for len(d.opts) > 2 {
				d.opts[0].remove.Emit("clicked")
			}
			d.removeOption(d.opts[0])
			if d.count.Text() != "2 / 12" || len(d.opts) != 2 || d.opts[0].remove.Visible() || !d.addBtn.Visible() || d.opts[0].entry.PlaceholderText() != "Option 1" {
				failf("removing: %d", len(d.opts))
			}
			// The scrim keeps focus out of the window beneath.
			if gtk.BaseWidget(u.pages).CanFocus() {
				failf("page beneath can take focus")
			}
			// Escape closes only the dialog: the window's capture handler
			// or, with the focus in the card, the scrim's bubble handler.
			if d.modal.winKeys.PropagationPhase() != gtk.PhaseCapture {
				failf("escape not in capture phase")
			}
			if !pollTestEscape(d.modal) {
				failf("escape not handled")
			}
			if !d.closed || pollStateOf(h).dialog != nil || h.SidePanelID() == "" {
				failf("escape: closed=%v panel=%q", d.closed, h.SidePanelID())
			}
			if !gtk.BaseWidget(u.pages).CanFocus() {
				failf("focus not restored")
			}
			d.modal.close() // idempotent
			return true
		}},
	)...)
}

func TestPollDialogSend(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	b := newPollTestFake(t)
	b.sendErr = fmt.Errorf("backend: not ready: %w", model.ErrOffline)
	var d *pollDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"open and send", func(u *ui) bool {
			d = pollOpenDialog(u.c.host(), model.Chat{ID: fake.M6GroupID})
			d.question.SetText("  Lunch? ")
			d.opts[0].entry.SetText("Pizza")
			d.opts[1].entry.SetText("Sushi")
			d.addOption(false) // an empty third option is dropped
			d.multiple.SetActive(true)
			d.hideNames.SetActive(true)
			d.endEnabled.SetActive(true)
			end := time.Now().Add(2 * time.Hour)
			d.endCalendar.SelectDay(glib.NewDateTimeLocal(end.Year(), int(end.Month()), end.Day(), 12, 0, 0))
			d.endHour.SetText(end.Format("03"))
			d.endMinute.SetText(end.Format("04"))
			d.endPeriod.SetText(end.Format("PM"))
			if !d.endBox.Visible() || !d.endDay.Visible() || !d.endHour.Visible() {
				failf("end time controls not visible")
			}
			d.send.Emit("clicked")
			if d.send.Sensitive() || d.send.Label() != "Sending…" {
				failf("sending state %q", d.send.Label())
			}
			d.submit() // ignored while sending
			return true
		}},
		uiStep{"error keeps it open", func(u *ui) bool { return d.errLabel.Visible() }},
		uiStep{"check error", func(u *ui) bool {
			if d.closed || d.errLabel.Text() != "You're offline" || !d.send.Sensitive() || d.send.Label() != "Send poll" {
				failf("error state %q", d.errLabel.Text())
			}
			b.mu.Lock()
			n := len(b.polls)
			got := b.polls[0]
			b.sendErr = nil
			b.mu.Unlock()
			if n != 1 || got.Question != "Lunch?" || !slices.Equal(got.Options, []string{"Pizza", "Sushi"}) || got.SelectableCount != 0 || !got.HideVoterNames || got.EndTime.IsZero() {
				failf("args %d %+v", n, got)
			}
			d.send.Emit("clicked")
			return true
		}},
		uiStep{"closes on success", func(u *ui) bool { return d.closed }},
		uiStep{"poll in the timeline", func(u *ui) bool {
			for _, m := range u.chatView.ctl.msgs {
				if m.Kind == model.KindPoll && m.Text == "Lunch?" {
					return true
				}
			}
			return false
		}},
		uiStep{"logout closes a dialog", func(u *ui) bool {
			d = pollOpenDialog(u.c.host(), model.Chat{ID: fake.M6GroupID})
			pollReset(u.c.host(), model.Event{Type: model.EventLoggedOut})
			return d.closed
		}},
	)...)
}

// The end date is typed and read back in the app's language.
func TestPollEndMonthInTheAppsLanguage(t *testing.T) {
	testUI(t)
	useTestLanguage(t, "x-polltest", map[string]string{"January": "Jänner", "March": "MARÇO"})
	d := &pollDialog{endYear: gtk.NewEntry(), endMonth: gtk.NewEntry(), endDay: gtk.NewEntry()}
	d.endYear.SetText("2027")
	d.endDay.SetText("31")
	for text, want := range map[string]int{"Jänner": 1, " jänner ": 1, "março": 3, "May": 5, "January": 0, "": 0} {
		d.endMonth.SetText(text)
		if got := d.endMonthNumber(); got != want || d.validEndDate() != (want != 0) {
			t.Errorf("%q: month %d, want %d; valid %v", text, got, want, d.validEndDate())
		}
	}
}

func TestPollEndDateValidation(t *testing.T) {
	testUI(t)
	d := &pollDialog{endYear: gtk.NewEntry(), endMonth: gtk.NewEntry(), endDay: gtk.NewEntry(), endHour: gtk.NewEntry(), endMinute: gtk.NewEntry(), endPeriod: gtk.NewEntry()}
	d.endYear.SetText("2027")
	d.endMonth.SetText("February")
	d.endDay.SetText("29")
	if d.validEndDate() {
		t.Fatal("accepted 29 February in a non-leap year")
	}
	d.endYear.SetText("2028")
	if !d.validEndDate() {
		t.Fatal("rejected leap day")
	}
	d.endHour.SetText("24")
	d.endMinute.SetText("00")
	d.endPeriod.SetText("PM")
	if !d.endTime().IsZero() {
		t.Fatal("accepted hour 24")
	}
	d.endHour.SetText("12")
	d.endPeriod.SetText("AM")
	if d.endTime().Hour() != 0 {
		t.Fatal("12 AM should be midnight")
	}
	d.endPeriod.SetText("PM")
	if d.endTime().Hour() != 12 {
		t.Fatal("12 PM should be noon")
	}
}

func TestPollAttachAndScreenshotActions(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	b := newPollTestFake(t)
	var shotErr error
	shotDone := false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"attach item", func(u *ui) bool {
			k := u.chatView.input
			if len(k.attachItems) != 1 || !gtk.BaseWidget(k.attachItems[0].button).Visible() {
				failf("attach item not shown")
				return true
			}
			k.attachItems[0].button.Emit("clicked")
			st := pollStateOf(u.c.host())
			if st.dialog == nil {
				failf("attach item did not open the dialog")
				return true
			}
			st.dialog()
			return true
		}},
		uiStep{"message action", func(u *ui) bool {
			h := u.c.host()
			m, ok := h.Message(fake.M6GroupID, fake.M6MsgPollSingle)
			if !ok {
				failf("poll not loaded")
				return true
			}
			a := MessageActionCtx{Host: h, Chat: model.Chat{ID: fake.M6GroupID, Kind: model.ChatGroup}, Msg: m}
			acts := visibleMessageActions(extensions.msgActions, a)
			if len(acts) != 1 || acts[0].ID != "poll-results" {
				failf("actions %+v", acts)
				return true
			}
			acts[0].Activate(a)
			return h.SidePanelID() == pollVotesPanelPrefix+fake.M6MsgPollSingle
		}},
		uiStep{"shot poll-dialog", func(u *ui) bool {
			pollShotDialog(u.c.host(), func(err error) { shotErr, shotDone = err, true })
			d := pollStateOf(u.c.host()).dialogOf
			if !shotDone || shotErr != nil || d == nil || len(d.opts) != 3 || !d.send.Sensitive() {
				failf("poll-dialog: %v", shotErr)
				return true
			}
			pollShotDialog(u.c.host(), func(err error) { shotErr = err }) // one at a time
			if shotErr == nil {
				failf("second dialog opened")
			}
			d.close()
			shotDone = false
			pollShotVotes(u.c.host(), func(err error) { shotErr, shotDone = err, true })
			return true
		}},
		uiStep{"shot poll-votes", func(u *ui) bool { return shotDone }},
		uiStep{"check votes", func(u *ui) bool {
			if shotErr != nil || u.c.host().SidePanelID() != pollVotesPanelPrefix+fake.M6MsgPollSingle {
				failf("poll-votes: %v", shotErr)
			}
			return true
		}},
	)...)
}

func TestPollCSSParses(t *testing.T) {
	testUI(t)
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), css)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("css errors %v warnings %v", errs, warns)
	}
	data, err := cssFS.ReadFile("css/poll.css")
	if err != nil || !strings.Contains(css, string(data)) {
		t.Fatal("poll.css not embedded")
	}
}

// pollTestWaitFor polls cond (off the main loop) for up to 5 s.
func pollTestWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// pollTestFocused reports whether the window's focus is w or inside it
// (an entry focuses its inner text widget).
func pollTestFocused(u *ui, w gtk.Widgetter) bool {
	f := u.window.Focus()
	if f == nil {
		return false
	}
	return sameWidget(f, w) || gtk.BaseWidget(f).IsAncestor(w)
}

// pollTestNamer is extBackend with polls whose voter only the backend
// can name.
type pollTestNamer struct {
	*extBackend
}

func (b pollTestNamer) SendPoll(context.Context, string, model.NewPoll) (model.Message, error) {
	return model.Message{}, nil
}
func (b pollTestNamer) SendPollVote(context.Context, string, string, []string) error { return nil }
func (b pollTestNamer) PollDetails(_ context.Context, _, id string) (model.Poll, error) {
	if id != "known" {
		return model.Poll{}, model.ErrNotFound
	}
	return model.Poll{Question: "Q?", Options: []string{"a", "b"}, SelectableCount: 1,
		Votes: []model.PollVote{{VoterID: "stranger@s.whatsapp.net", Options: []string{"b"}, At: time.Now()}}}, nil
}

func TestPollVotesPanelFallbacks(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	b := pollTestNamer{newExtBackend()}
	var v *pollVotesView
	var d *pollDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"unknown poll", func(u *ui) bool {
			v = pollOpenVotes(u.c.host(), model.Chat{ID: "alice@s.whatsapp.net"}, "gone", nil)
			return true
		}},
		uiStep{"not available", func(u *ui) bool { return pollTestHas(v.body, "This poll is no longer available") }},
		uiStep{"named by the backend", func(u *ui) bool {
			v = pollOpenVotes(u.c.host(), model.Chat{ID: "alice@s.whatsapp.net"}, "known", nil)
			return true
		}},
		uiStep{"name shown", func(u *ui) bool {
			return pollTestHas(v.body, "Stranger Danger") && pollTestHas(v.body, "1 of 2 members voted")
		}},
		uiStep{"open dialog", func(u *ui) bool {
			d = pollOpenDialog(u.c.host(), model.Chat{ID: "alice@s.whatsapp.net"})
			return d != nil
		}},
		uiStep{"scrim allocated", func(u *ui) bool { return d.modal.scrim.Width() > 0 && d.question.Width() > 0 }},
		uiStep{"dialog keys and scrim", func(u *ui) bool {
			d.question.Emit("activate")
			if !pollTestFocused(u, d.opts[0].entry) {
				failf("question enter did not move on")
			}
			d.opts[0].entry.Emit("activate")
			if len(d.opts) != 2 || !pollTestFocused(u, d.opts[1].entry) {
				failf("enter in the first option: %d options", len(d.opts))
			}
			d.optionActivated(&pollDialogOption{}) // not an option: no-op
			d.modal.pressed(1, 1)                  // the scrim corner
			if !d.closed {
				failf("scrim click did not close")
			}
			return true
		}},
		uiStep{"card click keeps it open", func(u *ui) bool {
			d = pollOpenDialog(u.c.host(), model.Chat{ID: "alice@s.whatsapp.net"})
			return true
		}},
		uiStep{"allocated", func(u *ui) bool { return d.question.Width() > 0 }},
		uiStep{"click inside", func(u *ui) bool {
			p, ok := d.question.ComputePoint(d.modal.scrim, graphene.NewPointAlloc().Init(0, 0))
			if !ok {
				failf("compute point")
				return true
			}
			d.modal.pressed(float64(p.X())+5, float64(p.Y())+5)
			if d.closed {
				failf("click on the card closed the dialog")
			}
			d.close()
			return true
		}},
	)...)
}

// pollTestEscape delivers Escape the way GTK propagates it when the
// focused widget does not take it: the window's capture handler, then
// the scrim's bubble handler.
func pollTestEscape(m *pollModal) bool {
	return m.windowKey(gdk.KEY_Escape, 0) || m.scrimKey(gdk.KEY_Escape, 0)
}
