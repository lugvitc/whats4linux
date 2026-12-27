package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types/events"
)

// I4: one definition of seen — focused AND open. An open chat in an
// unfocused window counts the message as unread and notifies; a focused
// window on another chat counts and notifies; focused on the chat does
// neither. MarkRead clears and publishes the chat (the UI withdraws its
// notification).
func TestSeenPredicateUnreadAndNotify(t *testing.T) {
	withSettings(t)
	b, rec := newTestBackend(t)
	now := time.Now()
	b.now = func() time.Time { return now }
	step := 0
	send := func(id string) {
		step++
		b.handleEvent(msgEvent(dm, dm, id, false, now.Add(time.Duration(step)*time.Second), text("hi "+id)))
	}

	b.SetActiveChat(dm)
	b.SetWindowFocused(false)
	send("a") // open, unfocused: unread + notify
	if c := mustChat(t, b, dm); c.Unread != 1 || rec.count() != 1 {
		t.Fatalf("open+unfocused: unread %d notifications %d", c.Unread, rec.count())
	}
	b.SetWindowFocused(true)
	send("b") // open, focused: seen
	if c := mustChat(t, b, dm); c.Unread != 1 || rec.count() != 1 {
		t.Fatalf("open+focused counted: unread %d notifications %d", c.Unread, rec.count())
	}
	b.SetActiveChat(group)
	send("c") // focused on another chat
	if c := mustChat(t, b, dm); c.Unread != 2 || rec.count() != 2 {
		t.Fatalf("other chat: unread %d notifications %d", c.Unread, rec.count())
	}
	if !b.seen(group) || b.seen(dm) {
		t.Fatal("seen predicate")
	}

	drain(b)
	if err := b.MarkRead(context.Background(), dm, nil); err != nil {
		t.Fatal(err)
	}
	evs := drain(b)
	if len(evs) != 1 || evs[0].Type != model.EventChatUpdate || evs[0].Chat == nil || evs[0].Chat.Unread != 0 {
		t.Fatalf("MarkRead events %+v", evs)
	}
}

// I5: messages replayed during whatsmeow's offline sync do not notify one
// by one; after OfflineSyncCompleted each chat that still has unread
// messages gets one summary.
func TestOfflineSyncSummarizesNotifications(t *testing.T) {
	withSettings(t)
	fk := newFakeWA().pair()
	fk.setConnected(true)
	b, rec := newFakeBackend(t, fk)
	now := time.Now()
	b.now = func() time.Time { return now }
	b.SetWindowFocused(false)

	fk.emit(&events.OfflineSyncPreview{Total: 4, Messages: 4})
	fk.emit(msgEvent(dm, dm, "o1", false, now.Add(-3*time.Minute), text("one")))
	fk.emit(msgEvent(dm, dm, "o2", false, now.Add(-2*time.Minute), text("two")))
	fk.emit(msgEvent("999@s.whatsapp.net", "999@s.whatsapp.net", "n1", false, now.Add(-time.Minute), text("solo")))
	fk.emit(msgEvent(group, dm, "g1", false, now.Add(-time.Minute), text("read meanwhile")))
	if rec.count() != 0 {
		t.Fatalf("notified during offline sync: %v", rec.calls)
	}
	// The group is read on the phone before the sync ends: no summary.
	fk.emit(rcptEvent(group, "g1"))
	fk.emit(&events.OfflineSyncCompleted{Count: 4})
	if rec.count() != 2 {
		t.Fatalf("summaries %v", rec.calls)
	}
	if rec.calls[0] != [2]string{"Five", "2 new messages"} || rec.calls[1] != [2]string{"Nine Nine", "solo"} {
		t.Fatalf("summaries %v", rec.calls)
	}
	// Live again: per-message notifications.
	fk.emit(msgEvent(dm, dm, "l1", false, now, text("live")))
	if rec.count() != 3 {
		t.Fatalf("live message after sync: %v", rec.calls)
	}
}

// Reconnecting (the button, or waking from sleep) in the middle of a sync
// closes the link ourselves, without a Disconnected event: the summaries
// must not wait for a sync that may never come.
func TestOfflineSyncEndsOnReconnect(t *testing.T) {
	withSettings(t)
	fk := newFakeWA().pair()
	fk.setConnected(true)
	b, rec := newFakeBackend(t, fk)
	now := time.Now()
	b.now = func() time.Time { return now }
	b.SetWindowFocused(false)
	fk.emit(&events.OfflineSyncPreview{Messages: 2})
	fk.emit(msgEvent(dm, dm, "o1", false, now, text("one")))
	if rec.count() != 0 {
		t.Fatalf("notified during offline sync: %v", rec.calls)
	}
	if err := b.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rec.count() != 1 || rec.calls[0][1] != "one" {
		t.Fatalf("after reconnecting: %v", rec.calls)
	}
}

// I5: a sync cut short (the link drops) shows its summaries then; one
// whose completion never comes stops holding after offlineSyncMaxAge.
func TestOfflineSyncEndsOnDisconnectAndExpiry(t *testing.T) {
	withSettings(t)
	fk := newFakeWA().pair()
	fk.setConnected(true)
	b, rec := newFakeBackend(t, fk)
	now := time.Now()
	b.now = func() time.Time { return now }
	b.SetWindowFocused(false)

	fk.emit(&events.OfflineSyncPreview{Messages: 1})
	fk.emit(msgEvent(dm, dm, "o1", false, now, text("one")))
	fk.emit(&events.Disconnected{})
	if rec.count() != 1 {
		t.Fatalf("disconnect did not flush: %v", rec.calls)
	}

	fk.emit(&events.OfflineSyncPreview{Messages: 2})
	fk.emit(msgEvent(dm, dm, "o2", false, now, text("two")))
	now = now.Add(offlineSyncMaxAge + time.Second)
	fk.emit(msgEvent(dm, dm, "o3", false, now, text("three")))
	if rec.count() != 3 || rec.calls[1][1] != "two" || rec.calls[2][1] != "three" {
		t.Fatalf("expired sync: %v", rec.calls)
	}

	// Switched off meanwhile, or the chat is on screen: no summary.
	fk.emit(&events.OfflineSyncPreview{Messages: 1})
	fk.emit(msgEvent(dm, dm, "o4", false, now, text("four")))
	b.SetActiveChat(dm)
	b.SetWindowFocused(true)
	fk.emit(&events.OfflineSyncCompleted{})
	if rec.count() != 3 {
		t.Fatalf("summary for a seen chat: %v", rec.calls)
	}
	// Logout forgets held notifications.
	b.offSync.begin(now)
	b.offSync.hold(model.Notification{ChatID: dm}, now, false)
	b.forgetSession()
	if got := b.offSync.end(); len(got) != 0 {
		t.Fatalf("held across logout: %+v", got)
	}
}

func TestSummaryNote(t *testing.T) {
	n := model.Notification{ChatID: dm, Title: "T", Body: "hello"}
	if got := summaryNote(heldNote{note: n, count: 1}); got.Body != "hello" {
		t.Fatalf("single %+v", got)
	}
	if got := summaryNote(heldNote{note: n, count: 5}); got.Body != "5 new messages" || got.Title != "T" {
		t.Fatalf("many %+v", got)
	}
	// Reactions and security notes are not messages.
	for _, c := range []struct {
		count, others int
		want          string
	}{
		{1, 1, "hello"}, {2, 2, "2 new notifications"}, {3, 1, "3 new notifications"}, {2, 0, "2 new messages"},
	} {
		if got := summaryNote(heldNote{note: n, count: c.count, others: c.others}); got.Body != c.want {
			t.Fatalf("%d/%d: %+v, want %q", c.count, c.others, got, c.want)
		}
	}
}

// L2: a "recording audio" presence is reported distinctly.
func TestRecordingPresence(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(&events.ChatPresence{MessageSource: msgEvent(dm, dm, "x", false, t0, nil).Info.MessageSource,
		State: "composing", Media: "audio"})
	b.handleEvent(&events.ChatPresence{MessageSource: msgEvent(dm, dm, "x", false, t0, nil).Info.MessageSource,
		State: "composing"})
	own := msgEvent(dm, dm, "linked", true, t0, nil).Info.MessageSource
	own.IsFromMe = true
	b.handleEvent(&events.ChatPresence{MessageSource: own, State: "composing"})
	evs := drain(b)
	if len(evs) != 2 || !evs[0].Typing || !evs[0].Recording || !evs[1].Typing || evs[1].Recording {
		t.Fatalf("presence events %+v", evs)
	}
}

// rcptEvent is the phone reading chat (read receipts on: "read" from us).
func rcptEvent(chat string, ids ...string) *events.Receipt {
	r := &events.Receipt{MessageIDs: ids, Type: "read"}
	r.Chat, r.IsFromMe = jid(chat), true
	return r
}

func TestPresenceOnlyForActiveChat(t *testing.T) {
	b, _ := newPairedFake(t)
	b.SetActiveChat(dm)
	b.handleEvent(&events.Presence{From: jid("4111111111@s.whatsapp.net")})
	b.handleEvent(&events.Presence{From: jid(dm)})
	b.handleEvent(&events.Presence{From: jid(dm), Unavailable: true, LastSeen: t0})
	b.SetActiveChat("")
	b.handleEvent(&events.Presence{From: jid(dm)})
	ev := ofType(drain(b), model.EventPresence)
	if len(ev) != 2 || !ev[0].Online || ev[0].ChatID != dm || ev[1].Online || !ev[1].At.Equal(t0) {
		t.Fatalf("unexpected presence events %+v", ev)
	}
}
