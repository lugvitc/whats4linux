package backend

import (
	"net"
	"testing"

	"github.com/lugvitc/whats4linux/shared/socket"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

func sendTrayCommand(t *testing.T, c net.Conn, cmd string) {
	t.Helper()
	if _, err := c.Write([]byte(cmd + "\n")); err != nil {
		t.Fatal(err)
	}
}

// Every change of the icon is pushed, and a helper that (re)connects can ask.
func TestTrayIcon(t *testing.T) {
	b := startTestTray(t)
	c, next := trayClient(t)
	// The helper may ask before the UI has chosen: no icon is sent then, the
	// next line is the answer to the notification query.
	sendTrayCommand(t, c, socket.CmdGetTrayIcon)
	sendTrayCommand(t, c, trayCmdGetNotifState)
	if got := next(); got != trayNotifStateOn {
		t.Fatalf("sent before an icon is chosen: %q", got)
	}
	for _, style := range []string{trayicon.Color, trayicon.White, trayicon.Black, trayicon.White} {
		b.SetTrayIcon(style)
		if got := next(); got != socket.TrayIconMessage(style) {
			t.Fatalf("SetTrayIcon(%q) sent %q", style, got)
		}
	}
	// An unchanged icon is not sent again.
	b.SetTrayIcon(trayicon.White)
	sendTrayCommand(t, c, trayCmdGetNotifState)
	if got := next(); got != trayNotifStateOn {
		t.Fatalf("unchanged icon sent: %q", got)
	}

	_ = c.Close()
	c, next = trayClient(t)
	sendTrayCommand(t, c, socket.CmdGetTrayIcon)
	if got := next(); got != socket.TrayIconMessage(trayicon.White) {
		t.Fatalf("icon after reconnecting = %q", got)
	}
}

// Without a tray (not started, or already closed) the icon is only stored.
func TestTrayIconWithoutTray(t *testing.T) {
	b, _ := newTestBackend(t)
	b.SetTrayIcon(trayicon.White)
	if !b.trayCommandHandler(socket.CmdGetTrayIcon) {
		t.Fatal("query without a tray rejected")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b.SetTrayIcon(trayicon.Black)
}
