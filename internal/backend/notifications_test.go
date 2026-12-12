package backend

import (
	"bufio"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/shared/socket"
)

// TestNotifyRules is the notification decision table (Review Focus #4).
// TestNotifyRuleIgnoresSwitch: TestNotifyRules covers the M2 table with
// the switch row updated; this checks the switch never changes the result.
func TestNotifyRuleIgnoresSwitch(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	m := model.Message{ID: "m", ChatID: "1@s.whatsapp.net", Kind: model.KindText}
	for _, c := range []model.Chat{
		{ID: m.ChatID, Kind: model.ChatDirect},
		{ID: m.ChatID, Kind: model.ChatDirect, Muted: true},
		{ID: m.ChatID, Kind: model.ChatNewsletter},
	} {
		on := notifyRule(m, c, notifyState{Enabled: true, Live: true, Now: now})
		off := notifyRule(m, c, notifyState{Enabled: false, Live: true, Now: now})
		if on != off {
			t.Fatalf("chat %+v: switch changed the rule (%v vs %v)", c, on, off)
		}
	}
}

func TestNotifyRules(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	const chat, other = "1@s.whatsapp.net", "2@s.whatsapp.net"
	in := model.Message{ID: "m", ChatID: chat, Kind: model.KindText, Text: "hi"}
	dmChat := model.Chat{ID: chat, Kind: model.ChatDirect}
	bg := notifyState{Enabled: true, Live: true, Now: now}

	msg := func(f func(*model.Message)) model.Message { m := in; f(&m); return m }
	chatWith := func(f func(*model.Chat)) model.Chat { c := dmChat; f(&c); return c }
	state := func(f func(*notifyState)) notifyState { s := bg; f(&s); return s }

	for _, c := range []struct {
		name string
		m    model.Message
		c    model.Chat
		s    notifyState
		want bool
	}{
		{"background window", in, dmChat, bg, true},
		{"group message", in, chatWith(func(c *model.Chat) { c.Kind = model.ChatGroup }), bg, true},
		{"community announcement", in, chatWith(func(c *model.Chat) { c.Kind = model.ChatCommunity }), bg, true},
		// The switch only hides the banner (the UI reads it); the sound
		// still follows Settings.IncomingSounds (T8).
		{"switch off", in, dmChat, state(func(s *notifyState) { s.Enabled = false }), true},
		{"switch off, muted", in, chatWith(func(c *model.Chat) { c.Muted = true }), state(func(s *notifyState) { s.Enabled = false }), false},
		{"history sync", in, dmChat, state(func(s *notifyState) { s.Live = false }), false},
		{"own message from another device", msg(func(m *model.Message) { m.FromMe = true }), dmChat, bg, false},
		{"focused on this chat", in, dmChat, state(func(s *notifyState) { s.Focused, s.ActiveChat = true, chat }), false},
		{"focused on another chat", in, dmChat, state(func(s *notifyState) { s.Focused, s.ActiveChat = true, other }), true},
		{"focused on no chat", in, dmChat, state(func(s *notifyState) { s.Focused = true }), true},
		{"chat open but window in background", in, dmChat, state(func(s *notifyState) { s.ActiveChat = chat }), true},
		{"archived", in, chatWith(func(c *model.Chat) { c.Archived = true }), bg, false},
		{"muted forever", in, chatWith(func(c *model.Chat) { c.Muted = true }), bg, false},
		{"muted until later", in, chatWith(func(c *model.Chat) { c.Muted, c.MutedUntil = true, now.Add(time.Hour) }), bg, false},
		{"mute expired", in, chatWith(func(c *model.Chat) { c.Muted, c.MutedUntil = true, now.Add(-time.Second) }), bg, true},
		{"mute ends exactly now", in, chatWith(func(c *model.Chat) { c.Muted, c.MutedUntil = true, now }), bg, true},
		{"unmuted with stale end", in, chatWith(func(c *model.Chat) { c.MutedUntil = now.Add(time.Hour) }), bg, true},
		{"archived and muted", in, chatWith(func(c *model.Chat) { c.Archived, c.Muted = true, true }), bg, false},
		{"channel", in, chatWith(func(c *model.Chat) { c.Kind = model.ChatNewsletter }), bg, false},
		{"broadcast", in, chatWith(func(c *model.Chat) { c.Kind = model.ChatBroadcast }), bg, false},
		{"poll", msg(func(m *model.Message) { m.Kind = model.KindPoll }), dmChat, bg, false},
		{"unsupported", msg(func(m *model.Message) { m.Kind = model.KindUnsupported }), dmChat, bg, false},
		{"deleted kind", msg(func(m *model.Message) { m.Kind = model.KindDeleted }), dmChat, bg, false},
		{"revoked", msg(func(m *model.Message) { m.Deleted = true }), dmChat, bg, false},
		{"image", msg(func(m *model.Message) { m.Kind = model.KindImage }), dmChat, bg, true},
		{"empty text", msg(func(m *model.Message) { m.Text = "" }), dmChat, bg, true},
		{"own message in focused chat", msg(func(m *model.Message) { m.FromMe = true }), dmChat,
			state(func(s *notifyState) { s.Focused, s.ActiveChat = true, chat }), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := notifyRule(c.m, c.c, c.s); got != c.want {
				t.Fatalf("notifyRule = %v, want %v", got, c.want)
			}
		})
	}
}

func TestNotificationFor(t *testing.T) {
	long := strings.Repeat("x", 5000)
	for _, c := range []struct {
		name        string
		m           model.Message
		c           model.Chat
		title, body string
	}{
		{"direct uses the chat name", model.Message{SenderName: "push", Text: "hi"}, model.Chat{Name: "Alice"}, "Alice", "hi"},
		{"direct falls back to the push name", model.Message{SenderName: "push", Text: "hi"}, model.Chat{}, "push", "hi"},
		{"no name at all", model.Message{Text: "hi"}, model.Chat{}, "New message", "hi"},
		{"group names the sender", model.Message{SenderName: "Bob", Text: "hi"},
			model.Chat{Name: "Team", Kind: model.ChatGroup}, "Team", "Bob: hi"},
		{"group without sender name", model.Message{Text: "hi"}, model.Chat{Name: "Team", Kind: model.ChatGroup}, "Team", "hi"},
		{"unnamed group titles by sender", model.Message{SenderName: "Bob", Text: "hi"},
			model.Chat{Kind: model.ChatGroup}, "Bob", "hi"},
		{"media preview", model.Message{Kind: model.KindImage}, model.Chat{Name: "A"}, "A", "📷 Photo"},
		{"emoji and non-Latin", model.Message{SenderName: "Ава 🌸", Text: "नमस्ते"},
			model.Chat{Name: "群", Kind: model.ChatGroup}, "群", "Ава 🌸: नमस्ते"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.m.ID, c.m.ChatID = "id", "chat"
			n := notificationFor(c.m, c.c)
			if n.Title != c.title || n.Body != c.body || n.ChatID != "chat" || n.MessageID != "id" {
				t.Fatalf("notification %+v, want %q / %q", n, c.title, c.body)
			}
		})
	}
	// A huge message does not blow up the body (previewText trims it).
	n := notificationFor(model.Message{Text: long}, model.Chat{Name: "A"})
	if len(n.Body) >= len(long) {
		t.Fatalf("body not trimmed: %d bytes", len(n.Body))
	}
}

// Invalid chat JIDs never notify (and never panic).
func TestMaybeNotifyBadJID(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetWindowFocused(false)
	b.maybeNotify(model.Message{ID: "x", ChatID: "1:x@s.whatsapp.net", Text: "hi"}, true)
	if rec.count() != 0 {
		t.Fatal("bad JID notified")
	}
}

// History (live=false) reaches the rule and never notifies; the same
// message live does.
func TestMaybeNotifyHistory(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetWindowFocused(false)
	m := model.Message{ID: "h1", ChatID: dm, Text: "old", Kind: model.KindText}
	b.maybeNotify(m, false)
	if rec.count() != 0 {
		t.Fatal("history message notified")
	}
	b.maybeNotify(m, true)
	if rec.count() != 1 {
		t.Fatal("live message did not notify")
	}
	// End to end: a stored history message (saveNew live=false) is quiet.
	c := converted{msg: model.Message{ID: "h2", ChatID: dm, SenderID: dm, Text: "synced", Kind: model.KindText, At: t0}}
	if !b.saveNew(c, false) {
		t.Fatal("history message not saved")
	}
	if rec.count() != 1 {
		t.Fatal("saved history message notified")
	}
}

// A muted chat is only known from the store: the second rule check
// applies it.
func TestMaybeNotifyStoredMute(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetWindowFocused(false)
	if err := b.st().UpsertChat(store.ChatPatch{JID: dm, MutedUntil: &store.MuteForever}); err != nil {
		t.Fatal(err)
	}
	b.maybeNotify(model.Message{ID: "m1", ChatID: dm, Text: "x"}, true)
	if rec.count() != 0 {
		t.Fatal("muted chat notified")
	}
}

// The open chat of a focused window stays quiet; another chat notifies.
func TestMaybeNotifyActiveChat(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetActiveChat(dm)
	b.handleEvent(msgEvent(dm, dm, "a1", false, t0, text("seen")))
	if rec.count() != 0 {
		t.Fatal("open chat of the focused window notified")
	}
	b.SetWindowFocused(false)
	b.handleEvent(msgEvent(dm, dm, "a2", false, t0.Add(time.Second), text("away")))
	if rec.count() != 1 {
		t.Fatal("open chat of a background window did not notify")
	}
}

// orderTray records the order of Listen and the helper start.
type orderTray struct {
	fakeTray
	mu        sync.Mutex
	steps     []string
	listenErr error
	closed    bool
}

func (o *orderTray) Listen() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.steps = append(o.steps, "listen")
	return o.listenErr
}

func (o *orderTray) Serve() error { return nil }

func (o *orderTray) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	return nil
}

func (o *orderTray) step(s string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.steps = append(o.steps, s)
}

// TestStartTrayNoRace: the socket listens before the helper starts, so the
// helper's first connect always succeeds; a failed listen starts no helper.
func TestStartTrayNoRace(t *testing.T) {
	withSettings(t)
	t.Run("order", func(t *testing.T) {
		b, _ := newTestBackend(t)
		tr := &orderTray{}
		b.newTraySocket = func() (traySocket, error) { return tr, nil }
		b.startSystray = func() error { tr.step("helper"); return nil }
		if err := b.StartTray(); err != nil {
			t.Fatal(err)
		}
		tr.mu.Lock()
		defer tr.mu.Unlock()
		if strings.Join(tr.steps, ",") != "listen,helper" {
			t.Fatalf("steps %v", tr.steps)
		}
	})
	t.Run("listen error", func(t *testing.T) {
		b, _ := newTestBackend(t)
		tr := &orderTray{listenErr: socket.ErrInUse}
		b.newTraySocket = func() (traySocket, error) { return tr, nil }
		b.startSystray = func() error { tr.step("helper"); return nil }
		if err := b.StartTray(); !errors.Is(err, socket.ErrInUse) {
			t.Fatalf("StartTray = %v", err)
		}
		tr.mu.Lock()
		defer tr.mu.Unlock()
		if len(tr.steps) != 1 || !tr.closed {
			t.Fatalf("steps %v closed %v", tr.steps, tr.closed)
		}
		if b.tray != nil {
			t.Fatal("failed tray kept")
		}
	})
	t.Run("real socket", func(t *testing.T) {
		orig := socket.UDSPath
		socket.UDSPath = filepath.Join(t.TempDir(), "w4l.sock")
		t.Cleanup(func() { socket.UDSPath = orig })
		for i := range 20 { // a race would show within a few rounds
			b, _ := newTestBackend(t)
			replies := make(chan string, 1)
			var helperErr error
			b.startSystray = func() error {
				// The helper connects synchronously, right away.
				c, err := net.Dial("unix", socket.UDSPath)
				if err != nil {
					helperErr = err
					return err
				}
				go func() {
					defer c.Close()
					if _, err := c.Write([]byte(trayCmdGetNotifState + "\n")); err != nil {
						replies <- err.Error()
						return
					}
					line, err := bufio.NewReader(c).ReadString('\n')
					if err != nil {
						replies <- err.Error()
						return
					}
					replies <- strings.TrimSpace(line)
				}()
				return nil
			}
			if err := b.StartTray(); err != nil {
				t.Fatal(err)
			}
			if helperErr != nil {
				t.Fatalf("round %d: helper could not connect: %v", i, helperErr)
			}
			select {
			case r := <-replies:
				if r != trayNotifStateOn {
					t.Fatalf("round %d: reply %q", i, r)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("round %d: no reply", i)
			}
			// A second instance must not steal the live socket.
			b2, _ := newTestBackend(t)
			b2.startSystray = func() error { t.Error("second helper started"); return nil }
			if err := b2.StartTray(); !errors.Is(err, socket.ErrInUse) {
				t.Fatalf("round %d: second StartTray = %v", i, err)
			}
			if _, err := os.Stat(socket.UDSPath); err != nil {
				t.Fatalf("round %d: second StartTray removed the live socket: %v", i, err)
			}
			if c, err := net.Dial("unix", socket.UDSPath); err != nil {
				t.Fatalf("round %d: live socket unreachable: %v", i, err)
			} else {
				_ = c.Close()
			}
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
		}
	})
}
