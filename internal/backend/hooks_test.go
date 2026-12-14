package backend

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/lugvitc/whats4linux/internal/model"
)

// withHooks snapshots the hook registries and restores them after the test.
func withHooks(t *testing.T) {
	t.Helper()
	hookMu.Lock()
	hooks, auths := eventHooks, revokeAuths
	hookMu.Unlock()
	t.Cleanup(func() {
		hookMu.Lock()
		defer hookMu.Unlock()
		eventHooks, revokeAuths = hooks, auths
	})
}

func TestEventHooksRunAfterBuiltin(t *testing.T) {
	withHooks(t)
	b, _ := newTestBackend(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	var (
		mu    sync.Mutex
		calls []string
	)
	record := func(name string) func(*Backend, *session, any) {
		return func(hb *Backend, s *session, evt any) {
			if hb != b || s != b.cur() {
				t.Errorf("%s: wrong backend or session", name)
			}
			stored := false
			if _, ok := evt.(*struct{ X int }); !ok {
				_, err := b.st().Message(dm, "h1")
				stored = err == nil
			}
			mu.Lock()
			calls = append(calls, fmt.Sprintf("%s:%T:%v", name, evt, stored))
			mu.Unlock()
		}
	}
	registerEventHook(record("first"))
	registerEventHook(func(*Backend, *session, any) { panic("hook boom") })
	registerEventHook(record("third"))

	b.handleEvent(msgEvent(dm, dm, "h1", false, t0, text("hi")))
	b.handleEvent(&struct{ X int }{1}) // unknown events reach hooks too
	want := "[first:*events.Message:true third:*events.Message:true first:*struct { X int }:false third:*struct { X int }:false]"
	if fmt.Sprint(calls) != want {
		t.Fatalf("calls %v\nwant  %s", calls, want)
	}
	lg.mu.Lock()
	logged := strings.Join(lg.lines, "\n")
	lg.mu.Unlock()
	if !strings.Contains(logged, "hook boom") {
		t.Fatalf("hook panic not logged: %q", logged)
	}
	// Built-in handling still published the message.
	if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
	// Events of a closed backend reach no hook.
	calls = nil
	_ = b.Close()
	b.handleEvent(msgEvent(dm, dm, "h2", false, t0, text("late")))
	if len(calls) != 0 {
		t.Fatalf("hooks ran after Close: %v", calls)
	}
}

func TestRegisterHookPanics(t *testing.T) {
	withHooks(t)
	for name, f := range map[string]func(){
		"nil hook":       func() { registerEventHook(nil) },
		"nil authorizer": func() { registerRevokeAuthorizer(nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
	hookMu.RLock()
	defer hookMu.RUnlock()
	for _, h := range eventHooks {
		if h == nil {
			t.Fatal("nil hook registered")
		}
	}
	for _, f := range revokeAuths {
		if f == nil {
			t.Fatal("nil authorizer registered")
		}
	}
}

func revokeOf(target string) *waE2E.Message {
	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey(target)}}
}

func editOf(target, body string) *waE2E.Message {
	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey(target), EditedMessage: text(body)}}
}

// H2: a fake authorizer that treats 555 as a group admin.
func TestRevokeAuthorizerAllowsAdmins(t *testing.T) {
	withHooks(t)
	b, _ := newTestBackend(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	const admin, member, author = "555@s.whatsapp.net", "666@s.whatsapp.net", "444@s.whatsapp.net"
	var asked []string
	registerRevokeAuthorizer(func(_ *Backend, chat, targetSender, revoker string) bool {
		asked = append(asked, chat+"|"+targetSender+"|"+revoker)
		return false // a second opinion that never allows
	})
	registerRevokeAuthorizer(func(_ *Backend, chat, _, revoker string) bool {
		if revoker == "boom@s.whatsapp.net" {
			panic("authorizer boom")
		}
		return chat == group && revoker == admin
	})
	for _, id := range []string{"a", "b", "c", "d"} {
		b.handleEvent(msgEvent(group, author, id, false, t0, text("msg "+id)))
	}
	drain(b)

	b.handleEvent(msgEvent(group, member, "r1", false, t0, revokeOf("a")))   // not admin: rejected
	b.handleEvent(msgEvent(group, admin, "r2", false, t0, editOf("b", "x"))) // admins cannot edit
	b.handleEvent(msgEvent(group, "boom@s.whatsapp.net", "r3", false, t0, revokeOf("c")))
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("rejected ops published %+v", evs)
	}
	for _, id := range []string{"a", "b", "c"} {
		if m := mustMsg(t, b, group, id); m.Deleted || m.Text != "msg "+id {
			t.Fatalf("%s changed: %+v", id, m)
		}
	}
	b.handleEvent(msgEvent(group, admin, "r4", false, t0, revokeOf("d"))) // admin: applied
	evs := ofType(drain(b), model.EventMessageDeleted)
	if len(evs) != 1 || evs[0].MessageIDs[0] != "d" {
		t.Fatalf("admin revoke events %+v", evs)
	}
	if m := mustMsg(t, b, group, "d"); !m.Deleted {
		t.Fatalf("admin revoke not applied: %+v", m)
	}
	// Authorizers saw canonical chat, original sender and revoker; the edit
	// never asked them.
	want := []string{group + "|" + author + "|" + member, group + "|" + author + "|boom@s.whatsapp.net", group + "|" + author + "|" + admin}
	if fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Fatalf("asked %v\nwant  %v", asked, want)
	}
	lg.mu.Lock()
	logged := strings.Join(lg.lines, "\n")
	lg.mu.Unlock()
	if !strings.Contains(logged, "authorizer boom") {
		t.Fatalf("authorizer panic not logged: %q", logged)
	}
	// Own revoke needs no authorizer.
	asked = nil
	b.handleEvent(msgEvent(group, author, "r5", false, t0, revokeOf("a")))
	if m := mustMsg(t, b, group, "a"); !m.Deleted || len(asked) != 0 {
		t.Fatalf("own revoke: %+v asked %v", m, asked)
	}
}
