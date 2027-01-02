package backend

import (
	"fmt"
	"sync"
)

// sessionValues is per-session extension state for milestone files, which
// cannot add fields to session (see sessionValue). Its zero value is ready.
type sessionValues struct {
	mu      sync.Mutex
	m       map[any]any
	cleared bool // the session's stores are closed: values are no longer kept
}

// clear drops every value (closing any that implement Close()); later
// sessionValue calls get fresh, unstored values. Called when the session's
// databases close (Logout, Close).
func (v *sessionValues) clear() {
	v.mu.Lock()
	old := v.m
	v.m, v.cleared = nil, true
	v.mu.Unlock()
	for _, val := range old {
		if c, ok := val.(interface{ Close() }); ok {
			c.Close()
		}
	}
}

// sessionValue returns the value stored under key on session s, creating
// it with init on first use, so milestone files can keep per-session
// (per-account) state without editing session.go. It is safe for
// concurrent use; init runs without the lock held (it may call
// sessionValue for other keys), so two racing first calls may both run
// init: one result is stored and returned to both, the other discarded.
// Values are dropped when the session closes (Logout, remote logout,
// Close): after that every call returns a fresh init() that is not kept.
// The placeholder session before the first one opens (noSession) is
// treated as closed: it never keeps values.
//
// key must be comparable; use an unexported key type per milestone (type
// m3RosterKey struct{}) so keys never collide. A key used with two
// different T is a programming error and panics, as do a nil s or init.
// Values shared between goroutines need their own synchronisation (store
// a pointer to a struct with a mutex).
func sessionValue[T any](s *session, key any, init func() T) T {
	if s == nil || init == nil {
		panic("backend: sessionValue with nil session or init")
	}
	if s == noSession {
		return init() // no account yet: nothing to keep state for
	}
	v := &s.values
	got, ok, cleared := v.lookup(key)
	if ok {
		return asSessionValue[T](key, got)
	}
	fresh := init()
	if cleared {
		return fresh
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.cleared {
		return fresh
	}
	if got, ok := v.m[key]; ok {
		return asSessionValue[T](key, got)
	}
	if v.m == nil {
		v.m = map[any]any{}
	}
	v.m[key] = fresh
	return fresh
}

// lookup reads key under the lock; the deferred unlock keeps the mutex
// usable if the map access panics (a non-comparable key).
func (v *sessionValues) lookup(key any) (got any, ok, cleared bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	got, ok = v.m[key]
	return got, ok, v.cleared
}

func asSessionValue[T any](key, got any) T {
	if got == nil { // an interface T whose init returned nil
		var zero T
		return zero
	}
	t, ok := got.(T)
	if !ok {
		panic(fmt.Sprintf("backend: session value %T(%v) holds %T, not %T", key, key, got, t))
	}
	return t
}
