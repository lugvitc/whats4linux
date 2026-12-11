package socket

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// UDSPath is the systray socket, shared by the app and the tray helper:
// $XDG_RUNTIME_DIR/whats4linux.sock (a per-user 0700 directory), else
// <user cache dir>/whats4linux/whats4linux.sock (the directory is created
// 0700 by ListenAndServe). Never the world-writable temp dir.
var UDSPath = defaultUDSPath(os.Getenv, os.UserCacheDir)

const sockName = "whats4linux.sock"

func defaultUDSPath(getenv func(string) string, cacheDir func() (string, error)) string {
	if d := getenv("XDG_RUNTIME_DIR"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, sockName)
	}
	if c, err := cacheDir(); err == nil && filepath.IsAbs(c) {
		return filepath.Join(c, "whats4linux", sockName)
	}
	// No runtime or cache dir (no $HOME): a per-user name in the temp dir.
	return filepath.Join(os.TempDir(), fmt.Sprintf("whats4linux-%d.sock", os.Getuid()))
}

// CommandHandler is invoked for every command received from the systray,
// including the window commands (show/hide/quit). It returns the reply to
// send back on the connection ("" for none) and whether the command was
// recognised.
type CommandHandler func(cmd string) (reply string, handled bool)

type UnixSocket struct {
	mu       sync.Mutex
	conn     net.Conn
	listener net.Listener
	handler  CommandHandler
	closed   bool
}

func NewUnixSocket() (*UnixSocket, error) {
	return &UnixSocket{}, nil
}

// SetCommandHandler registers a handler for app-specific commands (e.g. the
// systray notification toggle). Must be set before ListenAndServe.
func (s *UnixSocket) SetCommandHandler(handler CommandHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handler = handler
}

// ErrInUse is returned by Listen when another live process (a second app
// instance) is already serving the socket.
var ErrInUse = errors.New("socket: another instance is serving " + sockName)

// ErrNotListening is returned by Serve before a successful Listen.
var ErrNotListening = errors.New("socket: not listening")

// probeTimeout bounds the liveness probe of an existing socket file.
const probeTimeout = 500 * time.Millisecond

// Listen binds the socket. When it returns nil a client (the tray helper)
// can connect at once, before Serve runs. A stale socket file is replaced;
// one a live process still serves is left alone (ErrInUse).
func (s *UnixSocket) Listen() error {
	s.mu.Lock()
	if s.listener != nil {
		s.mu.Unlock()
		return errors.New("socket: already listening")
	}
	s.mu.Unlock()
	// The runtime dir exists already (its mode is left alone); the cache
	// fallback is created private.
	if err := os.MkdirAll(filepath.Dir(UDSPath), 0o700); err != nil {
		return err
	}
	if c, err := net.DialTimeout("unix", UDSPath, probeTimeout); err == nil {
		_ = c.Close()
		return ErrInUse
	}
	if err := os.RemoveAll(UDSPath); err != nil {
		return err
	}
	listener, err := net.Listen("unix", UDSPath)
	if err != nil {
		return err
	}
	if err := os.Chmod(UDSPath, 0o600); err != nil {
		_ = listener.Close()
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		_ = listener.Close()
		_ = os.Remove(UDSPath)
		return nil
	}
	s.listener = listener
	return nil
}

// Serve accepts tray connections on the listener bound by Listen until
// Close (then it returns nil).
func (s *UnixSocket) Serve() error {
	s.mu.Lock()
	listener, closed := s.listener, s.closed
	s.mu.Unlock()
	if listener == nil {
		if closed {
			return nil
		}
		return ErrNotListening
	}
	defer func() {
		_ = listener.Close()
		s.mu.Lock()
		if s.listener == listener {
			s.listener = nil
		}
		s.mu.Unlock()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			log.Println("accept error:", err)
			continue
		}
		s.handleConn(conn)
	}
}

// ListenAndServe is Listen followed by Serve.
func (s *UnixSocket) ListenAndServe() error {
	if err := s.Listen(); err != nil {
		return err
	}
	return s.Serve()
}

// handleConn serves a single client (the systray) over a persistent
// connection. Commands are newline-delimited; replies/pushes are written back
// on the same connection via SendCommand.
func (s *UnixSocket) handleConn(conn net.Conn) {
	s.mu.Lock()
	s.conn = conn
	handler := s.handler
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.conn == conn {
			s.conn = nil
		}
		s.mu.Unlock()
		conn.Close()
	}()

	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		msg := scanner.Text()
		if msg == "" {
			continue
		}

		if handler != nil {
			if reply, handled := handler(msg); handled {
				if reply != "" {
					if err := s.SendCommand(reply); err != nil {
						log.Println("socket reply error:", err)
					}
				}
				continue
			}
		}
		log.Println("unknown socket command:", msg)
	}
	if err := scanner.Err(); err != nil {
		log.Println("read error:", err)
	}
}

// SendCommand writes a newline-framed message to the connected client.
func (s *UnixSocket) SendCommand(cmd string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return fmt.Errorf("not connected to socket")
	}
	_, err := s.conn.Write([]byte(cmd + "\n"))
	if err != nil {
		defer s.conn.Close()
		s.conn = nil
	}
	return err
}

// Close stops the listener, closes the tray connection, and removes the socket
// file. It is safe to call more than once.
func (s *UnixSocket) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	listener := s.listener
	conn := s.conn
	s.listener = nil
	s.conn = nil
	s.mu.Unlock()

	var closeErr error
	if conn != nil {
		closeErr = conn.Close()
	}
	if listener != nil {
		if err := listener.Close(); closeErr == nil {
			closeErr = err
		}
	}
	if err := os.Remove(UDSPath); err != nil && !os.IsNotExist(err) && closeErr == nil {
		closeErr = err
	}
	return closeErr
}
