package backend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/voip"
	"github.com/lugvitc/whats4linux/internal/wa"
	_ "github.com/mattn/go-sqlite3" // sqlite driver for the whatsmeow session store
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// Options configures a Backend.
type Options struct {
	ConfigDir string       // holds session.db and data.db; created 0700 if missing
	CacheDir  string       // media, avatar and thumbnail files; created 0700 if missing
	Log       waLog.Logger // nil logs to stdout at the configured level
	// Wake calls woke whenever the computer wakes from sleep, until ctx
	// ends (wake.Watch; nil = not watched): the backend then reconnects.
	Wake func(ctx context.Context, woke func())
}

// ErrNotReady is returned by operations that need a logged-in, connected
// client (or a component that failed to start). It matches
// errors.Is(err, model.ErrOffline) (errors_offline.go).
var ErrNotReady error = &offlineSentinel{msg: "backend: not ready"}

// ErrClosed is returned by operations on a closed Backend.
var ErrClosed = errors.New("backend: closed")

// contactSource is the part of whatsmeow's contact store used for names.
type contactSource interface {
	GetContact(ctx context.Context, jid types.JID) (types.ContactInfo, error)
	GetAllContacts(ctx context.Context) (map[types.JID]types.ContactInfo, error)
}

// Backend is the whatsmeow-based model.Backend. It is safe for concurrent
// use. Exported methods beyond model.Backend are the typed API the GTK UI
// wires up in later milestones.
type Backend struct {
	paths paths
	log   waLog.Logger
	pub   *publisher

	ctx    context.Context // cancelled by Close
	cancel context.CancelFunc

	privacySyncGen atomic.Uint64 // bumps per connection: older privacy-sync retries stop
	privacy        privacyWork   // privacy sync timer and phone-change worker (privacy_sync.go)

	// sess is the account's client and data; Logout swaps it whole, so
	// it is read through cur/st/client/vp and never cached across calls.
	sess       atomic.Pointer[session]
	newSession func() (*session, error) // opens the next session (tests override)
	sessGate   sync.RWMutex             // read: a background task or avatar fetch runs; write: Logout swaps the session
	lids       lidMapper                // test override of the client's LID store
	contacts   contactSource            // test override of the client's contact store
	tray       traySocket
	window     atomic.Pointer[func(model.WindowCommand)] // tray show/hide/quit handler (SetWindowHandler)

	windowVisible atomic.Bool  // the main window is shown (SetWindowVisible)
	trayIcon      atomic.Value // string: the tray icon to show (SetTrayIcon); nil before the first
	trayStateMu   sync.Mutex   // orders the states sent to the tray

	notify func(model.Event) // delivers EventNotify (publish; tests record)

	handlerID uint32
	hasClient bool

	lifecycleMu sync.Mutex // client handler registration, loginCancel, tray
	loginMu     sync.Mutex // one Login at a time
	loginCancel context.CancelFunc
	qrRunning   bool      // a QR flow is consuming its channel (lifecycleMu)
	conn        connState // connection supervisor of a paired device
	connWG      sync.WaitGroup
	sleep       func(ctx context.Context, d time.Duration) bool // reconnect backoff wait (tests override)
	eventMu     sync.RWMutex                                    // held (read) while an event is handled; Close takes it to drain
	taskMu      sync.Mutex
	tasks       sync.WaitGroup
	closing     bool
	closeOnce   sync.Once
	closeErr    error

	windowFocused  atomic.Bool
	offSync        offlineSync   // notifications held during whatsmeow's offline sync
	appQ           appStateQueue // chat changes not yet synced to the other devices
	activeMu       sync.RWMutex
	activeChat     string
	groupRepairing atomic.Bool
	appStateSync   atomic.Bool
	lidPassRunning atomic.Bool

	historyMu       sync.Mutex
	historyRequests map[string]chan struct{}

	chatMu    sync.Mutex
	lidChats  map[string]bool // chats still stored under a LID (merged once the PN is known)
	kindKnown map[string]bool // chats whose kind was written this session
	parents   map[string]bool // community parent groups

	unreadMu    sync.Mutex            // serializes unread count changes with their marks
	unreadMarks map[string]unreadMark // per chat, this session: who owns the unread count

	newTraySocket func() (traySocket, error) // test override of socket.NewUnixSocket
	startSystray  func(env []string) error   // test override of misc.StartSystray

	avatarMu       sync.Mutex
	avatarFetching map[string]bool      // queued or being fetched
	avatarRetry    map[string]bool      // failed while offline: retried after Connected
	avatarNone     map[string]bool      // checked: no avatar (until a picture change)
	avatarFailed   map[string]time.Time // last failure while online, or a channel found without a picture (backoff)
	now            func() time.Time     // clock (tests override)
	avatarQueue    chan string
	avatarOnce     sync.Once
	avatarWG       sync.WaitGroup
	fetchAvatar    func(ctx context.Context, jid string) (string, error) // test override of RefreshAvatar
}

var _ model.Backend = (*Backend)(nil)

// newBare builds a Backend without stores or client (New fills them; tests
// use it directly).
func newBare(p paths, log waLog.Logger) *Backend {
	if log == nil {
		log = waLog.Noop
	}
	b := &Backend{
		paths: p, log: log, pub: newPublisher(eventBuffer, log.Sub("Events")),
		historyRequests: map[string]chan struct{}{},
		lidChats:        map[string]bool{}, kindKnown: map[string]bool{}, parents: map[string]bool{},
		unreadMarks:    map[string]unreadMark{},
		avatarFetching: map[string]bool{}, avatarRetry: map[string]bool{}, avatarNone: map[string]bool{},
		avatarFailed: map[string]time.Time{}, now: time.Now,
		avatarQueue: make(chan string, avatarQueueSize),
		sleep:       sleepCtx,
	}
	b.notify = func(ev model.Event) { b.publish(ev) }
	b.newSession = b.openSession
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.windowFocused.Store(true)
	return b
}

// New opens the data and session databases under opts.ConfigDir and creates
// the WhatsApp client. It does not connect: call Login.
// Performs disk I/O; never call it on the GTK main thread.
func New(opts Options) (*Backend, error) {
	p, err := resolvePaths(opts)
	if err != nil {
		return nil, err
	}
	if err := p.ensureDirs(); err != nil {
		return nil, err
	}
	log := opts.Log
	if log == nil {
		log = waLog.Stdout("Backend", settings.GetLogLevel(), true)
	}
	b := newBare(p, log)
	if err := b.open(); err != nil {
		b.cancel()
		b.pub.close()
		return nil, errors.Join(err, b.closeResources())
	}
	b.watchWake(opts.Wake)
	return b, nil
}

func (b *Backend) open() error {
	sess, err := b.newSession()
	if err != nil {
		return errors.Join(err, sess.close())
	}
	b.attach(sess)
	return nil
}

// openSession opens data.db, the whatsmeow session database and the client
// with its call manager. On error the returned session holds whatever was
// opened, for the caller to close.
func (b *Backend) openSession() (*session, error) {
	sess := &session{}
	var err error
	if sess.store, err = b.openStore(); err != nil {
		return sess, err
	}
	if err = sess.store.MarkInterruptedSends(); err != nil {
		return sess, fmt.Errorf("backend: recover interrupted sends: %w", err)
	}
	db, err := sql.Open("sqlite3", sessionDSN(b.paths.session))
	if err != nil {
		return sess, fmt.Errorf("backend: open session database: %w", err)
	}
	sess.container = sqlstore.NewWithDB(db, "sqlite3", b.log.Sub("Database"))
	if err := sess.container.Upgrade(b.ctx); err != nil {
		return sess, fmt.Errorf("backend: upgrade session database: %w", err)
	}
	client, err := wa.NewClient(b.ctx, sess.container, b.log.Sub("Client"))
	if err != nil {
		return sess, fmt.Errorf("backend: create client: %w", err)
	}
	// The connection supervisor reconnects with capped exponential backoff
	// and reports each state; whatsmeow's own loop (linear, uncapped,
	// silent) would race it.
	client.EnableAutoReconnect = false
	// After pairing too (stream error 515): ManualLoginReconnect hands that
	// reconnect to the supervisor, which retries it (loginReconnect).
	client.DisableLoginAutoReconnect = true
	sess.voip = voip.Attach(client)
	b.useSavedCamera(sess.voip)
	sess.voip.SetOnChange(b.emitCall)
	sess.voip.SetOnNotice(b.emitCallNotice)
	sess.voip.SetOnMissed(b.emitMissedCall)
	sess.voip.SetOnReaction(b.emitCallReaction)
	sess.voip.SetHistory(&callHistory{s: sess.store, log: b.log, b: b})
	// Both databases are open in WAL mode now: tighten any -wal/-shm left
	// with a broader mode by an earlier run.
	if err := b.paths.securePrivateFiles(); err != nil {
		return sess, err
	}
	sess.wa = waAdapter{client}
	return sess, nil
}

// openStore opens the data store (data.db and the cache directory).
func (b *Backend) openStore() (*store.Store, error) {
	st, err := store.Open(b.paths.data, store.WithCacheDir(b.paths.cache))
	if err != nil {
		return nil, fmt.Errorf("backend: open data store: %w", err)
	}
	return st, nil
}

// attach installs sess as the current session: it primes the chat caches
// and registers the event handler on its client.
func (b *Backend) attach(sess *session) {
	if sess.ctx == nil {
		sess.ctx, sess.cancel = context.WithCancel(b.ctx)
	}
	b.sess.Store(sess)
	b.loadChatCaches()
	b.lifecycleMu.Lock()
	b.handlerID = sess.wa.AddEventHandler(func(evt any) { b.handleSessionEvent(sess, evt) })
	b.hasClient = true
	b.lifecycleMu.Unlock()
	b.loadPendingEdits()
}

// newBackendWithClient builds a Backend like New around a given client
// (tests pass a fake). Only data.db is opened: the session database and
// calls belong to the real client, so voip stays nil.
func newBackendWithClient(opts Options, c waClient) (*Backend, error) {
	p, err := resolvePaths(opts)
	if err != nil {
		return nil, err
	}
	if err := p.ensureDirs(); err != nil {
		return nil, err
	}
	b := newBare(p, opts.Log)
	b.newSession = func() (*session, error) { return b.openTestSession(c) }
	if err := b.open(); err != nil {
		b.cancel()
		b.pub.close()
		return nil, errors.Join(err, b.closeResources())
	}
	return b, nil
}

// openTestSession is a session of data.db and client c only (no session
// database, no calls).
func (b *Backend) openTestSession(c waClient) (*session, error) {
	st, err := b.openStore()
	return &session{store: st, wa: c}, err
}

// loadChatCaches primes the in-memory chat sets from the store.
func (b *Backend) loadChatCaches() {
	chats, err := b.st().ChatKeys()
	if err != nil {
		b.log.Warnf("load chats: %v", err)
		return
	}
	b.chatMu.Lock()
	defer b.chatMu.Unlock()
	for _, c := range chats {
		if j, err := types.ParseJID(c.ID); err == nil && isLID(j) {
			b.lidChats[c.ID] = true
		}
		if c.IsParent {
			b.parents[c.ID] = true
		}
	}
}

// Events returns the event stream; it is closed by Close.
func (b *Backend) Events() <-chan model.Event { return b.pub.events() }

func (b *Backend) publish(ev model.Event) { b.pub.publish(ev) }

// startBackground runs task on its own goroutine unless the backend is
// closing; Close waits for every started task.
func (b *Backend) startBackground(task func()) bool { return b.startBackgroundElse(task, nil) }

// startBackgroundElse is startBackground where skipped (when set) runs
// instead of task when the session ended before the task could run (it
// does not run when false is returned: the caller handles that).
func (b *Backend) startBackgroundElse(task, skipped func()) bool {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	if b.closing {
		return false
	}
	sess := b.sess.Load()
	b.tasks.Add(1)
	go func() {
		defer b.tasks.Done()
		b.sessGate.RLock()
		defer b.sessGate.RUnlock()
		if b.sess.Load() != sess {
			if skipped != nil {
				skipped()
			}
			return // the session ended (Logout) before the task ran
		}
		task()
	}()
	return true
}

func (b *Backend) isClosing() bool {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	return b.closing
}

// Close disconnects, waits for event handling and background work, closes
// the databases and the tray socket, then closes the Events channel. It is
// idempotent. Blocks until background work ends; never call it on the GTK
// main thread.
func (b *Backend) Close() error {
	b.closeOnce.Do(func() {
		b.taskMu.Lock()
		b.closing = true
		b.taskMu.Unlock()

		b.lifecycleMu.Lock()
		loginCancel := b.loginCancel
		b.lifecycleMu.Unlock()
		if v := b.vp(); v != nil {
			_ = leaveCall(v)
		}
		if loginCancel != nil {
			loginCancel()
		}
		b.cancel() // also stops the connection supervisor
		b.stopPrivacySync()
		if c := b.client(); c != nil {
			c.Disconnect()
		}
		// A Login or Logout racing with Close may still be inside Connect or
		// swapping the session: wait for it, then detach whatever session is
		// current.
		b.loginMu.Lock()
		b.loginMu.Unlock() //nolint:staticcheck // barrier
		b.connWG.Wait()
		b.lifecycleMu.Lock()
		client := b.client()
		if b.hasClient {
			client.RemoveEventHandler(b.handlerID)
			b.hasClient = false
		}
		b.lifecycleMu.Unlock()
		if client != nil {
			client.Disconnect()
		}
		// Drain an event that entered before RemoveEventHandler and every
		// background task before closing the stores they use.
		b.eventMu.Lock()
		b.eventMu.Unlock() //nolint:staticcheck // barrier
		b.tasks.Wait()
		b.avatarWG.Wait()
		b.closeErr = b.closeResources()
		b.pub.close()
	})
	return b.closeErr
}

func (b *Backend) closeResources() error {
	var err error
	b.lifecycleMu.Lock()
	tray := b.tray
	b.tray = nil
	b.lifecycleMu.Unlock()
	if tray != nil {
		_ = tray.SendCommand("shutdown")
		err = errors.Join(err, tray.Close())
	}
	return errors.Join(err, b.cur().close())
}

// SetWindowFocused tells the backend whether the main window has focus;
// messages in the open chat of a focused window do not notify.
func (b *Backend) SetWindowFocused(focused bool) { b.windowFocused.Store(focused) }

// SetActiveChat tells the backend which chat is open ("" = none). Incoming
// messages in the open chat do not increase its unread count.
func (b *Backend) SetActiveChat(chatID string) {
	b.activeMu.Lock()
	changed := b.activeChat != chatID
	b.activeChat = chatID
	b.activeMu.Unlock()
	if changed && chatID != "" {
		b.startBackground(b.subscribeActivePresence)
	}
}

func (b *Backend) isActiveChat(chatID string) bool {
	b.activeMu.RLock()
	defer b.activeMu.RUnlock()
	return b.activeChat != "" && b.activeChat == chatID
}

// loggedIn returns the client when it has a paired device.
func (b *Backend) loggedIn() (waClient, error) {
	if b.isClosing() {
		return nil, ErrClosed
	}
	c := b.client()
	if c == nil || c.DeviceStore() == nil || c.DeviceStore().ID == nil {
		return nil, ErrNotReady
	}
	return c, nil
}

// lidMap is the LID store: whatsmeow only creates it once the device is
// paired, so it is looked up on every use (nil before pairing).
func (b *Backend) lidMap() lidMapper {
	if b.lids != nil {
		return b.lids
	}
	if c := b.client(); c != nil && c.DeviceStore() != nil && c.DeviceStore().LIDs != nil {
		return c.DeviceStore().LIDs
	}
	return nil
}

// contactStore is the contact store (nil before pairing, like lidMap).
func (b *Backend) contactStore() contactSource {
	if b.contacts != nil {
		return b.contacts
	}
	if c := b.client(); c != nil && c.DeviceStore() != nil && c.DeviceStore().Contacts != nil {
		return c.DeviceStore().Contacts
	}
	return nil
}

// canon maps a JID to its stored (canonical) form.
func (b *Backend) canon(j types.JID) types.JID { return canonicalJID(b.ctx, b.lidMap(), j) }
