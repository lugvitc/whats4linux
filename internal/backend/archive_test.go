package backend

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func archiveEvent(chat string, archived bool, at time.Time) *events.Archive {
	return &events.Archive{JID: jid(chat), Timestamp: at, Action: &waSyncAction.ArchiveChatAction{Archived: &archived}}
}

// unarchiveSetting is the phone's "Keep chats archived" switch: on means
// that new messages unarchive chats.
func unarchiveSetting(on bool, at time.Time) *events.UnarchiveChatsSetting {
	return &events.UnarchiveChatsSetting{Timestamp: at, Action: &waSyncAction.UnarchiveChatsSetting{UnarchiveChats: &on}}
}

func wantArchived(t *testing.T, b *Backend, chat string, want bool, why string) {
	t.Helper()
	if got := mustChat(t, b, chat).Archived; got != want {
		t.Fatalf("%s: archived = %v, want %v", why, got, want)
	}
}

func TestAutoUnarchiveOnIncomingMessage(t *testing.T) {
	b, _ := newTestBackend(t)
	at := time.Unix(1700000000, 0)
	b.handleEvent(archiveEvent(dm, true, at))
	b.handleEvent(msgEvent(dm, dm, "unknown", false, at.Add(time.Second), text("unknown")))
	wantArchived(t, b, dm, true, "the setting is unknown")

	b.handleEvent(unarchiveSetting(false, at.Add(time.Second)))
	b.handleEvent(msgEvent(dm, dm, "keep", false, at.Add(2*time.Second), text("keep")))
	wantArchived(t, b, dm, true, "chats are kept archived")

	b.handleEvent(unarchiveSetting(true, at.Add(3*time.Second)))
	wantArchived(t, b, dm, true, "the messages are older than the setting")
	b.handleEvent(msgEvent(dm, dm, "delayed", false, at.Add(-time.Second), text("delayed")))
	wantArchived(t, b, dm, true, "delayed message")
	b.handleEvent(msgEvent(dm, dm, "own", true, at.Add(4*time.Second), text("own")))
	wantArchived(t, b, dm, true, "own message")

	for _, action := range []*waSyncAction.UnarchiveChatsSetting{nil, {}} { // they say nothing
		b.handleEvent(&events.UnarchiveChatsSetting{Timestamp: at.Add(5 * time.Second), Action: action})
	}

	drain(b)
	b.handleEvent(msgEvent(dm, dm, "new", false, at.Add(5*time.Second), text("new")))
	wantArchived(t, b, dm, false, "new message")
	// The message raises the unread count of the row it finds, the update
	// replaces the row: in the other order the message counts twice.
	var got []model.EventType
	for _, ev := range drain(b) {
		if ev.Type == model.EventNewMessage || ev.Type == model.EventChatUpdate {
			got = append(got, ev.Type)
		}
		if ev.Type == model.EventChatUpdate && (ev.Chat.Archived || ev.Chat.Unread != mustChat(t, b, dm).Unread) {
			t.Fatalf("chat update: %+v", ev.Chat)
		}
	}
	if !slices.Equal(got, []model.EventType{model.EventNewMessage, model.EventChatUpdate}) {
		t.Fatalf("events %v, want the message, then the chat", got)
	}
	b.handleEvent(msgEvent(dm, dm, "next", false, at.Add(6*time.Second), text("next")))
	if updates := ofType(drain(b), model.EventChatUpdate); len(updates) != 0 {
		t.Fatalf("a chat outside the archive was updated again: %+v", updates)
	}
}

// A chat a message takes out of the archive notifies like any other.
func TestAutoUnarchiveNotifies(t *testing.T) {
	for _, on := range []bool{true, false} {
		b, rec := newTestBackend(t)
		b.SetWindowFocused(false)
		b.handleEvent(archiveEvent(dm, true, t0))
		b.handleEvent(unarchiveSetting(on, t0))
		b.handleEvent(msgEvent(dm, dm, "m", false, t0.Add(time.Second), text("hi")))
		waitTasks(b)
		if got := rec.count() == 1; got != on {
			t.Fatalf("auto-unarchive %v: notified %v", on, got)
		}
	}
}

// Pairing brings the chats, the archive and the setting in any order. Only
// app state says since when the setting holds.
func TestAutoUnarchivePairing(t *testing.T) {
	for _, since := range []time.Duration{-time.Hour, 2 * time.Second} {
		for _, on := range []bool{true, false} {
			history := syncOf(waHistorySync.HistorySync_INITIAL_BOOTSTRAP,
				conversation(dm, webMsg("newer", dm, false, t0.Unix()+1, text("newer"))),
				conversation(group, webMsg("older", group, false, t0.Unix()-1, text("older"))))
			history.Data.GlobalSettings = &waHistorySync.GlobalSettings{AutoUnarchiveChats: &on}
			evts := []any{history, unarchiveSetting(on, t0.Add(since)), archiveEvent(dm, true, t0), archiveEvent(group, true, t0)}
			for first := range evts {
				b, _ := newTestBackend(t)
				for i := range evts {
					b.handleEvent(evts[(first+i)%len(evts)])
				}
				wantArchived(t, b, dm, !on || since > 0, "message after the archiving")
				wantArchived(t, b, group, true, "message before the archiving")
			}
		}
	}
}

// An account that never changed the setting only has the phone's word at
// pairing: it holds from then on.
func TestAutoUnarchiveFromPairingSnapshot(t *testing.T) {
	for _, tc := range []struct {
		snapshot *bool
		known    []bool // from app state
		want     bool
	}{
		{nil, nil, true}, {proto.Bool(false), nil, true}, {proto.Bool(true), nil, false},
		{proto.Bool(true), []bool{false}, true}, {proto.Bool(false), []bool{true}, false},
	} {
		b, _ := newTestBackend(t)
		b.now = func() time.Time { return t0.Add(time.Hour) } // an hour ahead of the server
		b.handleEvent(msgEvent(group, dm, "now", false, t0, text("now")))
		for _, on := range tc.known {
			b.handleEvent(unarchiveSetting(on, t0.Add(-time.Hour)))
		}
		b.handleEvent(archiveEvent(dm, true, t0.Add(-time.Hour)))
		history := syncOf(waHistorySync.HistorySync_RECENT)
		history.Data.GlobalSettings = &waHistorySync.GlobalSettings{AutoUnarchiveChats: tc.snapshot}
		b.handleEvent(history)
		b.handleEvent(msgEvent(dm, dm, "m", false, t0.Add(time.Second), text("hi")))
		if got := mustChat(t, b, dm).Archived; got != tc.want {
			t.Errorf("snapshot %v, app state %v: archived = %v, want %v", tc.snapshot, tc.known, got, tc.want)
		}
	}
}

// The setting was turned off on the phone while this computer was offline.
// The missed messages arrive before the news.
func TestKeptArchivedSettingArrivesLate(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(unarchiveSetting(true, t0.Add(-time.Hour)))
	b.handleEvent(archiveEvent(dm, true, t0))
	b.handleEvent(msgEvent(dm, dm, "m", false, t0.Add(6*time.Minute), text("hi")))
	drain(b)
	b.handleEvent(unarchiveSetting(false, t0.Add(5*time.Minute)))
	wantArchived(t, b, dm, true, "chats are kept archived since before the message")
	if n := len(ofType(drain(b), model.EventChatListRefresh)); n != 1 {
		t.Fatalf("list refreshes = %d, want 1", n)
	}
}

// Accounts paired before the archive times were kept: the full sync after
// connecting brings them with the setting, and the stored messages decide.
func TestFullSyncSettlesArchiveOfOlderDatabase(t *testing.T) {
	for _, on := range []bool{true, false} {
		b, fk := newPairedFake(t)
		b.handleEvent(msgEvent(dm, dm, "after", false, t0.Add(time.Minute), text("after")))
		b.handleEvent(msgEvent(group, dm, "before", false, t0.Add(-time.Minute), text("before")))
		for _, chat := range []string{dm, group} {
			b.handleEvent(archiveEvent(chat, true, t0.Add(time.Minute))) // as migrated: covers what is stored
		}
		fk.fetchAppState = func(_ context.Context, name appstate.WAPatchName) error {
			if name == appstate.WAPatchRegularLow {
				for _, evt := range []any{archiveEvent(dm, true, t0), unarchiveSetting(on, t0.Add(-time.Hour)), archiveEvent(group, true, t0)} {
					b.handleEvent(evt)
				}
			}
			return nil
		}
		for range 2 { // every connect repeats it
			fk.emit(&events.Connected{})
			waitTasks(b)
			wantArchived(t, b, dm, !on, "message after the archiving")
			wantArchived(t, b, group, true, "message before the archiving")
		}
	}
}

// Turning the setting on from the phone reaches the chat list at once.
func TestUnarchiveSettingRefreshesTheList(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "m", false, t0.Add(time.Minute), text("hi")))
	b.handleEvent(archiveEvent(dm, true, t0))
	drain(b)
	b.handleEvent(unarchiveSetting(true, t0))
	wantArchived(t, b, dm, false, "setting")
	if n := len(ofType(drain(b), model.EventChatListRefresh)); n != 1 {
		t.Fatalf("list refreshes = %d, want 1", n)
	}
	b.handleEvent(unarchiveSetting(true, t0))
	if n := len(ofType(drain(b), model.EventChatListRefresh)); n != 0 {
		t.Fatalf("nothing moved, yet %d list refreshes", n)
	}
}

// Archiving here covers what the chat shows, however wrong the computer's
// clock is, and a later decision on the phone wins over it.
func TestArchiveHereWithWrongClock(t *testing.T) {
	for name, off := range map[string]time.Duration{"behind": -time.Hour, "ahead": time.Hour, "right": 0} {
		for _, known := range []bool{true, false} { // the server's time; unknown after a restart
			b, fk := newPairedFake(t)
			pl := &patchLog{}
			fk.sendAppState = pl.send
			b.now = func() time.Time { return t0.Add(off) }
			b.handleEvent(unarchiveSetting(true, t0.Add(-time.Hour)))
			if known {
				b.handleEvent(msgEvent(dm, dm, "before", false, t0, text("before")))
			} else {
				m := model.Message{ID: "before", ChatID: dm, SenderID: dm, At: t0, Text: "before"}
				if err := errors.Join(b.st().SaveMessage(m), b.st().TouchChat(dm, m.ID, m.At, true)); err != nil {
					t.Fatal(err)
				}
			}
			toggle := func(archived bool) appstate.PatchInfo {
				t.Helper()
				if err := b.ToggleChatArchive(context.Background(), dm, archived); err != nil {
					t.Fatal(err)
				}
				wantArchived(t, b, dm, archived, name+": done here")
				waitTasks(b)
				sent := pl.all()
				p := sent[len(sent)-1]
				if act := p.Mutations[0].Value.GetArchiveChatAction(); act.GetArchived() != archived || p.Timestamp.Before(t0) ||
					act.GetMessageRange().GetLastMessageTimestamp() != p.Timestamp.Unix() {
					t.Fatalf("%s: patch %+v", name, p)
				}
				return p
			}
			p := toggle(true)
			if known && !p.Timestamp.Equal(t0) {
				t.Fatalf("%s: stamped %v, the server's time is %v", name, p.Timestamp, t0)
			}
			if known || off <= 0 { // else its time comes only with the next message
				b.handleEvent(msgEvent(dm, dm, "after", false, t0.Add(time.Second), text("after")))
				wantArchived(t, b, dm, false, name+": message after the archiving")
				toggle(true)
			}
			phone := archiveEvent(dm, false, t0.Add(10*time.Minute))
			for range 2 { // and the full sync
				b.handleEvent(phone)
				wantArchived(t, b, dm, false, name+": unarchived on the phone")
			}
			b.handleEvent(archiveEvent(dm, true, t0.Add(20*time.Minute)))
			wantArchived(t, b, dm, true, name+": archived on the phone")
			toggle(false)
		}
	}
}

// Another device with a slow clock archives: the event says which messages
// that covers.
func TestArchiveEventCoversItsMessages(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(unarchiveSetting(true, t0.Add(-time.Hour)))
	b.handleEvent(msgEvent(dm, dm, "seen", false, t0, text("seen")))
	evt := archiveEvent(dm, true, t0.Add(-5*time.Minute))
	evt.Action.MessageRange = &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: proto.Int64(t0.Unix())}
	b.handleEvent(evt)
	wantArchived(t, b, dm, true, "archived after the message")
	b.handleEvent(msgEvent(dm, dm, "new", false, t0.Add(time.Second), text("new")))
	wantArchived(t, b, dm, false, "message after the archiving")
}

// Archived offline, then a message: the change sent on reconnecting
// carries the time it was made, so the message still wins.
func TestQueuedArchiveKeepsItsTime(t *testing.T) {
	b, fk := newPairedFake(t)
	pl := &patchLog{}
	fk.sendAppState = pl.send
	fk.setConnected(false)
	now := t0
	b.now = func() time.Time { return now }
	b.handleEvent(unarchiveSetting(true, t0.Add(-time.Hour)))
	if err := b.ToggleChatArchive(context.Background(), dm, true); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(10 * time.Minute)
	b.handleEvent(msgEvent(dm, dm, "missed", false, t0.Add(5*time.Minute), text("missed")))
	wantArchived(t, b, dm, false, "message after the archiving")
	b.reapplyQueued()
	wantArchived(t, b, dm, false, "the queued change was applied again")

	fk.fetchAppState = func(context.Context, appstate.WAPatchName) error {
		for _, p := range pl.all() { // the server repeats what it was sent
			b.handleEvent(archiveEvent(dm, p.Mutations[0].Value.GetArchiveChatAction().GetArchived(), p.Timestamp))
		}
		return nil
	}
	fk.setConnected(true)
	fk.emit(&events.Connected{})
	waitTasks(b)
	if sent := pl.all(); len(sent) != 1 || !sent[0].Timestamp.Equal(t0) {
		t.Fatalf("patches %+v, want one made at %v", sent, t0)
	}
	wantArchived(t, b, dm, false, "the full sync brought the change back")
}

// A message under the chat's LID and the archiving of its number end up in
// one chat; the rule holds there too.
func TestAutoUnarchiveAfterLIDMerge(t *testing.T) {
	b, _ := newTestBackend(t)
	const unknownLID, number = "222@lid", "888@s.whatsapp.net"
	b.handleEvent(unarchiveSetting(true, t0))
	b.handleEvent(msgEvent(unknownLID, unknownLID, "m", false, t0.Add(time.Minute), text("hi")))
	b.handleEvent(archiveEvent(number, true, t0))
	if err := b.st().MergeChat(unknownLID, number); err != nil {
		t.Fatal(err)
	}
	wantArchived(t, b, number, false, "merged")
}

// Archived here offline, unarchived on the phone meanwhile: the change goes
// out on reconnecting, so the server and this computer agree again.
func TestQueuedArchiveMatchesTheServer(t *testing.T) {
	b, fk := newPairedFake(t)
	server := archiveEvent(dm, false, t0.Add(time.Minute))
	fk.sendAppState = func(_ context.Context, p appstate.PatchInfo) error {
		server = archiveEvent(dm, p.Mutations[0].Value.GetArchiveChatAction().GetArchived(), p.Timestamp)
		return nil
	}
	fk.fetchAppState = func(context.Context, appstate.WAPatchName) error {
		b.handleEvent(server)
		return nil
	}
	fk.setConnected(false)
	b.now = func() time.Time { return t0 }
	if err := b.ToggleChatArchive(context.Background(), dm, true); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(server)
	wantArchived(t, b, dm, false, "unarchived on the phone")
	fk.setConnected(true)
	fk.emit(&events.Connected{})
	waitTasks(b)
	wantArchived(t, b, dm, server.Action.GetArchived(), "after reconnecting")
}
