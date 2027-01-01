package socket

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// Listen binds synchronously: a client can connect before Serve runs.
func TestListenThenConnectBeforeServe(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	s.SetCommandHandler(func(cmd string) bool { return cmd == "ping" && s.SendCommand("pong") == nil })
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("unix", UDSPath)
	if err != nil {
		t.Fatalf("connect before Serve: %v", err)
	}
	defer c.Close()
	if fi, err := os.Stat(UDSPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", fi, err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	if _, err := c.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := c.Read(buf)
	if err != nil || string(buf[:n]) != "pong\n" {
		t.Fatalf("reply %q %v", buf[:n], err)
	}
	if err := s.Listen(); err == nil {
		t.Fatal("second Listen accepted")
	}
	_ = c.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not stop")
	}
}

func TestServeWithoutListen(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	if err := s.Serve(); !errors.Is(err, ErrNotListening) {
		t.Fatalf("Serve = %v", err)
	}
	_ = s.Close()
	if err := s.Serve(); err != nil {
		t.Fatalf("Serve after Close = %v", err)
	}
}

// Listen after Close binds nothing and leaves no socket file.
func TestListenAfterClose(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	_ = s.Close()
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(UDSPath); !os.IsNotExist(err) {
		t.Fatalf("socket file left: %v", err)
	}
}

// A live socket of another instance is not stolen; a stale one is replaced.
func TestListenInUseAndStale(t *testing.T) {
	quietLog(t)
	useTestSocketPath(t)
	first, _ := NewUnixSocket()
	if err := first.Listen(); err != nil {
		t.Fatal(err)
	}
	second, _ := NewUnixSocket()
	if err := second.Listen(); !errors.Is(err, ErrInUse) {
		t.Fatalf("second Listen = %v", err)
	}
	if err := second.ListenAndServe(); !errors.Is(err, ErrInUse) {
		t.Fatalf("second ListenAndServe = %v", err)
	}
	// Closing the loser (what StartTray does) leaves the winner's file.
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(UDSPath); err != nil {
		t.Fatalf("live socket removed by the second instance: %v", err)
	}
	if c, err := net.Dial("unix", UDSPath); err != nil {
		t.Fatalf("live socket unreachable after the second Close: %v", err)
	} else {
		_ = c.Close()
	}
	// The first owner dies without cleaning up: its socket file stays but
	// nobody accepts on it.
	first.mu.Lock()
	l := first.listener.(*net.UnixListener)
	first.mu.Unlock()
	l.SetUnlinkOnClose(false)
	_ = l.Close()
	if _, err := os.Stat(UDSPath); err != nil {
		t.Fatalf("stale file missing: %v", err)
	}
	third, _ := NewUnixSocket()
	if err := third.Listen(); err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	_ = third.Close()
}

// Serve returns when its listener is closed underneath it.
func TestServeListenerClosed(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	l := s.listener
	s.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	_ = l.Close()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve spun on a closed listener")
	}
	_ = s.Close()
}
