package socket

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func useTestSocketPath(t *testing.T) {
	t.Helper()
	original := UDSPath
	UDSPath = filepath.Join(t.TempDir(), "whats4linux.sock")
	t.Cleanup(func() { UDSPath = original })
}

func TestCloseStopsListenerAndRemovesSocket(t *testing.T) {
	useTestSocketPath(t)
	s, err := NewUnixSocket()
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()

	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(UDSPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket listener did not start")
		}
		time.Sleep(time.Millisecond)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("socket listener did not stop")
	}
	if _, err := os.Stat(UDSPath); !os.IsNotExist(err) {
		t.Fatalf("socket path remains after close: %v", err)
	}
}

func TestCloseBeforeListenDoesNotLeaveSocket(t *testing.T) {
	useTestSocketPath(t)
	s, err := NewUnixSocket()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ListenAndServe(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(UDSPath); !os.IsNotExist(err) {
		t.Fatalf("socket path remains after closed server attempted to listen: %v", err)
	}
}

func waitForSocket(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(UDSPath); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("socket listener did not start")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestCommandsReachHandler checks that every command, including the window
// commands formerly handled through Wails, reaches the handler, and that
// replies are written back on the same connection.
func TestCommandsReachHandler(t *testing.T) {
	useTestSocketPath(t)
	s, err := NewUnixSocket()
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 16)
	s.SetCommandHandler(func(cmd string) (string, bool) {
		got <- cmd
		switch cmd {
		case "ping":
			return "pong", true
		case "show", "hide", "quit":
			return "", true
		}
		return "", false
	})
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	waitForSocket(t)
	t.Cleanup(func() {
		_ = s.Close()
		<-done
	})

	conn, err := net.Dial("unix", UDSPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("show\n\nhide\nunknown\nquit\nping\n")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if line != "pong\n" {
		t.Fatalf("reply %q, want pong", line)
	}
	want := []string{"show", "hide", "unknown", "quit", "ping"}
	for _, w := range want {
		select {
		case c := <-got:
			if c != w {
				t.Fatalf("handler got %q, want %q", c, w)
			}
		case <-time.After(time.Second):
			t.Fatalf("handler never got %q", w)
		}
	}
}

func TestSendCommandWithoutClient(t *testing.T) {
	s, err := NewUnixSocket()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SendCommand("x"); err == nil {
		t.Fatal("SendCommand without a client must fail")
	}
}

func TestCommandsWithoutHandler(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	waitForSocket(t)
	conn, err := net.Dial("unix", UDSPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("show\n")); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("listener did not stop")
	}
}
