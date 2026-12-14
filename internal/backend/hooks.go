package backend

import (
	"sync"
)

// eventHook observes every whatsmeow event of the current session after
// the built-in handling (handleSessionEvent). It runs on whatsmeow's event
// goroutine, the same one as the built-in handler, with eventMu read-held:
// it must not block (no network round trips; start background work with
// b.startBackground) and must not call Logout or Close. sess is the
// session the event belongs to (its store is b.st()); events of ended or
// replaced sessions never reach hooks. A panicking hook is recovered and
// logged; the other hooks still run.
type eventHook func(b *Backend, s *session, evt any)

// revokeAuthorizer decides whether revoker may delete for everyone a
// message of targetSender in chatJID (all canonical JIDs). It is consulted
// only when the revoker is not the message's sender; it reads local data
// only (no network) and runs on the event goroutine.
type revokeAuthorizer func(b *Backend, chatJID, targetSender, revoker string) bool

var (
	hookMu      sync.RWMutex // guards eventHooks and revokeAuths (init and tests write)
	eventHooks  []eventHook
	revokeAuths []revokeAuthorizer
)

// registerEventHook adds h, called for every event in registration order.
// Call it from init() only (a milestone's own file). It panics on nil h.
func registerEventHook(h func(b *Backend, s *session, evt any)) {
	if h == nil {
		panic("backend: nil event hook")
	}
	hookMu.Lock()
	defer hookMu.Unlock()
	eventHooks = append(eventHooks, h)
}

// registerRevokeAuthorizer adds f. A revoke by someone other than the
// message's sender is applied when any authorizer allows it; with none
// registered such revokes are rejected (today's rule). Call it from init()
// only. It panics on nil f.
func registerRevokeAuthorizer(f func(b *Backend, chatJID, targetSender, revoker string) bool) {
	if f == nil {
		panic("backend: nil revoke authorizer")
	}
	hookMu.Lock()
	defer hookMu.Unlock()
	revokeAuths = append(revokeAuths, f)
}

// runEventHooks calls every event hook with evt (see eventHook).
func (b *Backend) runEventHooks(s *session, evt any) {
	hookMu.RLock()
	hooks := eventHooks
	hookMu.RUnlock()
	for i, h := range hooks {
		b.runEventHook(i, h, s, evt)
	}
}

func (b *Backend) runEventHook(i int, h eventHook, s *session, evt any) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Errorf("event hook %d panicked on %T: %v", i, evt, r)
		}
	}()
	h(b, s, evt)
}

// revokeAllowed reports whether a registered authorizer lets revoker delete
// targetSender's message in chatJID. A panicking authorizer counts as a
// refusal.
func (b *Backend) revokeAllowed(chatJID, targetSender, revoker string) bool {
	hookMu.RLock()
	auths := revokeAuths
	hookMu.RUnlock()
	for _, f := range auths {
		if b.askAuthorizer(f, chatJID, targetSender, revoker) {
			return true
		}
	}
	return false
}

func (b *Backend) askAuthorizer(f revokeAuthorizer, chatJID, targetSender, revoker string) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Errorf("revoke authorizer panicked on %s: %v", chatJID, r)
			ok = false
		}
	}()
	return f(b, chatJID, targetSender, revoker)
}
