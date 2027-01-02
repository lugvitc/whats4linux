package socket

import "strings"

// The look of the tray icon is a setting of the app. The app sends it after
// every change; the helper asks with CmdGetTrayIcon when it connects.
const (
	CmdGetTrayIcon = "get_tray_icon"

	trayIconPrefix = "tray_icon:"
)

// TrayIconMessage tells the tray helper which icon to show (one of
// trayicon.Styles).
func TrayIconMessage(style string) string { return trayIconPrefix + style }

// ParseTrayIcon reads a TrayIconMessage; ok is false for any other message.
func ParseTrayIcon(msg string) (style string, ok bool) {
	style, ok = strings.CutPrefix(msg, trayIconPrefix)
	return style, ok && style != ""
}
