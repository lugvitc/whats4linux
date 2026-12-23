//go:build !windows

package notify

// Available reports whether this platform shows native toasts: elsewhere
// the GTK UI keeps using GNotification.
const Available = false

// Show does nothing outside Windows.
func Show(Options) error { return nil }

// Withdraw does nothing outside Windows.
func Withdraw(string) {}
