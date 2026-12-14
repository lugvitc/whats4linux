package backend

import (
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/store"
)

const m6hTestSelf = "777@s.whatsapp.net"

// m6hTestBackend is a test backend with a temp app_settings.json, the
// window in the background, and one message of ours ("o1") and one of
// the peer's ("i1") in the direct chat dm.
func m6hTestBackend(t *testing.T) (*Backend, *notifyRecorder) {
	t.Helper()
	b, rec := newTestBackend(t)
	withSettings(t)
	b.SetWindowFocused(false)
	b.handleEvent(msgEvent(dm, m6hTestSelf, "o1", true, t0, text("mine")))
	b.handleEvent(msgEvent(dm, dm, "i1", false, t0.Add(time.Second), text("theirs")))
	waitTasks(b)
	rec.mu.Lock()
	rec.calls, rec.events = nil, nil
	rec.mu.Unlock()
	return b, rec
}

// m6hTestReaction is a reaction event: sender reacts emoji to target in
// chat (keyChat is the key's RemoteJID, "" = chat).
func m6hTestReaction(chat, sender, id, keyChat, target, emoji string, fromMe bool) *events.Message {
	if keyChat == "" {
		keyChat = chat
	}
	r := &waE2E.ReactionMessage{
		Key:  &waCommon.MessageKey{RemoteJID: proto.String(keyChat), ID: proto.String(target)},
		Text: proto.String(emoji),
	}
	return msgEvent(chat, sender, id, fromMe, t0.Add(time.Minute), &waE2E.Message{ReactionMessage: r})
}

func m6hTestSet(t *testing.T, key string, v any) {
	t.Helper()
	if err := settings.Update(func(m map[string]any) { m[key] = v }); err != nil {
		t.Fatal(err)
	}
}

func m6hTestCalls(rec *notifyRecorder) [][2]string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([][2]string(nil), rec.calls...)
}

func TestIdentityNotification(t *testing.T) {
	n := identityNotification(dm, "Five")
	if n.ChatID != dm || n.MessageID != "" || n.Title != "Security code changed" ||
		n.Body != "Your security code with Five changed." {
		t.Fatalf("notification %+v", n)
	}
	if n := identityNotification(dm, ""); n.Body != "Your security code with 555 changed." {
		t.Fatalf("no name: %+v", n)
	}
	if n := identityNotification("bad", ""); n.Body != "Your security code with bad changed." {
		t.Fatalf("bad JID: %+v", n)
	}
}

func TestReactionNotification(t *testing.T) {
	dmc := model.Chat{ID: dm, Name: "Five", Kind: model.ChatDirect}
	grp := model.Chat{ID: group, Name: "Team", Kind: model.ChatGroup}
	for _, c := range []struct {
		name          string
		chat          model.Chat
		sender, emoji string
		preview       string
		status, shows bool
		title, body   string
	}{
		{"direct", dmc, "Five", "👍", "mine", false, true, "Five", "Five reacted 👍 to: mine"},
		{"group", grp, "Ann", "❤️", "plan", false, true, "Team", "Ann reacted ❤️ to: plan"},
		{"status", dmc, "Five", "😂", "my status", true, true, "Five", "Five reacted 😂 to your status"},
		{"previews off", dmc, "Five", "👍", "secret", false, false, "Five", "New reaction"},
		{"status previews off", dmc, "Five", "👍", "secret", true, false, "Five", "New reaction"},
		{"no chat name", model.Chat{ID: dm}, "Five", "👍", "x", false, true, "Five", "Five reacted 👍 to: x"},
		{"no names", model.Chat{ID: dm}, "", "👍", "x", false, true, "New reaction", "Someone reacted 👍 to: x"},
		{"empty preview", dmc, "Five", "👍", "", false, true, "Five", "Five reacted 👍 to: Message"},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := reactionNotification(c.chat, c.sender, c.emoji, c.preview, c.status, c.shows)
			if n.Title != c.title || n.Body != c.body || n.ChatID != c.chat.ID {
				t.Fatalf("got %+v, want %q / %q", n, c.title, c.body)
			}
			if !c.shows && strings.Contains(n.Body, c.preview) {
				t.Fatal("preview leaked with previews off")
			}
		})
	}
}

func TestReactionEmojiValid(t *testing.T) {
	for _, c := range []struct {
		s  string
		ok bool
	}{
		{"👍", true}, {"❤️", true}, {"👍🏽", true}, {"👨\u200d👩\u200d👧", true}, {"#️⃣", true}, {"1️⃣", true},
		{"", false}, {"a", false}, {"<b>x</b>", false}, {"&amp;", false}, {"👍 ", false}, {"\n👍", false},
		{"\xff", false}, {"1", false}, {"#*", false}, {strings.Repeat("👍", 20), false}, {"\u202e👍", false}, {"\u00ad", false},
	} {
		if got := reactionEmojiValid(c.s); got != c.ok {
			t.Errorf("reactionEmojiValid(%q) = %v, want %v", c.s, got, c.ok)
		}
	}
}

func TestSettingsHookReaction(t *testing.T) {
	t.Run("to our message", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		b.handleEvent(m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false))
		waitTasks(b)
		calls := m6hTestCalls(rec)
		if len(calls) != 1 || calls[0] != [2]string{"Five", "Five reacted 👍 to: mine"} {
			t.Fatalf("calls %+v", calls)
		}
		rec.mu.Lock()
		ev := rec.events[0]
		rec.mu.Unlock()
		if ev.Type != model.EventNotify || ev.ChatID != dm || ev.Notification.MessageID != "o1" {
			t.Fatalf("event %+v", ev)
		}
	})
	quiet := []struct {
		name  string
		setup func(t *testing.T, b *Backend)
		evt   *events.Message
	}{
		{"to their own message", nil, m6hTestReaction(dm, dm, "r1", "", "i1", "👍", false)},
		{"removed", nil, m6hTestReaction(dm, dm, "r1", "", "o1", "", false)},
		{"unknown target", nil, m6hTestReaction(dm, dm, "r1", "", "nope", "👍", false)},
		{"no target ID", nil, m6hTestReaction(dm, dm, "r1", "", "", "👍", false)},
		{"markup emoji", nil, m6hTestReaction(dm, dm, "r1", "", "o1", "<b>x</b>", false)},
		{"own reaction from another device", nil, m6hTestReaction(dm, m6hTestSelf, "r1", "", "o1", "👍", true)},
		{"muted chat", func(t *testing.T, b *Backend) {
			if err := b.st().UpsertChat(store.ChatPatch{JID: dm, MutedUntil: &store.MuteForever}); err != nil {
				t.Fatal(err)
			}
		}, m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false)},
		{"archived chat", func(t *testing.T, b *Backend) {
			archived := true
			if err := b.st().UpsertChat(store.ChatPatch{JID: dm, Archived: &archived}); err != nil {
				t.Fatal(err)
			}
		}, m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false)},
		{"focused open chat", func(t *testing.T, b *Backend) {
			b.SetWindowFocused(true)
			b.SetActiveChat(dm)
		}, m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false)},
		{"toggle off", func(t *testing.T, b *Backend) {
			m6hTestSet(t, keyShowReactionNotifications, false)
		}, m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false)},
		{"not a reaction", nil, msgEvent(dm, dm, "x1", false, t0, text("hello"))},
	}
	for _, c := range quiet {
		t.Run(c.name, func(t *testing.T) {
			b, rec := m6hTestBackend(t)
			if c.setup != nil {
				c.setup(t, b)
			}
			b.handleEvent(c.evt)
			waitTasks(b)
			// "not a reaction" is a message: it notifies as one, not as a reaction.
			for _, call := range m6hTestCalls(rec) {
				if strings.Contains(call[1], "reacted") || call[1] == "New reaction" {
					t.Fatalf("reaction notified: %+v", call)
				}
			}
		})
	}
	t.Run("focused on another chat", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		b.SetWindowFocused(true)
		b.SetActiveChat(group)
		b.handleEvent(m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false))
		waitTasks(b)
		if len(m6hTestCalls(rec)) != 1 {
			t.Fatalf("calls %+v", m6hTestCalls(rec))
		}
	})
	t.Run("previews off", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		m6hTestSet(t, keyShowPreviews, false)
		b.handleEvent(m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false))
		waitTasks(b)
		calls := m6hTestCalls(rec)
		if len(calls) != 1 || calls[0][1] != "New reaction" || strings.Contains(calls[0][1], "mine") {
			t.Fatalf("calls %+v", calls)
		}
	})
	t.Run("group", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		b.handleEvent(msgEvent(group, m6hTestSelf, "g1", true, t0, text("plan")))
		waitTasks(b)
		rec.mu.Lock()
		rec.calls = nil
		rec.mu.Unlock()
		b.handleEvent(m6hTestReaction(group, "999@s.whatsapp.net", "r2", "", "g1", "❤️", false))
		waitTasks(b)
		calls := m6hTestCalls(rec)
		if len(calls) != 1 || calls[0][1] != "Nine Nine reacted ❤️ to: plan" {
			t.Fatalf("calls %+v", calls)
		}
	})
}

func TestSettingsHookStatusReaction(t *testing.T) {
	setup := func(t *testing.T) (*Backend, *notifyRecorder) {
		b, rec := m6hTestBackend(t)
		b.handleEvent(msgEvent(model.StatusBroadcastJID, m6hTestSelf, "st1", true, t0, text("my status")))
		waitTasks(b)
		rec.mu.Lock()
		rec.calls = nil
		rec.mu.Unlock()
		return b, rec
	}
	for _, c := range []struct {
		name string
		evt  *events.Message
	}{
		{"key names status, chat is the reactor", m6hTestReaction(dm, dm, "r1", model.StatusBroadcastJID, "st1", "😂", false)},
		{"chat is status", m6hTestReaction(model.StatusBroadcastJID, dm, "r1", "", "st1", "😂", false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, rec := setup(t)
			b.handleEvent(c.evt)
			waitTasks(b)
			calls := m6hTestCalls(rec)
			if len(calls) != 1 || calls[0] != [2]string{"Five", "Five reacted 😂 to your status"} {
				t.Fatalf("calls %+v", calls)
			}
			rec.mu.Lock()
			ev := rec.events[0]
			rec.mu.Unlock()
			if ev.ChatID != dm {
				t.Fatalf("status reaction opens %q, want the reactor's chat", ev.ChatID)
			}
		})
	}
	t.Run("status gate off", func(t *testing.T) {
		b, rec := setup(t)
		m6hTestSet(t, keyStatusReactions, false)
		b.handleEvent(m6hTestReaction(dm, dm, "r1", model.StatusBroadcastJID, "st1", "😂", false))
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 0 {
			t.Fatalf("%d notifications", n)
		}
	})
	t.Run("message toggle does not gate statuses", func(t *testing.T) {
		b, rec := setup(t)
		m6hTestSet(t, keyShowReactionNotifications, false)
		b.handleEvent(m6hTestReaction(dm, dm, "r1", model.StatusBroadcastJID, "st1", "😂", false))
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 1 {
			t.Fatalf("%d notifications", n)
		}
	})
	t.Run("no sender", func(t *testing.T) {
		b, rec := setup(t)
		evt := m6hTestReaction(dm, dm, "r1", model.StatusBroadcastJID, "st1", "😂", false)
		evt.Info.Sender = types.EmptyJID
		b.handleEvent(evt)
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 0 {
			t.Fatalf("%d notifications", n)
		}
	})
	t.Run("someone else's status", func(t *testing.T) {
		b, rec := setup(t)
		b.handleEvent(msgEvent(model.StatusBroadcastJID, dm, "st2", false, t0, text("theirs")))
		waitTasks(b)
		rec.mu.Lock()
		rec.calls = nil
		rec.mu.Unlock()
		b.handleEvent(m6hTestReaction(dm, "999@s.whatsapp.net", "r1", model.StatusBroadcastJID, "st2", "😂", false))
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 0 {
			t.Fatalf("%d notifications", n)
		}
	})
}

func TestSettingsHookIdentity(t *testing.T) {
	change := func(implicit bool) *events.IdentityChange {
		return &events.IdentityChange{JID: types.NewJID("555", types.DefaultUserServer), Timestamp: t0, Implicit: implicit}
	}
	t.Run("toggle off (default)", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		b.handleEvent(change(false))
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 0 {
			t.Fatalf("%d notifications", n)
		}
	})
	t.Run("on", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		m6hTestSet(t, keySecurityNotifications, true)
		b.handleEvent(change(false))
		waitTasks(b)
		calls := m6hTestCalls(rec)
		if len(calls) != 1 || calls[0] != [2]string{"Security code changed", "Your security code with Five changed."} {
			t.Fatalf("calls %+v", calls)
		}
	})
	// whatsmeow reports Implicit for an untrusted identity found while
	// decrypting: a real change, announced like an explicit one.
	t.Run("implicit announced", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		m6hTestSet(t, keySecurityNotifications, true)
		b.handleEvent(change(true))
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 1 {
			t.Fatalf("%d notifications", n)
		}
	})
	t.Run("LID canonicalised", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		b.handleEvent(msgEvent("999@s.whatsapp.net", "999@s.whatsapp.net", "n9", false, t0, text("hey")))
		waitTasks(b)
		rec.mu.Lock()
		rec.calls, rec.events = nil, nil
		rec.mu.Unlock()
		m6hTestSet(t, keySecurityNotifications, true)
		b.handleEvent(&events.IdentityChange{JID: types.NewJID("111", types.HiddenUserServer), Timestamp: t0})
		waitTasks(b)
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if len(rec.events) != 1 || rec.events[0].ChatID != "999@s.whatsapp.net" ||
			rec.calls[0][1] != "Your security code with Nine Nine changed." {
			t.Fatalf("events %+v calls %+v", rec.events, rec.calls)
		}
	})
	quiet := []struct {
		name  string
		setup func(t *testing.T, b *Backend)
		jid   types.JID
	}{
		{"no stored chat", nil, types.NewJID("424242", types.DefaultUserServer)},
		{"muted chat", func(t *testing.T, b *Backend) {
			if err := b.st().UpsertChat(store.ChatPatch{JID: dm, MutedUntil: &store.MuteForever}); err != nil {
				t.Fatal(err)
			}
		}, types.NewJID("555", types.DefaultUserServer)},
		{"archived chat", func(t *testing.T, b *Backend) {
			archived := true
			if err := b.st().UpsertChat(store.ChatPatch{JID: dm, Archived: &archived}); err != nil {
				t.Fatal(err)
			}
		}, types.NewJID("555", types.DefaultUserServer)},
		{"focused open chat", func(t *testing.T, b *Backend) {
			b.SetWindowFocused(true)
			b.SetActiveChat(dm)
		}, types.NewJID("555", types.DefaultUserServer)},
		{"group JID", nil, types.NewJID("123-456", types.GroupServer)},
	}
	for _, c := range quiet {
		t.Run(c.name, func(t *testing.T) {
			b, rec := m6hTestBackend(t)
			m6hTestSet(t, keySecurityNotifications, true)
			if c.setup != nil {
				c.setup(t, b)
			}
			b.handleEvent(&events.IdentityChange{JID: c.jid, Timestamp: t0})
			waitTasks(b)
			if n := len(m6hTestCalls(rec)); n != 0 {
				t.Fatalf("%d notifications: %v", n, m6hTestCalls(rec))
			}
		})
	}
	t.Run("empty JID", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		m6hTestSet(t, keySecurityNotifications, true)
		b.handleEvent(&events.IdentityChange{})
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 0 {
			t.Fatalf("%d notifications", n)
		}
	})
}

// The phone's privacy changes are synced by privacyEventHook
// (privacy_sync.go, with privacyMerge semantics and settingsSvcMu);
// settingsEventHook leaves them alone, so a privacy event never notifies.
func TestSettingsHookPrivacySync(t *testing.T) {
	b, rec := m6hTestBackend(t)
	m6hTestSet(t, keySecurityNotifications, true)
	settingsEventHook(b, b.cur(), &events.PrivacySettings{ReadReceiptsChanged: true, MessagesChanged: true,
		NewSettings: types.PrivacySettings{ReadReceipts: types.PrivacySettingNone, Messages: types.PrivacySettingContacts}})
	settingsEventHook(b, b.cur(), nil)
	waitTasks(b)
	if n := len(m6hTestCalls(rec)); n != 0 {
		t.Fatalf("%d notifications", n)
	}
	// Storing the phone's privacy values is privacyEventHook's job and is
	// covered with a whatsmeow-like client (the event carries only the
	// *Changed flags; NewSettings is never set) in privacy_cas_test.go.
}

// During an offline sync reactions and security notes are held with the
// chat's messages; the summary counts them as notifications, and a chat
// with only such notes (nothing unread) still gets its summary.
func TestSettingsHookOfflineSummary(t *testing.T) {
	t.Run("mixed", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		b.beginOfflineSync()
		b.handleEvent(m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false))
		b.handleEvent(msgEvent(dm, dm, "i2", false, t0.Add(2*time.Minute), text("later")))
		waitTasks(b)
		if n := len(m6hTestCalls(rec)); n != 0 {
			t.Fatalf("notified during the sync: %v", m6hTestCalls(rec))
		}
		b.endOfflineSync()
		if calls := m6hTestCalls(rec); len(calls) != 1 || calls[0][1] != "2 new notifications" {
			t.Fatalf("summary %v", calls)
		}
	})
	t.Run("reaction only, nothing unread", func(t *testing.T) {
		b, rec := m6hTestBackend(t)
		if err := b.clearUnread(dm); err != nil {
			t.Fatal(err)
		}
		b.beginOfflineSync()
		b.handleEvent(m6hTestReaction(dm, dm, "r1", "", "o1", "👍", false))
		waitTasks(b)
		b.endOfflineSync()
		if calls := m6hTestCalls(rec); len(calls) != 1 || calls[0][1] != "Five reacted 👍 to: mine" {
			t.Fatalf("summary %v", calls)
		}
	})
}
