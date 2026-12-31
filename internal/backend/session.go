package backend

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/store/sqlstore"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// sessionEndedSentinel is returned by operations started after Logout
// began tearing down their session. It is offline (ErrNotReady) and
// non-retryable (model.ErrSessionEnded), and keeps its own sentinel
// identity for errors.Is.
type sessionEndedSentinel struct{}

func (*sessionEndedSentinel) Error() string { return "backend: not ready: session ended (logged out)" }
func (*sessionEndedSentinel) Unwrap() []error {
	return []error{ErrNotReady, model.ErrSessionEnded}
}

// errSessionEnded is returned by operations started after Logout began
// tearing down their session.
var errSessionEnded error = &sessionEndedSentinel{}

// session is one account: its data store, whatsmeow session database,
// client and calls. Logout ends it and opens a fresh one.
//
// Every public operation runs inside op, which registers it with the
// session it started on. Logout ends a session in two steps: end marks it
// closed (new operations, event handling and the connection supervisor
// refuse it) and cancels its context (operations blocked on the network
// return), then drain waits for the registered operations. Only then are
// the stores closed, the files wiped and the next session installed, so an
// operation never mixes two accounts: it either finished on the old
// session before the wipe or never started. If drain gives up on an
// operation, no next session is installed in this run (see resetSession).
type session struct {
	store     *store.Store
	container *sqlstore.Container // nil with a test client
	wa        waClient            // nil until the client exists
	voip      *voip.Manager       // nil with a test client

	ctx    context.Context    // cancelled by end (nil until attached)
	cancel context.CancelFunc //
	mu     sync.Mutex         // guards closed and ops.Add
	closed bool
	ops    sync.WaitGroup // operations in flight

	values sessionValues // milestone extension state (sessionValue); cleared by close
}

// noSession stands in before the first session is opened.
var noSession = &session{}

// cur is the current session (never nil).
func (b *Backend) cur() *session {
	if s := b.sess.Load(); s != nil {
		return s
	}
	return noSession
}

// st is the current data store (nil before New opened it).
func (b *Backend) st() *store.Store { return b.cur().store }

// client is the current WhatsApp client (nil before New created it).
func (b *Backend) client() waClient { return b.cur().wa }

// vp is the current call manager (nil with a test client).
func (b *Backend) vp() *voip.Manager { return b.cur().voip }

// isClosed reports whether end was called.
func (s *session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// end marks the session closed and cancels its operations' contexts.
func (s *session) end() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

// drainWarnAfter is how long drain waits before logging that operations
// are holding up a Logout (they were cancelled; one ignoring its context
// is a bug). drainGiveUpAfter is the hard cap: Logout then wipes the
// account without them rather than hang forever, and asks for a restart.
var (
	drainWarnAfter   = 10 * time.Second
	drainGiveUpAfter = 30 * time.Second
)

// drain waits for the operations registered before end. It reports false
// when it gave up after drainGiveUpAfter with operations still running
// (logged as an error): Logout then closes the stores under them and keeps
// this ended session current instead of opening the next one, so they
// fail on the closed stores and never reach another account.
func (s *session) drain(log waLog.Logger) bool {
	done := make(chan struct{})
	go func() {
		s.ops.Wait()
		close(done)
	}()
	warn := time.NewTimer(drainWarnAfter)
	defer warn.Stop()
	giveUp := time.NewTimer(drainGiveUpAfter)
	defer giveUp.Stop()
	for {
		select {
		case <-done:
			return true
		case <-warn.C:
			log.Warnf("logout: waiting for cancelled operations to return")
		case <-giveUp.C:
			log.Errorf("logout: operations still running after %v; logging out without them", drainGiveUpAfter)
			return false
		}
	}
}

// close releases the session's databases.
func (s *session) close() error {
	s.values.clear()
	var err error
	if s.store != nil {
		err = errors.Join(err, s.store.Close())
	}
	if s.container != nil {
		err = errors.Join(err, s.container.Close())
	}
	return err
}

// op registers a public operation with the current session. The returned
// context ends with ctx or when Logout ends the session; done must be
// called when the operation returns. Nested operations register again
// (the count allows it), so an operation may call another.
func (b *Backend) op(ctx context.Context) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return ctx, func() {}, err
	}
	if b.isClosing() {
		return ctx, func() {}, ErrClosed
	}
	s := b.cur()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ctx, func() {}, errSessionEnded
	}
	s.ops.Add(1)
	s.mu.Unlock()
	if s.ctx == nil {
		return ctx, s.ops.Done, nil
	}
	octx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	return octx, func() {
		stop()
		cancel()
		s.ops.Done()
	}, nil
}

// op0 is op for operations without a caller context.
func (b *Backend) op0() (func(), error) {
	_, done, err := b.op(context.Background())
	return done, err
}

// connected reports whether c exists and is connected.
func connected(c waClient) bool { return c != nil && c.IsConnected() }

// endedSession stands in when a Logout could not open the next session:
// it has nothing and refuses operations.
func endedSession() *session { return &session{closed: true} }
