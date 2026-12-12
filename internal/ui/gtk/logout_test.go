package gtkui

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ---- chat controller: close (logout) ----

// close drops the open chat, its timeline, typing line and every result
// still in flight; the next open starts clean.
func TestControllerCloseResetsEverything(t *testing.T) {
	all := mkMsgs(chatA.ID, 3, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	b := &liveBackend{self: "919800000009@s.whatsapp.net", names: map[string]string{dadJID: "Dad"}}
	b.fetch = pagedFetch(all)
	h, ft := newLiveHarness(t, b)
	h.openLoaded(chatA)
	h.k.learnNames([]model.Message{{ID: "x", SenderID: dadJID, SenderName: "Dad"}})
	h.k.apply(model.Event{Type: model.EventTyping, ChatID: chatA.ID, SenderID: chatA.ID, Typing: true})
	if lastTyping(t, h.s) == "" || len(ft.live()) == 0 {
		t.Fatal("typing not shown / no expiry timer")
	}
	h.k.markUnread(all[2].ID)
	h.k.markVisible([]string{all[2].ID}, true) // arms the read batch

	h.k.close()
	if h.k.chatID() != "" || h.k.isOpen || h.k.msgs != nil || h.k.loaded {
		t.Fatalf("still open: %q %v %d", h.k.chatID(), h.k.loaded, len(h.k.msgs))
	}
	if got := lastTyping(t, h.s); got != "" {
		t.Fatalf("typing line kept: %q", got)
	}
	if len(ft.live()) != 0 {
		t.Fatalf("%d timers still armed", len(ft.live()))
	}
	if last := h.s.last(t); last.rows != nil || last.upd != updInPlace {
		t.Fatalf("timeline not cleared: %+v", last)
	}
	if h.s.loading[len(h.s.loading)-1] {
		t.Fatal("spinner left on")
	}
	if h.k.senderNames != nil || h.k.contactNames != nil || h.k.looked != nil {
		t.Fatal("names of the old account kept")
	}
	if h.k.unread != nil || h.k.pendingRead != nil || h.k.selfAsked.Load() || h.k.isSelf(b.self) {
		t.Fatal("read state or own JID kept")
	}
	// Opening again after close works as from scratch.
	h.openLoaded(chatA)
	if len(h.k.msgs) != 3 {
		t.Fatalf("reopen: %d messages", len(h.k.msgs))
	}
}

// A first page that arrives after close is dropped (its generation is gone).
func TestControllerCloseDropsInFlightPage(t *testing.T) {
	all := mkMsgs(chatA.ID, 3, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	h := newHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h.k.open(chatA)
	h.k.close()
	calls := len(h.s.rows)
	h.pump(1) // the first page
	if len(h.s.rows) != calls || h.k.msgs != nil || h.k.loaded {
		t.Fatal("page of a closed chat applied")
	}
	h.k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &all[0]})
	h.k.refresh()
	if len(h.s.rows) != calls {
		t.Fatal("events reach a closed controller")
	}
}

// A contact lookup started for the old account is dropped after close.
func TestControllerCloseDropsOldLookups(t *testing.T) {
	b := &liveBackend{names: map[string]string{dadJID: "Dad"}}
	h, _ := newLiveHarness(t, b)
	h.openLoaded(groupChat)
	if _, ok := h.k.nameOf(dadJID); ok {
		t.Fatal("name known before the lookup")
	}
	h.k.close()
	h.pump(1) // gotName from the lookup started above
	if h.k.contactNames != nil || h.s.renames != 0 {
		t.Fatalf("old lookup applied: %v (%d renames)", h.k.contactNames, h.s.renames)
	}
	// A lookup in the new session lands.
	h.openLoaded(groupChat)
	h.k.nameOf(dadJID)
	h.pump(1)
	if n, _ := h.k.nameOf(dadJID); n != "Dad" {
		t.Fatalf("new lookup: %q", n)
	}
}

// Our JID from the previous session does not count after close, and a
// slow lookup of the old session cannot replace the new one.
func TestControllerSelfSession(t *testing.T) {
	h := newHarness(t, &stubBackend{})
	k := h.k
	const old, cur = "1@s.whatsapp.net", "2@s.whatsapp.net"
	k.storeSelf(&selfID{session: 0, jid: old})
	if !k.isSelf(old) {
		t.Fatal("own JID not recognised")
	}
	k.close() // session 1
	if k.isSelf(old) {
		t.Fatal("old account's JID still ours")
	}
	k.storeSelf(&selfID{session: 1, jid: cur})
	k.storeSelf(&selfID{session: 0, jid: old}) // a straggler
	if !k.isSelf(cur) || k.isSelf(old) {
		t.Fatal("straggler replaced the current JID")
	}
	k.storeSelf(&selfID{session: 1, jid: old}) // same session: first wins
	if !k.isSelf(cur) {
		t.Fatal("same-session store replaced the JID")
	}
}

// A failed self lookup of an old session does not re-enable asking in the
// new one (the new lookup owns the flag).
func TestControllerSelfLookupAfterClose(t *testing.T) {
	b := &liveBackend{self: "919800000009@s.whatsapp.net"}
	h, _ := newLiveHarness(t, b)
	h.openLoaded(chatA)
	deadline := time.Now().Add(5 * time.Second)
	for !h.k.isSelf(b.self) {
		if time.Now().After(deadline) {
			t.Fatal("own JID never loaded")
		}
		time.Sleep(time.Millisecond)
	}
	h.k.close()
	if h.k.isSelf(b.self) {
		t.Fatal("JID kept across close")
	}
	h.openLoaded(chatA) // asks again in the new session
	for !h.k.isSelf(b.self) {
		if time.Now().After(deadline) {
			t.Fatal("own JID not reloaded")
		}
		time.Sleep(time.Millisecond)
	}
}

// ---- chat list: pending changes, reset, mute expiry ----

const aID = "a@s.whatsapp.net"

func pinnedOf(l *chatList, id string) bool { c, _ := l.chat(id); return c.Pinned }

func TestChatListReset(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	l.diff()
	l.setQuery("bo")
	l.selectChat(aID)
	l.setArchivedView(true)
	l.beginOp(aID, fieldPin, func() {}, func() {})
	l.reset()
	if len(l.chats) != 0 || len(l.byID) != 0 || l.query != "" || l.selected != "" || l.archived || len(l.ops) != 0 {
		t.Fatalf("reset left state: %+v", l)
	}
	sp := l.diff()
	if sp.pos != 0 || sp.removed != len(testChats()) || len(sp.added) != 0 || len(l.shown) != 0 {
		t.Fatalf("diff after reset = %+v", sp)
	}
	// Events and a new list work as on a fresh list.
	l.set(testChats()[:1])
	if sp := l.diff(); len(sp.added) != 1 {
		t.Fatalf("after reset: %+v", sp)
	}
}

// ---- notifications ----

// A notification prepared before a logout is not shown after it.
func TestSendNotificationDroppedAfterLogout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &ui{ctx: ctx, logouts: 1} // no app: reaching SendNotification would crash
	u.sendNotification(model.Notification{ChatID: "a@s.whatsapp.net", MessageID: "m"}, "", 0)
	if u.notified != nil {
		t.Fatal("old account's notification recorded")
	}
	cancel()
	u.sendNotification(model.Notification{ChatID: "a@s.whatsapp.net", MessageID: "m"}, "", 1)
	if u.notified != nil {
		t.Fatal("notification after shutdown")
	}
}
