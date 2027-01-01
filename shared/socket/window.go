package socket

// The tray's Open/Hide menu item follows the main window. The app reports
// the window's state after every change, whatever caused it (the close
// button, the tray, a second start, a clicked notification); the helper asks
// with CmdGetWindowState when it connects.
const (
	CmdGetWindowState = "get_window_state"

	windowShown  = "window_state:shown"
	windowHidden = "window_state:hidden"
)

// WindowStateMessage tells the tray helper whether the main window is
// visible.
func WindowStateMessage(visible bool) string {
	if visible {
		return windowShown
	}
	return windowHidden
}

// ParseWindowState reads a WindowStateMessage; ok is false for any other
// message.
func ParseWindowState(msg string) (visible, ok bool) {
	return msg == windowShown, msg == windowShown || msg == windowHidden
}
