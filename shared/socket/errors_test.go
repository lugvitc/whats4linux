package socket

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// quietLog discards the package's log output for one test.
func quietLog(t *testing.T) {
	t.Helper()
	prev := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(prev) })
}

// listening starts ListenAndServe and waits for the socket file.
func listening(t *testing.T, s *UnixSocket) chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	deadline := time.Now().Add(time.Second)
	for {
		s.mu.Lock()
		up := s.listener != nil
		s.mu.Unlock()
		if up {
			return done
		}
		if time.Now().After(deadline) {
			t.Fatal("socket listener did not start")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestListenErrors(t *testing.T) {
	original := UDSPath
	t.Cleanup(func() { UDSPath = original })
	// A socket path longer than sun_path cannot be bound.
	UDSPath = filepath.Join(t.TempDir(), strings.Repeat("x", 120)+".sock")
	s, _ := NewUnixSocket()
	if err := s.ListenAndServe(); err == nil {
		t.Fatal("over-long socket path bound")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	// A stale socket that cannot be removed.
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(filepath.Join(dir, sockName, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, sockName), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, sockName), 0o700) })
	UDSPath = filepath.Join(dir, sockName)
	if err := s.ListenAndServe(); err == nil {
		t.Fatal("unremovable stale socket ignored")
	}
}

func TestCloseTwiceAndRemoveError(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	done := listening(t, s)
	if os.Geteuid() != 0 {
		dir := filepath.Dir(UDSPath)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		if err := s.Close(); err == nil {
			t.Fatal("socket file removal error swallowed")
		}
		_ = os.Chmod(dir, 0o700)
	} else if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// scriptedListener fails Accept with the queued errors, then net.ErrClosed.
type scriptedListener struct {
	net.Listener
	errs   []error
	before func(i int)
	n      int
}

func (l *scriptedListener) Accept() (net.Conn, error) {
	i := l.n
	l.n++
	if l.before != nil {
		l.before(i)
	}
	if i < len(l.errs) {
		return nil, l.errs[i]
	}
	return nil, net.ErrClosed
}

func (l *scriptedListener) Close() error { return nil }

// A transient Accept error is logged and retried; the loop ends once Close
// has been requested.
func TestAcceptErrorIsRetried(t *testing.T) {
	quietLog(t)
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	l := &scriptedListener{errs: []error{errors.New("transient"), errors.New("closing")}}
	l.before = func(i int) {
		if i == 1 {
			s.mu.Lock()
			s.closed = true
			s.mu.Unlock()
		}
	}
	s.listener = l
	if err := s.Serve(); err != nil {
		t.Fatal(err)
	}
	if l.n != 2 {
		t.Fatalf("accept called %d times", l.n)
	}
	s.mu.Lock()
	left := s.listener
	s.mu.Unlock()
	if left != nil {
		t.Fatal("listener not cleared on return")
	}
}

func TestClientDisconnectClearsConnection(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	got := make(chan string, 1)
	s.SetCommandHandler(func(cmd string) bool { got <- cmd; return true })
	done := listening(t, s)
	c, err := net.Dial("unix", UDSPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("show\n")); err != nil {
		t.Fatal(err)
	}
	<-got
	_ = c.Close()
	deadline := time.Now().Add(time.Second)
	for {
		s.mu.Lock()
		conn := s.conn
		s.mu.Unlock()
		if conn == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("connection kept after the client left")
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.SendCommand("x"); err == nil {
		t.Fatal("send without a client succeeded")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
}

func TestSendCommandAfterClose(t *testing.T) {
	useTestSocketPath(t)
	s, _ := NewUnixSocket()
	sent := make(chan error, 1)
	s.SetCommandHandler(func(string) bool {
		_ = s.Close()
		sent <- s.SendCommand("pong") // finds no connection
		return true
	})
	done := listening(t, s)
	c, err := net.Dial("unix", UDSPath)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err == nil {
		t.Fatal("sent after close")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if line, err := bufio.NewReader(c).ReadString('\n'); err == nil {
		t.Fatalf("%q arrived after close", line)
	}
}

func TestSendCommandWriteError(t *testing.T) {
	a, b := net.Pipe()
	_ = b.Close()
	s := &UnixSocket{conn: a}
	if err := s.SendCommand("x"); err == nil {
		t.Fatal("write to a closed peer succeeded")
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn != nil {
		t.Fatal("broken connection kept")
	}
}

// L4: only a socket is ever removed from the socket path; a regular file,
// a directory or a symlink there makes Listen fail and is left in place.
func TestRemoveStaleSocketOnlySockets(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, link, dir} {
		if err := removeStaleSocket(p); !errors.Is(err, ErrNotSocket) {
			t.Errorf("%s: %v, want ErrNotSocket", p, err)
		}
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s removed: %v", p, err)
		}
	}
	if err := removeStaleSocket(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("missing path: %v", err)
	}
	// A stale socket is removed.
	sock := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l.Close()
	if err := removeStaleSocket(sock); err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale socket kept: %v", err)
	}
	// Listen refuses a regular file at the socket path and keeps it.
	original := UDSPath
	t.Cleanup(func() { UDSPath = original })
	UDSPath = file
	s, _ := NewUnixSocket()
	if err := s.Listen(); !errors.Is(err, ErrNotSocket) {
		t.Fatalf("Listen over a file: %v", err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "keep" {
		t.Fatalf("file clobbered: %q %v", b, err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	// Lstat and Remove failures are reported.
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	sock2 := filepath.Join(locked, "s.sock")
	l2, err := net.Listen("unix", sock2)
	if err != nil {
		t.Fatal(err)
	}
	l2.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l2.Close()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if err := removeStaleSocket(sock2); err == nil || errors.Is(err, ErrNotSocket) {
		t.Fatalf("unremovable socket: %v", err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if err := removeStaleSocket(sock2); err == nil || errors.Is(err, ErrNotSocket) {
		t.Fatalf("unreadable dir: %v", err)
	}
}
