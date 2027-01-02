package socket

import "testing"

func TestTrayIconMessages(t *testing.T) {
	for _, style := range []string{"color", "white", "black"} {
		if got, ok := ParseTrayIcon(TrayIconMessage(style)); !ok || got != style {
			t.Errorf("%q came back as %q, %v", style, got, ok)
		}
	}
	for _, msg := range []string{"", "tray_icon", "tray_icon:", "TRAY_ICON:white", CmdGetTrayIcon, WindowStateMessage(true), "shutdown"} {
		if style, ok := ParseTrayIcon(msg); ok {
			t.Errorf("%q read as the icon %q", msg, style)
		}
	}
	if _, ok := ParseWindowState(TrayIconMessage("white")); ok {
		t.Error("an icon message read as a window state")
	}
}
