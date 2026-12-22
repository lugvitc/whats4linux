//go:build windows

package notify

import (
	"sync"

	toast "git.sr.ht/~jackmordaunt/go-toast"
	"git.sr.ht/~jackmordaunt/go-toast/wintoast"
)

// Available reports whether this platform shows native toasts.
const Available = true

var initOnce sync.Once

// initToast registers the process-wide activation callback once: go-toast
// keeps a single one, and it must stay installed for the process lifetime.
func initToast() {
	initOnce.Do(func() {
		toast.SetActivationCallback(func(args string, data []toast.UserData) {
			text := ""
			for _, d := range data {
				if d.Key == replyInputID {
					text = d.Value
					break
				}
			}
			if a, ok := parseActivation(args, text); ok {
				dispatch(a)
			}
		})
	})
}

// Show displays o as exactly one Windows toast. The toast is silent: the app
// plays its own sounds. A PowerShell fallback can display the toast and still
// return the COM error, so the error is for the log, never for a retry.
func Show(o Options) error {
	initToast()
	if err := toast.SetAppData(toast.AppData{AppID: o.AppID, IconPath: o.IconPath}); err != nil {
		return err
	}
	return wintoast.Push(toastXML(o), wintoast.PowershellFallback)
}

// Withdraw is a no-op on Windows: go-toast cannot remove a shown toast.
func Withdraw(string) {}
