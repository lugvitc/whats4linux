package notify

import (
	"errors"
	"os"
	"syscall"
	"unsafe"

	toast "git.sr.ht/~jackmordaunt/go-toast"
	"git.sr.ht/~jackmordaunt/go-toast/wintoast"
	"github.com/go-ole/go-ole"
)

const (
	// appID is the AppUserModelID of the app's toasts; Windows shows it as
	// the app's name.
	appID = "Whats4Linux"
	// activatorID is the COM class Windows calls when a toast is activated.
	// It must be ours alone: with go-toast's default, another program using
	// go-toast could receive our replies.
	activatorID = "{A3999339-D438-4A82-B9F3-F1A9310A4702}"
)

// New returns the app's toaster.
func New() Toaster { return newToaster(openToasts) }

// winToasts is the driver on go-toast.
type winToasts struct {
	app    toast.AppData
	pushed bool
}

func openToasts(activated func(args, reply string)) driver {
	d := &winToasts{app: toast.AppData{AppID: appID, GUID: activatorID}}
	if exe, err := os.Executable(); err == nil {
		d.app.IconPath = exe // it carries the app icon
	}
	toast.SetActivationCallback(func(args string, data []toast.UserData) {
		reply := ""
		for _, u := range data {
			if u.Key == replyInputID {
				reply = u.Value
			}
		}
		activated(args, reply)
	})
	return d
}

// push shows a toast through COM only. go-toast's PowerShell fallback stays
// off: it writes the document into a script as an expandable here-string, so
// a "$(...)" in a message or a chat name would run as a command.
func (d *winToasts) push(xml string) error {
	if err := toast.SetAppData(d.app); err != nil {
		return cause(err)
	}
	err := wintoast.Push(xml)
	if err != nil && !d.pushed {
		// go-toast initializes COM in its first push and reports a thread
		// that already had it as an error; the next push works.
		err = wintoast.Push(xml)
	}
	d.pushed = true
	return cause(err)
}

// cause is the system error inside err: go-toast's own texts name registry
// values and file paths, which do not belong in the log.
func cause(err error) error {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return err
		}
		err = inner
	}
}

// The part of ToastNotificationManager go-toast does not wrap, from
// windows.ui.notifications.idl. Slots follow IInspectable's in IDL order.
var iidToastManagerStatics2 = ole.NewGUID("{7AB93C52-0E48-4750-BA9D-1A4113981847}")

type (
	toastManagerStatics2Vtbl struct {
		ole.IInspectableVtbl
		GetHistory uintptr
	}
	toastHistoryVtbl struct { // IToastNotificationHistory
		ole.IInspectableVtbl
		RemoveGroup            uintptr
		RemoveGroupWithID      uintptr
		RemoveGroupedTagWithID uintptr
		RemoveGroupedTag       uintptr
		Remove                 uintptr
		Clear                  uintptr
		ClearWithID            uintptr
	}
)

// clear removes the app's toasts from the screen and the Action Center. It
// runs after a push, which initialized COM.
func (d *winToasts) clear() error {
	statics, err := ole.RoGetActivationFactory("Windows.UI.Notifications.ToastNotificationManager", iidToastManagerStatics2)
	if err != nil {
		return err
	}
	defer statics.Release()
	var history *ole.IInspectable
	hr, _, _ := syscall.SyscallN((*toastManagerStatics2Vtbl)(unsafe.Pointer(statics.RawVTable)).GetHistory,
		uintptr(unsafe.Pointer(statics)), uintptr(unsafe.Pointer(&history)))
	if hr != ole.S_OK {
		return ole.NewError(hr)
	}
	defer history.Release()
	id, err := ole.NewHString(appID)
	if err != nil {
		return err
	}
	defer ole.DeleteHString(id)
	hr, _, _ = syscall.SyscallN((*toastHistoryVtbl)(unsafe.Pointer(history.RawVTable)).ClearWithID,
		uintptr(unsafe.Pointer(history)), uintptr(id))
	if hr != ole.S_OK {
		return ole.NewError(hr)
	}
	return nil
}
