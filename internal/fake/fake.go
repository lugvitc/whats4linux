// Package fake is a deterministic in-memory model.Backend with scenarios,
// used to develop and screenshot the native UI without a WhatsApp login.
package fake

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	maxTextBytes   = 65536
	eventBuffer    = 256
	maxFetchLimit  = 200
	defaultStep    = 700 * time.Millisecond
	defaultLogin   = 6 * time.Second
	defaultQREvery = 20 * time.Second
)

// ErrClosed is returned by operations on a closed Backend.
var ErrClosed = errors.New("fake: backend closed")

// Options configures a Backend. The zero value is a usable default scenario.
type Options struct {
	Scenario      string           // "default" | "empty" | "huge" | "login"
	Seed          int64            // fixture and simulation seed
	Now           func() time.Time // default time.Now
	IncomingEvery time.Duration    // 0 = no simulated incoming messages
	StatusStep    time.Duration    // delay between sent->delivered->read; default 700ms
	LoginDelay    time.Duration    // "login" scenario: time until logged_in; default 6s
	AvatarDir     string           // generated avatar PNGs; default os.TempDir()/whats4linux-native-avatars
}

// Backend is a fake model.Backend. It is safe for concurrent use.
type Backend struct {
	opts    Options
	qrEvery time.Duration

	mu        sync.Mutex
	closed    bool
	started   bool // login flow started
	chats     map[string]*model.Chat
	order     []string
	msgs      map[string][]model.Message // sorted by (At, ID)
	avatars   map[string]string
	nextID    int
	nextIn    int
	rng       *rand.Rand
	events    chan model.Event
	done      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
	loginSim  bool
}

var _ model.Backend = (*Backend)(nil)

// New builds a Backend for the selected scenario.
func New(opts Options) (*Backend, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.StatusStep <= 0 {
		opts.StatusStep = defaultStep
	}
	if opts.LoginDelay <= 0 {
		opts.LoginDelay = defaultLogin
	}
	if opts.AvatarDir == "" {
		opts.AvatarDir = filepath.Join(os.TempDir(), "whats4linux-native-avatars")
	}
	sc, err := buildScenario(opts.Scenario, opts.Seed, opts.Now())
	if err != nil {
		return nil, err
	}
	b := &Backend{
		opts:     opts,
		qrEvery:  defaultQREvery,
		chats:    map[string]*model.Chat{},
		msgs:     sc.msgs,
		avatars:  map[string]string{},
		rng:      rand.New(rand.NewPCG(uint64(opts.Seed), 0xFA4E)),
		events:   make(chan model.Event, eventBuffer),
		done:     make(chan struct{}),
		loginSim: opts.Scenario == "login",
	}
	for i := range sc.chats {
		c := sc.chats[i]
		b.chats[c.ID] = &c
		b.order = append(b.order, c.ID)
	}
	if len(sc.avatar) > 0 {
		if err := os.MkdirAll(opts.AvatarDir, 0o700); err != nil {
			return nil, fmt.Errorf("fake: avatar dir: %w", err)
		}
		for id, variant := range sc.avatar {
			p, err := writeAvatar(opts.AvatarDir, id, variant)
			if err != nil {
				return nil, err
			}
			b.avatars[id] = p
		}
	}
	if opts.IncomingEvery > 0 {
		b.wg.Add(1)
		go b.incomingLoop(opts.IncomingEvery)
	}
	return b, nil
}

// emitLocked never blocks: events are dropped when the buffer is full. It also drops the event if the buffer is
// full or the backend is closed. Caller holds b.mu.
func (b *Backend) emitLocked(ev model.Event) {
	if b.closed {
		return
	}
	select {
	case b.events <- ev:
	default:
	}
}

// Events returns the asynchronous event stream; it is closed by Close.
func (b *Backend) Events() <-chan model.Event { return b.events }

// Close stops all goroutines and closes the Events channel. Idempotent and
// safe to call concurrently: every call returns only after the channel is closed.
func (b *Backend) Close() error {
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		close(b.done)
		b.mu.Unlock()
		b.wg.Wait()
		close(b.events)
	})
	return nil
}

// Login starts the (simulated) login flow.
func (b *Backend) Login(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.loginSim {
		b.emitLocked(model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn})
		return nil
	}
	if b.started {
		return nil
	}
	b.started = true
	b.emitLocked(model.Event{Type: model.EventQR, QR: qrCode(1)})
	b.wg.Add(1)
	go b.loginLoop()
	return nil
}

func qrCode(n int) string { return fmt.Sprintf("2@fake-qr-%d", n) }

func (b *Backend) loginLoop() {
	defer b.wg.Done()
	tick := time.NewTicker(b.qrEvery)
	defer tick.Stop()
	login := time.NewTimer(b.opts.LoginDelay)
	defer login.Stop()
	n := 1
	for {
		select {
		case <-b.done:
			return
		case <-tick.C:
			n++
			b.mu.Lock()
			b.emitLocked(model.Event{Type: model.EventQR, QR: qrCode(n)})
			b.mu.Unlock()
		case <-login.C:
			b.mu.Lock()
			b.emitLocked(model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn})
			b.mu.Unlock()
			return
		}
	}
}

// Self returns the fake logged-in profile.
func (b *Backend) Self(ctx context.Context) (model.Profile, error) {
	if err := ctx.Err(); err != nil {
		return model.Profile{}, err
	}
	return model.Profile{JID: selfJID, Name: "Aarav Mehta"}, nil
}

// ListChats returns a copy of the chat list: pinned first, then newest first.
func (b *Backend) ListChats(ctx context.Context) ([]model.Chat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	out := make([]model.Chat, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, *b.chats[id])
	}
	b.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return out[i].LastAt.After(out[j].LastAt)
	})
	return out, nil
}

// FetchMessages returns up to limit (clamped to 1..200) messages strictly
// older than before (nil = latest), oldest first.
func (b *Backend) FetchMessages(ctx context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit = min(max(limit, 1), maxFetchLimit)
	b.mu.Lock()
	defer b.mu.Unlock()
	msgs, ok := b.msgs[chatID]
	if !ok {
		return nil, fmt.Errorf("fake: unknown chat %q", chatID)
	}
	end := len(msgs)
	if before != nil {
		end = sort.Search(len(msgs), func(i int) bool {
			return !model.CursorOf(msgs[i]).Before(*before)
		})
	}
	start := max(end-limit, 0)
	return append([]model.Message(nil), msgs[start:end]...), nil
}

// SendText appends a pending message and simulates delivery progress.
func (b *Backend) SendText(ctx context.Context, chatID, text string) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Message{}, errors.New("fake: empty message")
	}
	if len(text) > maxTextBytes {
		return model.Message{}, fmt.Errorf("fake: message too long (%d bytes, max %d)", len(text), maxTextBytes)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.Message{}, ErrClosed
	}
	chat, ok := b.chats[chatID]
	if !ok {
		return model.Message{}, fmt.Errorf("fake: unknown chat %q", chatID)
	}
	b.nextID++
	m := model.Message{
		ID: fmt.Sprintf("fake-%d", b.nextID), ChatID: chatID,
		SenderID: selfJID, SenderName: selfName, FromMe: true,
		At: b.stampLocked(chatID), Kind: model.KindText, Text: text,
		Status: model.StatusPending,
	}
	b.appendLocked(chat, m)
	b.wg.Add(1)
	go b.progress(chatID, m.ID)
	return m, nil
}

// stampLocked returns now, bumped so it sorts after the chat's newest message.
func (b *Backend) stampLocked(chatID string) time.Time {
	at := b.opts.Now()
	if msgs := b.msgs[chatID]; len(msgs) > 0 {
		if last := msgs[len(msgs)-1].At; !at.After(last) {
			at = last.Add(time.Millisecond)
		}
	}
	return at
}

// appendLocked stores m (newest) and refreshes the chat summary.
func (b *Backend) appendLocked(chat *model.Chat, m model.Message) {
	b.msgs[chat.ID] = append(b.msgs[chat.ID], m)
	applyLast(chat, m)
}

func (b *Backend) progress(chatID, id string) {
	defer b.wg.Done()
	t := time.NewTimer(0)
	defer t.Stop()
	for _, st := range []model.MessageStatus{model.StatusSent, model.StatusDelivered, model.StatusRead} {
		t.Reset(b.opts.StatusStep)
		select {
		case <-b.done:
			return
		case <-t.C:
		}
		b.setStatus(chatID, id, st)
	}
}

func (b *Backend) setStatus(chatID, id string, st model.MessageStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	msgs := b.msgs[chatID]
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].ID != id {
			continue
		}
		msgs[i].Status = st
		if i == len(msgs)-1 {
			b.chats[chatID].LastStatus = st
		}
		break
	}
	b.emitLocked(model.Event{Type: model.EventMessageStatus, ChatID: chatID, MessageIDs: []string{id}, NewStatus: st})
}

// MarkRead clears the chat's unread counter.
func (b *Backend) MarkRead(ctx context.Context, chatID string, _ []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	chat, ok := b.chats[chatID]
	if !ok {
		return fmt.Errorf("fake: unknown chat %q", chatID)
	}
	chat.Unread = 0
	return nil
}

// AvatarPath returns the generated avatar PNG for jid, or "" for initials.
func (b *Backend) AvatarPath(ctx context.Context, jid string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.avatars[jid], nil
}

func (b *Backend) incomingLoop(every time.Duration) {
	defer b.wg.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-b.done:
			return
		case <-tick.C:
			b.incoming()
		}
	}
}

// incoming simulates one message from a seeded-random chat.
func (b *Backend) incoming() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.order) == 0 {
		return
	}
	chat := b.chats[b.order[b.rng.IntN(len(b.order))]]
	b.nextIn++
	m := model.Message{
		ID: fmt.Sprintf("in-%d", b.nextIn), ChatID: chat.ID, At: b.stampLocked(chat.ID),
		Kind: model.KindText, Status: model.StatusRead,
		Text: englishTexts[b.rng.IntN(len(englishTexts))],
	}
	m.SenderID, m.SenderName = chat.ID, chat.Name
	if chat.Kind == model.ChatGroup {
		m.SenderName = groupSenderNames[b.rng.IntN(len(groupSenderNames))]
		m.SenderID = fmt.Sprintf("9198%08d@s.whatsapp.net", 200000+b.rng.IntN(len(groupSenderNames)))
	}
	b.appendLocked(chat, m)
	chat.Unread++
	cp := m
	b.emitLocked(model.Event{Type: model.EventNewMessage, ChatID: chat.ID, Message: &cp})
}

var groupSenderNames = []string{"Kiran", "Lena Fischer", "Sneha", "Arjun", "Zoya"}
