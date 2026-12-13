package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// fakeContacts is an in-memory contact store.
type fakeContacts map[string]types.ContactInfo

func (f fakeContacts) GetAllContacts(context.Context) (map[types.JID]types.ContactInfo, error) {
	out := map[types.JID]types.ContactInfo{}
	for k, v := range f {
		j, err := types.ParseJID(k)
		if err != nil {
			return nil, err
		}
		out[j] = v
	}
	return out, nil
}

func (f fakeContacts) GetContact(_ context.Context, j types.JID) (types.ContactInfo, error) {
	if c, ok := f[j.String()]; ok {
		return c, nil
	}
	return types.ContactInfo{}, errors.New("unknown contact")
}

// notifyRecorder captures EventNotify deliveries as (title, body).
type notifyRecorder struct {
	mu     sync.Mutex
	calls  [][2]string
	events []model.Event
}

func (n *notifyRecorder) notify(ev model.Event) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, ev)
	if ev.Notification != nil {
		n.calls = append(n.calls, [2]string{ev.Notification.Title, ev.Notification.Body})
	}
}

func (n *notifyRecorder) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.calls)
}

// newTestBackend opens a real (offline, unpaired) backend in temp dirs with
// a fake LID map (LID 111 <-> PN 999) and fake contacts.
func newTestBackend(t *testing.T) (*Backend, *notifyRecorder) {
	t.Helper()
	dir := t.TempDir()
	b, err := New(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	b.lids = newFakeLIDs("111", "999")
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine"},
		"555@s.whatsapp.net": {PushName: "Five"},
	}
	rec := &notifyRecorder{}
	b.notify = rec.notify
	return b, rec
}

// drain returns every queued event.
func drain(b *Backend) []model.Event {
	var out []model.Event
	for {
		select {
		case ev, ok := <-b.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
		default:
			return out
		}
	}
}

func ofType(evs []model.Event, t model.EventType) []model.Event {
	var out []model.Event
	for _, e := range evs {
		if e.Type == t {
			out = append(out, e)
		}
	}
	return out
}

// waitTasks waits for one-shot background work and for the avatar queue
// to drain.
func waitTasks(b *Backend) {
	for {
		b.tasks.Wait()
		b.avatarMu.Lock()
		idle := len(b.avatarFetching) == 0
		b.avatarMu.Unlock()
		if idle {
			b.tasks.Wait()
			return
		}
		time.Sleep(time.Millisecond)
	}
}

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func msgEvent(chat, sender, id string, fromMe bool, at time.Time, m *waE2E.Message) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: jid(chat), Sender: jid(sender), IsFromMe: fromMe,
				IsGroup: jid(chat).Server == types.GroupServer},
			ID: id, Timestamp: at, PushName: "Pusher",
		},
		Message: m,
	}
}

func text(s string) *waE2E.Message { return &waE2E.Message{Conversation: proto.String(s)} }

func mkey(id string) *waCommon.MessageKey { return &waCommon.MessageKey{ID: proto.String(id)} }

func TestNewValidatesAndCreatesFiles(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("New without dirs succeeded")
	}
	if _, err := New(Options{ConfigDir: "x"}); err == nil {
		t.Fatal("New without cache dir succeeded")
	}
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{ConfigDir: filepath.Join(blocker, "cfg"), CacheDir: dir}); err == nil {
		t.Fatal("New under a regular file succeeded")
	}
	// A directory where data.db should be makes the store fail to open.
	cfg := filepath.Join(dir, "cfg2")
	if err := os.MkdirAll(filepath.Join(cfg, dataDBName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{ConfigDir: cfg, CacheDir: filepath.Join(dir, "c2")}); err == nil {
		t.Fatal("New with a broken data.db succeeded")
	}
	// Same for session.db.
	cfg3 := filepath.Join(dir, "cfg3")
	if err := os.MkdirAll(filepath.Join(cfg3, sessionDBName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{ConfigDir: cfg3, CacheDir: filepath.Join(dir, "c3")}); err == nil {
		t.Fatal("New with a broken session.db succeeded")
	}

	b, _ := newTestBackend(t)
	for _, f := range []string{b.paths.session, b.paths.data} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	for _, d := range []string{b.paths.config, b.paths.cache} {
		st, err := os.Stat(d)
		if err != nil || st.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", d, st.Mode(), err)
		}
	}
}

func TestCloseIsIdempotentAndClosesEvents(t *testing.T) {
	b, _ := newTestBackend(t)
	b.publish(model.Event{Type: model.EventChatListRefresh})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = b.Close() }()
	}
	wg.Wait()
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	n := 0
	for range b.Events() {
		n++
	}
	if n != 1 {
		t.Fatalf("drained %d events", n)
	}
	// Late whatsmeow events neither panic nor block.
	start := time.Now()
	b.handleEvent(msgEvent(dm, dm, "late", false, t0, text("x")))
	b.publish(model.Event{Type: model.EventQR})
	if time.Since(start) > 50*time.Millisecond {
		t.Fatal("late event blocked")
	}
	ctx := context.Background()
	if err := b.Login(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Login after Close: %v", err)
	}
	if _, err := b.Self(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Self after Close: %v", err)
	}
	if b.startBackground(func() {}) {
		t.Fatal("background task started after Close")
	}
	if err := b.StartTray(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("StartTray after Close: %v", err)
	}
}

func TestNotLoggedInErrors(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	if _, err := b.Self(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("Self: %v", err)
	}
	if err := b.Logout(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("Logout: %v", err)
	}
	if _, err := b.SendText(ctx, dm, "hi"); !errors.Is(err, ErrNotReady) {
		t.Errorf("SendText: %v", err)
	}
	if err := b.SendReaction(ctx, dm, "", "x", "👍"); !errors.Is(err, ErrNotReady) {
		t.Errorf("SendReaction: %v", err)
	}
	if err := b.SetMessagePinned(ctx, dm, "", "x", true, true); !errors.Is(err, ErrNotReady) {
		t.Errorf("SetMessagePinned: %v", err)
	}
	if err := b.SendPollVote(ctx, dm, "p", nil); !errors.Is(err, ErrNotReady) {
		t.Errorf("SendPollVote: %v", err)
	}
	if _, err := b.SendContact(ctx, dm, "A", "1"); !errors.Is(err, ErrNotReady) {
		t.Errorf("SendContact: %v", err)
	}
	if err := b.SendChatPresence(ctx, dm, types.ChatPresenceComposing, ""); !errors.Is(err, ErrNotReady) {
		t.Errorf("SendChatPresence: %v", err)
	}
	if _, err := b.Groups(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("Groups: %v", err)
	}
	if _, err := b.GroupInfo(ctx, group); !errors.Is(err, ErrNotReady) {
		t.Errorf("GroupInfo: %v", err)
	}
	if err := b.RefreshGroups(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("RefreshGroups: %v", err)
	}
	if _, err := b.Contacts(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("Contacts: %v", err)
	}
	if _, err := b.Contact(ctx, ""); !errors.Is(err, ErrNotReady) {
		t.Errorf("Contact(self): %v", err)
	}
	if _, err := b.RefreshAvatar(ctx, dm); !errors.Is(err, ErrNotReady) {
		t.Errorf("RefreshAvatar: %v", err)
	}
	if _, err := b.SelfAvatarPath(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("SelfAvatarPath: %v", err)
	}
	if err := b.requestHistory(ctx, dm, "x", 10); !errors.Is(err, ErrNotReady) {
		t.Errorf("requestHistory: %v", err)
	}
	if b.ownJID() != "" {
		t.Error("ownJID without login")
	}
	// Chat-state toggles work offline (local first); app-state sync is skipped.
	if err := b.ToggleChatMute(ctx, dm, true); err != nil {
		t.Errorf("ToggleChatMute: %v", err)
	}
	for _, bad := range []string{"bad@@", ""} {
		if err := b.ToggleChatPin(ctx, bad, true); err == nil {
			t.Errorf("ToggleChatPin(%q) accepted", bad)
		}
		if err := b.ToggleChatArchive(ctx, bad, true); err == nil {
			t.Errorf("ToggleChatArchive(%q) accepted", bad)
		}
		if err := b.ToggleChatMute(ctx, bad, true); err == nil {
			t.Errorf("ToggleChatMute(%q) accepted", bad)
		}
	}
}

func TestLoginContextAndTray(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.Login(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Login with cancelled ctx: %v", err)
	}
	if _, err := b.Self(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Self with cancelled ctx: %v", err)
	}
	if _, err := b.ListChats(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListChats with cancelled ctx: %v", err)
	}
	if _, err := b.FetchMessages(ctx, dm, 10, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("FetchMessages with cancelled ctx: %v", err)
	}
	if err := b.MarkRead(ctx, dm, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("MarkRead with cancelled ctx: %v", err)
	}
	if _, err := b.AvatarPath(ctx, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("AvatarPath with cancelled ctx: %v", err)
	}
	if _, err := b.Chat(ctx, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("Chat with cancelled ctx: %v", err)
	}
	if _, err := b.Contact(ctx, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("Contact with cancelled ctx: %v", err)
	}
}

func TestSetActiveChatAndFocus(t *testing.T) {
	b, _ := newTestBackend(t)
	if b.isActiveChat("") || b.isActiveChat(dm) {
		t.Fatal("no chat is active initially")
	}
	b.SetActiveChat(dm)
	if !b.isActiveChat(dm) || b.isActiveChat(group) {
		t.Fatal("active chat not tracked")
	}
	b.SetActiveChat("")
	if b.isActiveChat(dm) {
		t.Fatal("active chat not cleared")
	}
	if !b.windowFocused.Load() {
		t.Fatal("window starts focused")
	}
	b.SetWindowFocused(false)
	if b.windowFocused.Load() {
		t.Fatal("focus not tracked")
	}
}

func TestStoreErrNotFoundIsSkipped(t *testing.T) {
	// Sanity: the store's message-missing error is an ErrNotFound, which
	// apply() treats as "skip".
	if !errors.Is(store.ErrMessageNotFound, store.ErrNotFound) {
		t.Fatal("ErrMessageNotFound must wrap ErrNotFound")
	}
}
