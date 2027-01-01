package backend

import (
	"context"
	"net"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/shared/socket"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

func sendTrayCommand(t *testing.T, c net.Conn, cmd string) {
	t.Helper()
	if _, err := c.Write([]byte(cmd + "\n")); err != nil {
		t.Fatal(err)
	}
}

func saveTrayIcon(t *testing.T, b *Backend, style string) {
	t.Helper()
	base := b.localSettings()
	s := base
	s.TrayIcon = style
	if _, err := b.SaveSettingsFrom(context.Background(), base, s); err != nil {
		t.Fatal(err)
	}
}

// The tray shows the chosen icon at once, and a helper that (re)connects asks.
func TestTrayIconFollowsSetting(t *testing.T) {
	b := startTestTray(t)
	c, next := trayClient(t)
	sendTrayCommand(t, c, socket.CmdGetTrayIcon)
	if got := next(); got != socket.TrayIconMessage(trayicon.Color) {
		t.Fatalf("icon at the start = %q", got)
	}
	for _, style := range []string{trayicon.White, trayicon.Black, trayicon.Color, trayicon.White} {
		saveTrayIcon(t, b, style)
		if got := next(); got != socket.TrayIconMessage(style) {
			t.Fatalf("saving %q sent %q", style, got)
		}
	}
	// Saving something else sends no icon: the next line is the answer to
	// the notification query.
	base := b.localSettings()
	s := base
	s.FontScale = 120
	if _, err := b.SaveSettingsFrom(context.Background(), base, s); err != nil {
		t.Fatal(err)
	}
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

// However a query falls between quick changes, the last message is the saved
// icon.
func TestTrayIconLastWins(t *testing.T) {
	b := startTestTray(t)
	c, next := trayClient(t)
	sendTrayCommand(t, c, socket.CmdGetTrayIcon)
	next() // connected
	for round := range 10 {
		final := trayicon.Styles[round%len(trayicon.Styles)]
		var wg sync.WaitGroup
		wg.Go(func() { sendTrayCommand(t, c, socket.CmdGetTrayIcon) })
		for _, style := range trayicon.Styles {
			saveTrayIcon(t, b, style)
		}
		saveTrayIcon(t, b, final)
		wg.Wait()
		sendTrayCommand(t, c, trayCmdGetNotifState)
		last := ""
		for m := next(); m != trayNotifStateOn; m = next() {
			last = m
		}
		if last != socket.TrayIconMessage(final) {
			t.Fatalf("round %d: tray left at %q, saved %q", round, last, final)
		}
	}
}

// Without a tray the icon is only saved, and a bad one is not.
func TestTrayIconWithoutTray(t *testing.T) {
	withSettings(t)
	b, _ := newTestBackend(t)
	saveTrayIcon(t, b, trayicon.Black)
	if got := b.localSettings().TrayIcon; got != trayicon.Black {
		t.Fatalf("saved %q", got)
	}
	s := model.DefaultSettings()
	s.TrayIcon = "symbolic"
	if err := b.SaveSettings(context.Background(), s); err == nil {
		t.Fatal("an unknown icon was saved")
	}
	if got := b.localSettings().TrayIcon; got != trayicon.Black {
		t.Fatalf("a refused save left %q", got)
	}
}
