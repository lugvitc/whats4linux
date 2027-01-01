package backend

import (
	"bufio"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/shared/socket"
)

// trayClient connects like the tray helper and returns its reader.
func trayClient(t *testing.T) (net.Conn, func() string) {
	t.Helper()
	c, err := net.Dial("unix", socket.UDSPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	r := bufio.NewScanner(c)
	return c, func() string {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if !r.Scan() {
			t.Fatalf("no message for the tray: %v", r.Err())
		}
		return r.Text()
	}
}

func askWindowState(t *testing.T, c net.Conn) {
	t.Helper()
	if _, err := c.Write([]byte(socket.CmdGetWindowState + "\n")); err != nil {
		t.Fatal(err)
	}
}

func startTestTray(t *testing.T) *Backend {
	t.Helper()
	withSettings(t)
	orig := socket.UDSPath
	socket.UDSPath = filepath.Join(t.TempDir(), "w4l.sock")
	t.Cleanup(func() { socket.UDSPath = orig })
	b, _ := newTestBackend(t)
	b.startSystray = func([]string) error { return nil }
	if err := b.StartTray(nil); err != nil {
		t.Fatal(err)
	}
	return b
}

// The tray's Open/Hide item follows the window however it was hidden: every
// change is pushed, and a helper that (re)connects can ask.
func TestTrayWindowState(t *testing.T) {
	b := startTestTray(t)
	c, next := trayClient(t)

	// Before the window opens there is nothing to hide.
	askWindowState(t, c)
	if got := next(); got != socket.WindowStateMessage(false) {
		t.Fatalf("state before the window opens = %q", got)
	}
	for _, visible := range []bool{true, false, true} {
		b.SetWindowVisible(visible)
		if got, want := next(), socket.WindowStateMessage(visible); got != want {
			t.Fatalf("SetWindowVisible(%v) sent %q", visible, got)
		}
	}
	// An unchanged state is not sent again: the next line is the answer to
	// the notification query.
	b.SetWindowVisible(true)
	if _, err := c.Write([]byte(trayCmdGetNotifState + "\n")); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != trayNotifStateOn {
		t.Fatalf("unchanged state sent: %q", got)
	}

	// A helper that reconnects while the window is hidden.
	b.SetWindowVisible(false)
	next()
	_ = c.Close()
	c, next = trayClient(t)
	askWindowState(t, c)
	if got := next(); got != socket.WindowStateMessage(false) {
		t.Fatalf("state after reconnecting = %q", got)
	}
}

// However fast the window is shown and hidden, the last message the tray
// gets is the window's final state.
func TestTrayWindowStateLastWins(t *testing.T) {
	b := startTestTray(t)
	c, next := trayClient(t)
	askWindowState(t, c)
	next() // connected
	for round := range 20 {
		final := round%2 == 0
		var wg sync.WaitGroup
		wg.Go(func() { askWindowState(t, c) }) // a query racing the changes
		for i := range 9 {
			b.SetWindowVisible((i%2 == 0) == final)
		}
		wg.Wait()
		if b.windowVisible.Load() != final {
			t.Fatalf("round %d: stored state is not the final one", round)
		}
		// Mark the end of the round.
		if _, err := c.Write([]byte(trayCmdGetNotifState + "\n")); err != nil {
			t.Fatal(err)
		}
		last := ""
		for m := next(); m != trayNotifStateOn; m = next() {
			last = m
		}
		if last != socket.WindowStateMessage(final) {
			t.Fatalf("round %d: tray left at %q, window visible %v", round, last, final)
		}
	}
}

// Without a tray (not started, or already closed) a change is only stored.
func TestWindowVisibleWithoutTray(t *testing.T) {
	b, _ := newTestBackend(t)
	b.SetWindowVisible(true)
	if reply, ok := b.trayCommandHandler(socket.CmdGetWindowState); !ok || reply != "" {
		t.Fatalf("query without a tray = %q, %v", reply, ok)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b.SetWindowVisible(false)
}
