package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// A refresh or the echo of our own change while the backend call is
// pending does not flip the row back; after the call it is server data.
func TestChatListPendingSurvivesRefreshAndEcho(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	prev, _ := l.chat(aID)
	seq := l.beginOp(aID, fieldPin,
		func() { l.setPinned(aID, true, chatT0) },
		func() { l.setPinned(aID, prev.Pinned, prev.PinnedAt) })

	l.set(testChats()) // ListChats refresh, server still unpinned
	if !pinnedOf(l, aID) {
		t.Fatal("refresh overwrote the pending pin")
	}
	echo := prev // an EventChatUpdate echo from before the change landed
	if !l.apply(model.Event{Type: model.EventChatUpdate, ChatID: aID, Chat: &echo}) || !pinnedOf(l, aID) {
		t.Fatal("echo overwrote the pending pin")
	}
	l.endOp(aID, fieldPin, seq, false)
	l.set(testChats()) // done: the server decides
	if pinnedOf(l, aID) {
		t.Fatal("finished change still forced")
	}
}

// A pending mute survives an EventChatMuted echo with the old value; a
// failed newest change re-applies the older pending one.
func TestChatListPendingMuteAndFailedNewest(t *testing.T) {
	l := newChatList()
	l.set(testChats())
	until := chatT0.Add(8 * time.Hour)
	l.beginOp(aID, fieldMute, func() { l.setMute(aID, true, until) }, func() { l.setMute(aID, false, time.Time{}) })
	l.apply(model.Event{Type: model.EventChatMuted, ChatID: aID, Muted: false})
	if c, _ := l.chat(aID); !c.Muted || !c.MutedUntil.Equal(until) {
		t.Fatalf("pending mute lost: %+v", c)
	}

	s1 := l.beginOp(aID, fieldPin, func() { l.setPinned(aID, true, chatT0) }, func() { l.setPinned(aID, false, time.Time{}) })
	s2 := l.beginOp(aID, fieldPin, func() { l.setPinned(aID, false, time.Time{}) }, func() {})
	l.endOp(aID, fieldPin, s2, true)
	l.set(testChats())
	if !pinnedOf(l, aID) {
		t.Fatal("older pending pin not re-applied after the newest failed")
	}
	l.endOp(aID, fieldPin, s1, false)
}

func TestChatListMuteExpiry(t *testing.T) {
	now := chatT0
	chats := testChats()
	chats[0].Muted, chats[0].MutedUntil = true, now.Add(time.Hour)    // a: timed
	chats[1].Muted, chats[1].MutedUntil = true, now.Add(time.Minute)  // b: soonest
	chats[2].Muted = true                                             // p: forever
	chats[3].Muted, chats[3].MutedUntil = true, now.Add(-time.Second) // g: already over
	l := newChatList()
	l.set(chats)
	l.diff()

	at, ok := l.nextMuteExpiry(now)
	if !ok || !at.Equal(now.Add(time.Minute)) {
		t.Fatalf("next = %v %v", at, ok)
	}
	if !l.expireMutes(now) { // g ended already
		t.Fatal("ended mute not cleared")
	}
	if c, _ := l.chat("g@g.us"); c.Muted || !c.MutedUntil.IsZero() {
		t.Fatalf("g = %+v", c)
	}
	if sp := l.diff(); len(sp.added) != 1 || sp.added[0] != "g@g.us" {
		t.Fatalf("expected only g to rebind: %+v", sp)
	}
	if l.expireMutes(now) {
		t.Fatal("nothing else ended")
	}
	later := now.Add(2 * time.Hour)
	if !l.expireMutes(later) {
		t.Fatal("timed mutes not cleared")
	}
	for _, id := range []string{aID, "b@s.whatsapp.net"} {
		if c, _ := l.chat(id); c.Muted {
			t.Fatalf("%s still muted", id)
		}
	}
	if c, _ := l.chat("p@s.whatsapp.net"); !c.Muted {
		t.Fatal("forever mute cleared")
	}
	if _, ok := l.nextMuteExpiry(later); ok {
		t.Fatal("no timed mute left")
	}
}

func TestMuteWaitMillis(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want uint
	}{
		{-time.Hour, 1},
		{0, 1},
		{time.Microsecond, 1},
		{time.Millisecond, 1},
		{1500 * time.Microsecond, 2}, // rounds up: never early
		{8 * time.Hour, uint(8 * time.Hour / time.Millisecond)},
		{30 * 24 * time.Hour, uint(maxMuteWait / time.Millisecond)},
		{1<<63 - 1, uint(maxMuteWait / time.Millisecond)},
	} {
		if got := muteWaitMillis(tc.d); got != tc.want {
			t.Errorf("muteWaitMillis(%v) = %d, want %d", tc.d, got, tc.want)
		}
	}
}
