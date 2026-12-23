//go:build !windows

package notify

// New returns nil: GNotification has a backend on this platform.
func New() Toaster { return nil }
