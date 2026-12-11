package socket

import (
	"bufio"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
)

var UDSPath = os.TempDir() + "/whats4linux.sock"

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

func (s *UnixSocket) ListenAndServe() error {
	if err := os.RemoveAll(UDSPath); err != nil {
		return err
	}
	listener, err := net.Listen("unix", UDSPath)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = listener.Close()
		_ = os.Remove(UDSPath)
		return nil
	}
	s.listener = listener
	s.mu.Unlock()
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
			log.Println("accept error:", err)
			continue
		}
		s.handleConn(conn)
	}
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
