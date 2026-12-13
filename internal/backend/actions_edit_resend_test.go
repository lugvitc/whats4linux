package backend

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// editSends counts the edits of message id among the recorded sends.
func editSends(l *sendLog, id string) []string {
	var out []string
	for _, s := range l.all() {
		if p := s.msg.GetEditedMessage().GetMessage().GetProtocolMessage(); p.GetKey().GetID() == id {
			out = append(out, p.GetEditedMessage().GetConversation())
		}
	}
	return out
}

// queuedEdits is how many edits wait for a re-send.
func queuedEdits(b *Backend) int {
	r := b.editResends()
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queued)
}

// unconfirmedOffline makes an edit of m1 to "new" fail with
// ErrNotConnected while the client is disconnected: it is queued, not
// re-sent yet.
func unconfirmedOffline(t *testing.T, b *Backend, g *groupFakeWA, sends *sendLog) {
	t.Helper()
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
	drain(b)
	g.setConnected(false)
	sends.fail(whatsmeow.ErrNotConnected)
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "new"); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("err %v", err)
	}
	sends.fail(nil)
	if queuedEdits(b) != 1 {
		t.Fatalf("queued %d", queuedEdits(b))
	}
}

// An edit whose outcome is unknown is sent once more when the client is
// connected again; later connections do not send it again.
func TestEditResendOnReconnect(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	if got := editSends(sends, "m1"); len(got) != 0 {
		t.Fatalf("re-sent while offline: %q", got)
	}
	g.setConnected(true)
	b.handleEvent(&events.Connected{})
	waitFor(t, func() bool { return len(editSends(sends, "m1")) == 1 })
	if got := editSends(sends, "m1"); got[0] != "new" {
		t.Fatalf("re-sent %q", got)
	}
	b.resendEdits() // another connection: nothing left to send
	if got := editSends(sends, "m1"); len(got) != 1 || queuedEdits(b) != 0 {
		t.Fatalf("sent again: %q", got)
	}
}

// While connected (the answer timed out) the re-send goes out at once;
// a re-send that fails is not tried again.
func TestEditResendWhileConnected(t *testing.T) {
	for _, resendErr := range []error{nil, errors.New("boom")} {
		b, g, _, sends := newActionFake(t)
		seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
		drain(b)
		var mu sync.Mutex
		calls := 0
		record := g.fakeWA.send
		g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			switch {
			case n == 1:
				return whatsmeow.SendResponse{}, whatsmeow.ErrMessageTimedOut
			case resendErr != nil:
				return whatsmeow.SendResponse{}, resendErr
			}
			return record(ctx, to, msg, extra)
		}
		if _, err := b.EditMessage(context.Background(), actDM, "m1", "new"); !errors.Is(err, model.ErrUnconfirmed) {
			t.Fatalf("err %v", err)
		}
		n := func() int {
			mu.Lock()
			defer mu.Unlock()
			return calls
		}
		waitFor(t, func() bool { return n() == 2 })
		b.resendEdits()
		if n() != 2 || queuedEdits(b) != 0 {
			t.Fatalf("resend %v: calls %d queued %d", resendErr, n(), queuedEdits(b))
		}
		if got := editSends(sends, "m1"); (resendErr == nil) != (len(got) == 1) {
			t.Fatalf("resend %v: sent %q", resendErr, got)
		}
	}
}

// The re-send is dropped when the stored text is no longer ours (edited
// on another device), the message was deleted or removed, or the edit
// window passed.
func TestEditResendSkips(t *testing.T) {
	cases := map[string]func(t *testing.T, b *Backend, clk *fakeClock){
		"edited elsewhere": func(t *testing.T, b *Backend, _ *fakeClock) {
			if err := b.st().EditMessage(actDM, "m1", "phone", nil); err != nil {
				t.Fatal(err)
			}
		},
		"revoked by others": func(t *testing.T, b *Backend, _ *fakeClock) {
			if err := b.st().MarkDeleted(actDM, "m1"); err != nil {
				t.Fatal(err)
			}
		},
		"window passed": func(_ *testing.T, _ *Backend, clk *fakeClock) { clk.add(editServerWindow) },
		"edited again": func(t *testing.T, b *Backend, _ *fakeClock) {
			if _, err := b.EditMessage(context.Background(), actDM, "m1", "again"); err != nil {
				t.Fatal(err)
			}
		},
		"revoked": func(t *testing.T, b *Backend, _ *fakeClock) {
			if err := b.Revoke(context.Background(), actDM, "m1"); err != nil {
				t.Fatal(err)
			}
		},
		"deleted for me": func(t *testing.T, b *Backend, _ *fakeClock) {
			if err := b.DeleteForMe(context.Background(), actDM, []string{"m1"}); err != nil {
				t.Fatal(err)
			}
		},
		"logged out": func(_ *testing.T, b *Backend, _ *fakeClock) { b.cur().values.clear() },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			b, g, clk, sends := newActionFake(t)
			unconfirmedOffline(t, b, g, sends)
			change(t, b, clk)
			b.resendEdits()
			for _, text := range editSends(sends, "m1") {
				if text == "new" {
					t.Fatalf("re-sent: %q", editSends(sends, "m1"))
				}
			}
		})
	}
}

// A store that cannot be read drops the re-send.
func TestEditResendStoreFailure(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	breakStore(t, b)
	b.resendEdits()
	if got := editSends(sends, "m1"); len(got) != 0 {
		t.Fatalf("re-sent %q", got)
	}
}

// A new edit of the message cancels a re-send already in flight: its
// send sees a cancelled context.
func TestEditResendCancelledInFlight(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	record := g.fakeWA.send
	started := make(chan struct{})
	cancelled := make(chan error, 1)
	var once sync.Once
	g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		resend := false
		once.Do(func() { resend = true })
		if resend {
			close(started)
			<-ctx.Done()
			cancelled <- ctx.Err()
			return whatsmeow.SendResponse{}, ctx.Err()
		}
		return record(ctx, to, msg, extra)
	}
	g.setConnected(true)
	done := make(chan struct{})
	go func() {
		b.resendEdits()
		close(done)
	}()
	<-started
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "later"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ctx %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight re-send not cancelled")
	}
	<-done
	if got := editSends(sends, "m1"); len(got) != 1 || got[0] != "later" {
		t.Fatalf("sends %q", got)
	}
	if queuedEdits(b) != 0 { // cancelled: not queued again
		t.Fatalf("queued %d", queuedEdits(b))
	}
	r := b.editResends()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.running) != 0 {
		t.Fatalf("running %v", r.running)
	}
}

// After the session ended the re-send does nothing.
func TestEditResendAfterSessionEnd(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	r := b.editResends()
	e := r.queued[editKey(actDM, "m1")]
	b.cur().end()
	b.resendEdit(r, e)
	if got := editSends(sends, "m1"); len(got) != 0 {
		t.Fatalf("re-sent %q", got)
	}
}

// scriptedSends makes g's sends fail with the error script returns for the
// n-th send (1-based; nil = recorded by record) and counts them.
func scriptedSends(g *groupFakeWA, script func(n int) error) func() int {
	var mu sync.Mutex
	calls := 0
	record := g.fakeWA.send
	g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if err := script(n); err != nil {
			return whatsmeow.SendResponse{}, err
		}
		return record(ctx, to, msg, extra)
	}
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
}

// A re-send at once that fails on a link whatsmeow still reports as
// connected (a dead socket) is queued again: the next connection sends it.
// A re-send that fails after the client disconnected (any error) too.
func TestEditResendRequeuedAfterLinkFailure(t *testing.T) {
	cases := map[string]func(g *groupFakeWA) error{
		"socket closed": func(*groupFakeWA) error { return socket.ErrSocketClosed },
		"disconnected": func(g *groupFakeWA) error {
			g.setConnected(false)
			return errors.New("boom")
		},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			b, g, _, sends := newActionFake(t)
			seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
			drain(b)
			calls := scriptedSends(g, func(n int) error {
				switch n {
				case 1:
					return whatsmeow.ErrMessageTimedOut
				case 2:
					return fail(g)
				}
				return nil
			})
			if _, err := b.EditMessage(context.Background(), actDM, "m1", "new"); !errors.Is(err, model.ErrUnconfirmed) {
				t.Fatalf("err %v", err)
			}
			waitFor(t, func() bool { return calls() == 2 && queuedEdits(b) == 1 })
			g.setConnected(true)
			b.handleEvent(&events.Connected{})
			waitFor(t, func() bool { return len(editSends(sends, "m1")) == 1 })
			if got := editSends(sends, "m1"); got[0] != "new" || calls() != 3 || queuedEdits(b) != 0 {
				t.Fatalf("sent %q calls %d queued %d", got, calls(), queuedEdits(b))
			}
		})
	}
}

// The re-sends are bounded: at once, then once after the next connection;
// a third connection sends nothing.
func TestEditResendAttemptsCapped(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
	drain(b)
	calls := scriptedSends(g, func(n int) error {
		if n == 1 {
			return whatsmeow.ErrMessageTimedOut
		}
		return socket.ErrSocketClosed
	})
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "new"); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("err %v", err)
	}
	waitFor(t, func() bool { return calls() == 2 && queuedEdits(b) == 1 })
	b.resendEdits() // the next connection: the second and last re-send
	if calls() != 3 || queuedEdits(b) != 0 {
		t.Fatalf("calls %d queued %d", calls(), queuedEdits(b))
	}
	b.resendEdits()
	if calls() != 3 {
		t.Fatalf("sent past the cap: %d", calls())
	}
}

// A re-send cancelled because the session ended (Logout) is not queued
// again although its error (context.Canceled) leaves the outcome unknown.
func TestEditResendCancelledBySessionEnd(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	started := make(chan struct{})
	g.fakeWA.send = func(ctx context.Context, _ types.JID, _ *waE2E.Message, _ whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		close(started)
		<-ctx.Done()
		return whatsmeow.SendResponse{}, ctx.Err()
	}
	g.setConnected(true)
	r := b.editResends()
	done := make(chan struct{})
	go func() {
		b.resendEdits()
		close(done)
	}()
	<-started
	s := b.cur()
	go s.end()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("re-send not cancelled by the session end")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.queued) != 0 {
		t.Fatalf("queued again: %d", len(r.queued))
	}
}

// queuedText is the text of the queued re-send of m1 ("" = none).
func queuedText(b *Backend) string {
	r := b.editResends()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queued[editKey(actDM, "m1")].text
}

// A later edit cancels the queued re-send of an unconfirmed one; when the
// later edit provably never left and its text is put back to the
// unconfirmed edit's, that re-send is queued again (and sent on the next
// connection).
func TestEditResendRequeuedAfterNeverLeftEdit(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	sends.fail(errors.New("boom")) // never left
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "later"); err == nil || errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("err %v", err)
	}
	sends.fail(nil)
	if m, _ := b.st().Message(actDM, "m1"); m.Text != "new" || queuedText(b) != "new" {
		t.Fatalf("stored %q queued %q", m.Text, queuedText(b))
	}
	g.setConnected(true)
	b.handleEvent(&events.Connected{})
	waitFor(t, func() bool { return len(editSends(sends, "m1")) == 1 })
	if got := editSends(sends, "m1"); got[0] != "new" {
		t.Fatalf("re-sent %q", got)
	}
}

// A re-send in flight that a later edit cancelled is queued again too when
// that edit never left (connected: it goes out at once).
func TestEditResendInFlightRequeuedAfterNeverLeftEdit(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	record := g.fakeWA.send
	started := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1: // the first re-send: blocks until cancelled
			close(started)
			<-ctx.Done()
			return whatsmeow.SendResponse{}, ctx.Err()
		case 2: // the later edit: never left
			return whatsmeow.SendResponse{}, errors.New("boom")
		}
		return record(ctx, to, msg, extra)
	}
	g.setConnected(true)
	done := make(chan struct{})
	go func() {
		b.resendEdits()
		close(done)
	}()
	<-started
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "later"); err == nil {
		t.Fatal("later edit succeeded")
	}
	<-done
	waitFor(t, func() bool { return len(editSends(sends, "m1")) == 1 })
	if got := editSends(sends, "m1"); got[0] != "new" {
		t.Fatalf("re-sent %q", got)
	}
	b.resendEdits() // both attempts used: nothing more
	if got := editSends(sends, "m1"); len(got) != 1 || queuedEdits(b) != 0 {
		t.Fatalf("sent %q queued %d", got, queuedEdits(b))
	}
}

// The dropped re-send is not queued again when the text put back is not
// its text (edited on another device meanwhile) or its attempts are used up.
func TestEditResendNotRequeuedAfterNeverLeftEdit(t *testing.T) {
	cases := map[string]func(t *testing.T, b *Backend){
		"edited elsewhere": func(t *testing.T, b *Backend) {
			if err := b.st().EditMessage(actDM, "m1", "phone", nil); err != nil {
				t.Fatal(err)
			}
		},
		"attempts used": func(_ *testing.T, b *Backend) {
			r := b.editResends()
			r.mu.Lock()
			e := r.queued[editKey(actDM, "m1")]
			e.attempts = editResendAttempts
			r.queued[editKey(actDM, "m1")] = e
			r.mu.Unlock()
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			b, g, _, sends := newActionFake(t)
			unconfirmedOffline(t, b, g, sends)
			change(t, b)
			sends.fail(errors.New("boom"))
			if _, err := b.EditMessage(context.Background(), actDM, "m1", "later"); err == nil {
				t.Fatal("later edit succeeded")
			}
			if queuedEdits(b) != 0 {
				t.Fatalf("queued %q", queuedText(b))
			}
		})
	}
}

// A re-send in flight whose deadline passed before a later edit cancelled
// it (its ctx error stays context.DeadlineExceeded) does not overwrite the
// later edit's own queued re-send.
func TestEditResendDeadlineDoesNotClobberNewerQueued(t *testing.T) {
	old := editResendTimeout
	editResendTimeout = 20 * time.Millisecond
	t.Cleanup(func() { editResendTimeout = old })
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	record := g.fakeWA.send
	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	calls := 0
	g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1: // the re-send of "new": its deadline passes
			<-ctx.Done()
			close(started)
			<-release
			return whatsmeow.SendResponse{}, ctx.Err()
		case 2: // the later edit: outcome unknown, queued
			return whatsmeow.SendResponse{}, whatsmeow.ErrNotConnected
		}
		return record(ctx, to, msg, extra)
	}
	g.setConnected(true)
	done := make(chan struct{})
	go func() {
		b.resendEdits()
		close(done)
	}()
	<-started
	g.setConnected(false)
	if _, err := b.EditMessage(context.Background(), actDM, "m1", "later"); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("later edit %v", err)
	}
	close(release)
	<-done
	if queuedEdits(b) != 1 || queuedText(b) != "later" {
		t.Fatalf("queued %d %q", queuedEdits(b), queuedText(b))
	}
}

// requeueEditResend queues a failed re-send only while it is still the
// running one of its message and nothing newer is queued.
func TestRequeueEditResendOnlyCurrentRun(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	unconfirmedOffline(t, b, g, sends)
	r, k := b.editResends(), editKey(actDM, "m1")
	r.mu.Lock()
	e := r.queued[k]
	delete(r.queued, k)
	r.mu.Unlock()
	e.attempts = 1
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	run := &resendRun{cancel: cancel, e: e}
	set := func(running *resendRun, queued *queuedEdit) {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.running, k)
		delete(r.queued, k)
		if running != nil {
			r.running[k] = running
		}
		if queued != nil {
			r.queued[k] = *queued
		}
	}
	newer := e
	newer.text, newer.attempts = "newer", 0
	cases := []struct {
		name    string
		running *resendRun
		queued  *queuedEdit
		want    string // queued text after; "" = none
	}{
		{"current run", run, nil, e.text},
		{"cancelled run", nil, nil, ""},
		{"replaced run", &resendRun{cancel: func() {}, e: newer}, nil, ""},
		{"newer queued", run, &newer, "newer"},
	}
	for _, c := range cases {
		set(c.running, c.queued)
		b.requeueEditResend(ctx, r, k, run, e, context.DeadlineExceeded)
		r.mu.Lock()
		got, ok := r.queued[k]
		r.mu.Unlock()
		if !ok && c.want != "" || ok && got.text != c.want {
			t.Fatalf("%s: queued %v %q, want %q", c.name, ok, got.text, c.want)
		}
	}
}
