package gtkui

import "fmt"

// Ext returns the per-Host extension state stored under key, creating it
// with mk on first use (mk nil: nothing is created and nil is returned), so
// milestone files can keep UI state without adding fields to Host. Keys
// are namespaced by milestone ("m3.pins", "m3.emoji"). The state belongs to
// the logged-in account: it is dropped after EventLoggedOut (the event's
// handlers still see the old values; the next call creates a fresh one).
// Main thread only; values are not synchronised. A nil Host keeps nothing
// and returns mk() each time.
func (h *Host) Ext(key string, mk func() any) any {
	if h == nil {
		if mk == nil {
			return nil
		}
		return mk()
	}
	if v, ok := h.ext[key]; ok {
		return v
	}
	if mk == nil {
		return nil
	}
	v := mk()
	if h.ext == nil {
		h.ext = map[string]any{}
	}
	h.ext[key] = v
	return v
}

// resetExt drops every extension state value (after a logout).
func (h *Host) resetExt() {
	if h != nil {
		h.ext = nil
	}
}

// hostExt is the typed form of Host.Ext: the value under key as a T,
// created with mk on first use. A key holding a value of another type is a
// programming error and panics; mk must not be nil.
func hostExt[T any](h *Host, key string, mk func() T) T {
	if mk == nil {
		panic("gtkui: hostExt with nil mk")
	}
	v := h.Ext(key, func() any { return mk() })
	if v == nil { // an interface T whose mk returned nil
		var zero T
		return zero
	}
	t, ok := v.(T)
	if !ok {
		panic(fmt.Sprintf("gtkui: extension state %q holds %T, not %T", key, v, t))
	}
	return t
}
