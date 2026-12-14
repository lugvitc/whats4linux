package backend

import (
	"context"
	"errors"
	"sync"
	"testing"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types/events"
)

// patchLog records the app-state patches the fake client was asked to send.
type patchLog struct {
	mu   sync.Mutex
	sent []appstate.PatchInfo
	fail error
}

func (p *patchLog) send(_ context.Context, patch appstate.PatchInfo) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	p.sent = append(p.sent, patch)
	return nil
}

func (p *patchLog) setFail(err error) {
	p.mu.Lock()
	p.fail = err
	p.mu.Unlock()
}

func (p *patchLog) all() []appstate.PatchInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]appstate.PatchInfo(nil), p.sent...)
}

// I3: offline, pin/archive/mute change locally at once and their patches
// wait; only the newest change per chat and field is kept, and everything
// queued goes out after the next Connected (before the full resync).
func TestChatChangesQueuedOfflineSentOnConnected(t *testing.T) {
	b, fk := newPairedFake(t)
	pl := &patchLog{}
	fk.sendAppState = pl.send
	fk.setConnected(false)
	ctx := context.Background()

	if err := b.ToggleChatPin(ctx, group, true); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatPin(ctx, group, false); err != nil { // replaces the queued pin
		t.Fatal(err)
	}
	if err := b.ToggleChatArchive(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatMute(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	if fk.count("SendAppState") != 0 {
		t.Fatal("sent while offline")
	}
	if c := mustChat(t, b, dm); !c.Archived || !c.Muted {
		t.Fatalf("local state not applied at once: %+v", c)
	}
	if n := b.appQ.len(); n != 3 {
		t.Fatalf("queued %d, want 3 (pin, archive, mute)", n)
	}

	var order []string
	fk.fetchAppState = func(context.Context, appstate.WAPatchName) error {
		order = append(order, "resync")
		return nil
	}
	fk.sendAppState = func(ctx context.Context, p appstate.PatchInfo) error {
		order = append(order, "send")
		return pl.send(ctx, p)
	}
	fk.setConnected(true)
	fk.emit(&events.Connected{})
	waitTasks(b)
	if got := pl.all(); len(got) != 3 {
		t.Fatalf("sent %d patches after Connected, want 3", len(got))
	}
	if b.appQ.len() != 0 {
		t.Fatal("queue not emptied")
	}
	if len(order) < 4 || order[0] != "send" || order[3] != "resync" {
		t.Fatalf("queued patches must go out before the resync: %v", order)
	}
	if c := mustChat(t, b, group); c.Pinned {
		t.Fatal("the newer unpin lost to the queued pin")
	}
}

// I3: a failed send while connected keeps the change local and queued; the
// repair resync re-applies it over the server's (older) snapshot, then the
// retry sends it.
func TestChatChangeSendFailureRequeuedAndReapplied(t *testing.T) {
	b, fk := newPairedFake(t)
	pl := &patchLog{}
	pl.setFail(errors.New("mismatching LTHash"))
	fk.sendAppState = pl.send
	fk.fetchAppState = func(context.Context, appstate.WAPatchName) error {
		// The server snapshot does not know the pin yet: it unpins locally.
		_ = b.applyChatPin(group, false, t0)
		pl.setFail(nil) // the chain is repaired
		return nil
	}
	if err := b.ToggleChatPin(context.Background(), group, true); err != nil {
		t.Fatalf("network failure surfaced as an error: %v", err)
	}
	waitTasks(b)
	if got := pl.all(); len(got) != 1 {
		t.Fatalf("retry sent %d patches", len(got))
	}
	if b.appQ.len() != 0 {
		t.Fatal("queue not emptied after the retry")
	}
	if c := mustChat(t, b, group); !c.Pinned {
		t.Fatal("resync silently undid the local pin")
	}
}

// I3: while sends keep failing, the change stays queued and local (no
// silent divergence), and Connected retries it.
func TestChatChangeStaysQueuedWhileFailing(t *testing.T) {
	b, fk := newPairedFake(t)
	pl := &patchLog{}
	pl.setFail(errors.New("server error"))
	fk.sendAppState = pl.send
	if err := b.MuteChatFor(context.Background(), dm, t0.AddDate(10, 0, 0)); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if b.appQ.len() != 1 {
		t.Fatalf("queued %d", b.appQ.len())
	}
	if c := mustChat(t, b, dm); !c.Muted {
		t.Fatal("local mute lost")
	}
	pl.setFail(nil)
	fk.emit(&events.Connected{})
	waitTasks(b)
	if b.appQ.len() != 0 || len(pl.all()) != 1 {
		t.Fatalf("not resent on Connected: queued %d sent %d", b.appQ.len(), len(pl.all()))
	}
}

// I3: a local store write that fails is returned (the UI rolls back and
// toasts) and nothing is synced.
func TestChatChangeStoreFailureSurfaced(t *testing.T) {
	b, fk := newPairedFake(t)
	breakStore(t, b)
	ctx := context.Background()
	for name, f := range map[string]func() error{
		"pin":      func() error { return b.ToggleChatPin(ctx, group, true) },
		"archive":  func() error { return b.ToggleChatArchive(ctx, dm, true) },
		"mute":     func() error { return b.ToggleChatMute(ctx, dm, true) },
		"mute for": func() error { return b.MuteChatFor(ctx, dm, t0.AddDate(10, 0, 0)) },
	} {
		if err := f(); err == nil {
			t.Errorf("%s: store failure not returned", name)
		}
	}
	if fk.count("SendAppState") != 0 || b.appQ.len() != 0 {
		t.Fatal("a change that was not stored was synced")
	}
}

// Unpaired: nothing to sync to, nothing queued.
func TestChatChangeUnpairedNotQueued(t *testing.T) {
	b, _ := newTestBackend(t)
	if err := b.ToggleChatPin(context.Background(), group, true); err != nil {
		t.Fatal(err)
	}
	if b.appQ.len() != 0 {
		t.Fatal("queued without an account")
	}
}

func TestAppStateQueueOps(t *testing.T) {
	var q appStateQueue
	q.put(queuedPatch{key: "a"})
	q.put(queuedPatch{key: "b"})
	old := q.snapshot()[0]
	q.put(queuedPatch{key: "a"}) // replaces, moves to the end
	if s := q.snapshot(); len(s) != 2 || s[0].key != "b" || s[1].key != "a" {
		t.Fatalf("queue %+v", s)
	}
	q.done(old) // superseded: the newer "a" stays
	if q.len() != 2 {
		t.Fatal("done removed a newer change")
	}
	q.done(q.snapshot()[0])
	if s := q.snapshot(); len(s) != 1 || s[0].key != "a" {
		t.Fatalf("after done %+v", s)
	}
	q.reset()
	if q.len() != 0 {
		t.Fatal("reset")
	}
}

// A queued change whose re-apply fails is logged and kept.
func TestReapplyQueuedFailureKept(t *testing.T) {
	b, _ := newPairedFake(t)
	b.appQ.put(queuedPatch{key: "x", what: "pin", reapply: func() error { return errors.New("disk") }})
	b.reapplyQueued()
	if b.appQ.len() != 1 {
		t.Fatal("dropped")
	}
	// Logout forgets the session's unsent changes.
	b.forgetSession()
	if b.appQ.len() != 0 {
		t.Fatal("unsent changes survived the session")
	}
}
