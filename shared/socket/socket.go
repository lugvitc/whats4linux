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

// UDSPath is the systray socket the app listens on:
// $XDG_RUNTIME_DIR/whats4linux.sock (a per-user 0700 directory), else
// <user cache dir>/whats4linux/whats4linux.sock (the directory is created
// 0700 by Listen). Without either it is "" and Listen creates a fresh
// private directory in the temp dir (os.MkdirTemp, 0700, unpredictable
// name): never a fixed, guessable path in the shared temp dir.
//
// The app never takes the path from its environment: $WHATS4LINUX_SOCKET
// (EnvPath) only tells the tray helper the app spawns where to connect
// (HelperPath), so an inherited variable cannot make the app bind (or
// replace) a file somewhere else.
var UDSPath = defaultUDSPath(os.Getenv, os.UserCacheDir)

var udsPathMu sync.Mutex

// HelperPath is the socket the tray helper connects to: the app's path
// handed over in $WHATS4LINUX_SOCKET when absolute, else UDSPath.
func HelperPath() string {
	udsPathMu.Lock()
	p := UDSPath
	udsPathMu.Unlock()
	return helperPath(os.Getenv, p)
}

func helperPath(getenv func(string) string, fallback string) string {
	if p := getenv(EnvPath); filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return fallback
}

// EnvPath is the environment variable that hands the app's socket path to
// the tray helper.
const EnvPath = "WHATS4LINUX_SOCKET"

const sockName = "whats4linux.sock"

func defaultUDSPath(getenv func(string) string, cacheDir func() (string, error)) string {
	if d := getenv("XDG_RUNTIME_DIR"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, sockName)
	}
	if c, err := cacheDir(); err == nil && filepath.IsAbs(c) {
		return filepath.Join(c, "whats4linux", sockName)
	}
	return ""
}

// mkdirTemp creates the last-resort socket directory; tests replace it.
var mkdirTemp = os.MkdirTemp

// ensurePath resolves an empty UDSPath to a socket in a new private temp
// directory and returns that directory ("" when UDSPath was already set).
func ensurePath() (string, string, error) {
	udsPathMu.Lock()
	defer udsPathMu.Unlock()
	if UDSPath != "" {
		return UDSPath, "", nil
	}
	dir, err := mkdirTemp(os.TempDir(), "whats4linux-")
	if err != nil {
		return "", "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.Remove(dir)
		return "", "", err
	}
	UDSPath = filepath.Join(dir, sockName)
	return UDSPath, dir, nil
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
	bound    bool   // this socket created the file at boundPath (Close removes only that)
	boundPath string
	tempDir  string // last-resort directory Listen created (Close removes it)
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
	path, tmp, err := ensurePath()
	if err != nil {
		return err
	}
	if tmp != "" {
		s.mu.Lock()
		s.tempDir = tmp
		s.mu.Unlock()
	}
	// Ensure the socket parent directory exists and is private.
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if dir != os.TempDir() {
		if fi, err := os.Stat(dir); err == nil && fi.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(dir, 0o700)
		}
	}
	if c, err := net.DialTimeout("unix", path, probeTimeout); err == nil {
		_ = c.Close()
		return ErrInUse
	}
	if err := removeStaleSocket(path); err != nil {
		return err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		_ = listener.Close()
		_ = os.Remove(path)
		return nil
	}
	s.listener = listener
	s.bound = true
	s.boundPath = path
	return nil
}

// ErrNotSocket is returned by Listen when something other than a socket
// (a file, a directory, a symlink) sits at the socket path: it is never
// removed.
var ErrNotSocket = errors.New("socket: path exists and is not a socket")

// removeStaleSocket removes a socket file nobody serves at path; anything
// that is not a socket is left alone (ErrNotSocket). A missing path is fine.
func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %s", ErrNotSocket, path)
	}
	return os.Remove(path)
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
		go s.handleConn(conn)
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
	prev := s.conn
	s.conn = conn
	handler := s.handler
	s.mu.Unlock()
	if prev != nil && prev != conn {
		_ = prev.Close()
	}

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
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("not connected to socket")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := conn.Write([]byte(cmd + "\n"))
	_ = conn.SetWriteDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		s.mu.Lock()
		if s.conn == conn {
			s.conn = nil
		}
		s.mu.Unlock()
	}
	return err
}

// Close stops the listener, closes the tray connection, and removes the socket
// file if this socket bound it: a socket whose Listen failed (ErrInUse) never
// touches the file another instance serves. It is safe to call more than once.
func (s *UnixSocket) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	listener := s.listener
	conn := s.conn
	bound, boundPath, tempDir := s.bound, s.boundPath, s.tempDir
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
	if bound && boundPath != "" {
		if err := os.Remove(boundPath); err != nil && !os.IsNotExist(err) && closeErr == nil {
			closeErr = err
		}
	}
	if tempDir != "" {
		_ = os.Remove(tempDir) // our own last-resort directory, empty by now
		// A later Listen makes a fresh private directory instead of
		// recreating this (now listed, hence guessable) name.
		udsPathMu.Lock()
		if filepath.Dir(UDSPath) == tempDir {
			UDSPath = ""
		}
		udsPathMu.Unlock()
	}
	return closeErr
}
