package gtkui

import (
	"slices"
	"testing"
)

// lockListenerIDs lists the registered send lock listeners.
func lockListenerIDs() []string {
	var ids []string
	for _, l := range extensions.lockListeners {
		ids = append(ids, l.id)
	}
	return ids
}

// TestSendLockListenersInRegistry pins L5: send lock listeners belong to
// the extension registry, so isolateExtensions starts without them and a
// test's registrations never leak into the process-wide registry.
func TestSendLockListenersInRegistry(t *testing.T) {
	if !slices.Contains(lockListenerIDs(), businessSendLockID) {
		t.Fatalf("business cards' listener not registered at init: %v", lockListenerIDs())
	}
	t.Run("isolated", func(t *testing.T) {
		isolateExtensions(t)
		if ids := lockListenerIDs(); len(ids) != 0 {
			t.Fatalf("isolated registry has listeners %v", ids)
		}
		registerSendLockListener("test.b", func(*Host) {})
		registerSendLockListener("test.a", func(*Host) {})
		if ids := lockListenerIDs(); !slices.Equal(ids, []string{"test.a", "test.b"}) {
			t.Fatalf("listeners %v, want ID order", ids)
		}
		for name, f := range map[string]func(){
			"duplicate": func() { registerSendLockListener("test.a", func(*Host) {}) },
			"nil":       func() { registerSendLockListener("test.c", nil) },
			"empty ID":  func() { registerSendLockListener(" ", func(*Host) {}) },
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
	})
	if ids := lockListenerIDs(); slices.Contains(ids, "test.a") || !slices.Contains(ids, businessSendLockID) {
		t.Fatalf("isolation leaked: %v", ids)
	}
}
