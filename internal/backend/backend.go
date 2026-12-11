package backend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gen2brain/beeep"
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
}

// ErrNotReady is returned by operations that need a logged-in, connected
// client (or a component that failed to start).
var ErrNotReady = errors.New("backend: not ready")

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

	store     *store.Store
	container *sqlstore.Container
	wa        waClient      // the WhatsApp client (nil until opened)
	lids      lidMapper     // test override of the client's LID store
	contacts  contactSource // test override of the client's contact store
	voip      *voip.Manager
	tray      traySocket
	window    atomic.Pointer[func(model.WindowCommand)] // tray show/hide/quit handler (SetWindowHandler)
	notify    func(title, body string) error

	handlerID uint32
	hasClient bool

	lifecycleMu sync.Mutex // client handler registration, loginCancel, tray
	loginMu     sync.Mutex // one Login at a time
	loginCancel context.CancelFunc
	qrRunning   bool         // a QR flow is consuming its channel (lifecycleMu)
	eventMu     sync.RWMutex // held (read) while an event is handled; Close takes it to drain
	taskMu      sync.Mutex
	tasks       sync.WaitGroup
	closing     bool
	closeOnce   sync.Once
	closeErr    error

	windowFocused  atomic.Bool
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

	newTraySocket func() (traySocket, error) // test override of socket.NewUnixSocket
	startSystray  func() error               // test override of misc.StartSystray

	avatarMu       sync.Mutex
	avatarFetching map[string]bool      // queued or being fetched
	avatarRetry    map[string]bool      // failed while offline: retried after Connected
	avatarNone     map[string]bool      // checked: no avatar (until a picture change)
	avatarFailed   map[string]time.Time // last failure while online (backoff)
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
		avatarFetching: map[string]bool{}, avatarRetry: map[string]bool{}, avatarNone: map[string]bool{},
		avatarFailed: map[string]time.Time{}, now: time.Now,
		avatarQueue: make(chan string, avatarQueueSize),
		notify:      func(title, body string) error { return beeep.Notify(title, body, "") },
	}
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
	return b, nil
}

func (b *Backend) open() error {
	if err := b.openStore(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite3", sessionDSN(b.paths.session))
	if err != nil {
		return fmt.Errorf("backend: open session database: %w", err)
	}
	b.container = sqlstore.NewWithDB(db, "sqlite3", b.log.Sub("Database"))
	if err := b.container.Upgrade(b.ctx); err != nil {
		return fmt.Errorf("backend: upgrade session database: %w", err)
	}
	client, err := wa.NewClient(b.ctx, b.container, b.log.Sub("Client"))
	if err != nil {
		return fmt.Errorf("backend: create client: %w", err)
	}
	b.voip = voip.Attach(client)
	b.voip.SetOnChange(b.emitCall)
	b.voip.SetHistory(callHistory{s: b.store, log: b.log})
	// Both databases are open in WAL mode now: tighten any -wal/-shm left
	// with a broader mode by an earlier run.
	if err := b.paths.securePrivateFiles(); err != nil {
		return err
	}
	b.attach(waAdapter{client})
	return nil
}

// openStore opens the data store (data.db and the cache directory).
func (b *Backend) openStore() error {
	var err error
	b.store, err = store.Open(b.paths.data, store.WithCacheDir(b.paths.cache))
	if err != nil {
		return fmt.Errorf("backend: open data store: %w", err)
	}
	return nil
}

// attach installs the WhatsApp client: it primes the chat caches and
// registers the event handler.
func (b *Backend) attach(c waClient) {
	b.wa = c
	b.loadChatCaches()
	b.lifecycleMu.Lock()
	b.handlerID = c.AddEventHandler(b.handleEvent)
	b.hasClient = true
	b.lifecycleMu.Unlock()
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
	if err := b.openStore(); err != nil {
		b.cancel()
		b.pub.close()
		return nil, errors.Join(err, b.closeResources())
	}
	b.attach(c)
	return b, nil
}

// loadChatCaches primes the in-memory chat sets from the store.
func (b *Backend) loadChatCaches() {
	chats, err := b.store.Chats()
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
func (b *Backend) startBackground(task func()) bool {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	if b.closing {
		return false
	}
	b.tasks.Add(1)
	go func() {
		defer b.tasks.Done()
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
		client, loginCancel := b.wa, b.loginCancel
		if b.voip != nil {
			_ = b.voip.Hangup()
		}
		if b.hasClient {
			client.RemoveEventHandler(b.handlerID)
			b.hasClient = false
		}
		b.lifecycleMu.Unlock()

		if loginCancel != nil {
			loginCancel()
		}
		b.cancel()
		if client != nil {
			client.Disconnect()
		}
		// A Login racing with Close may still be inside Connect: wait for it,
		// then disconnect again.
		b.loginMu.Lock()
		b.loginMu.Unlock() //nolint:staticcheck // barrier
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
	if b.store != nil {
		err = errors.Join(err, b.store.Close())
	}
	if b.container != nil {
		err = errors.Join(err, b.container.Close())
	}
	return err
}

// SetWindowFocused tells the backend whether the main window has focus;
// desktop notifications are only raised while it does not.
func (b *Backend) SetWindowFocused(focused bool) { b.windowFocused.Store(focused) }

// SetActiveChat tells the backend which chat is open ("" = none). Incoming
// messages in the open chat do not increase its unread count.
func (b *Backend) SetActiveChat(chatID string) {
	b.activeMu.Lock()
	b.activeChat = chatID
	b.activeMu.Unlock()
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
	if b.wa == nil || b.wa.DeviceStore() == nil || b.wa.DeviceStore().ID == nil {
		return nil, ErrNotReady
	}
	return b.wa, nil
}

// lidMap is the LID store: whatsmeow only creates it once the device is
// paired, so it is looked up on every use (nil before pairing).
func (b *Backend) lidMap() lidMapper {
	if b.lids != nil {
		return b.lids
	}
	if b.wa != nil && b.wa.DeviceStore() != nil && b.wa.DeviceStore().LIDs != nil {
		return b.wa.DeviceStore().LIDs
	}
	return nil
}

// contactStore is the contact store (nil before pairing, like lidMap).
func (b *Backend) contactStore() contactSource {
	if b.contacts != nil {
		return b.contacts
	}
	if b.wa != nil && b.wa.DeviceStore() != nil && b.wa.DeviceStore().Contacts != nil {
		return b.wa.DeviceStore().Contacts
	}
	return nil
}

// canon maps a JID to its stored (canonical) form.
func (b *Backend) canon(j types.JID) types.JID { return canonicalJID(b.ctx, b.lidMap(), j) }
