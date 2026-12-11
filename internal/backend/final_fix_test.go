package backend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// I1: a history edit whose target is older than our history is stored as
// the message itself (under the target ID, edited), bare or wrapped.
func TestHistoryEditOfUnstoredTargetIsStored(t *testing.T) {
	b, _ := newTestBackend(t)
	bare := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("gone1"), EditedMessage: text("bare *edit*")}}
	wrapped := &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key: mkey("gone2"), EditedMessage: text("wrapped edit")}}}}
	// Two edits of one unstored message: the newer text wins.
	first := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("gone3"), EditedMessage: text("first")}}
	second := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("gone3"), EditedMessage: text("second")}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("e1", dm, false, t0.Unix(), bare),
			webMsg("e2", dm, false, t0.Unix()+1, wrapped),
			webMsg("e4", dm, false, t0.Unix()+4, second),
			webMsg("e3", dm, false, t0.Unix()+3, first),
		}}},
	}})
	if m := mustMsg(t, b, dm, "gone1"); m.Text != "bare edit" || !m.Edited || len(m.Entities) != 1 || m.Deleted {
		t.Fatalf("bare edit-only entry: %+v", m)
	}
	if m := mustMsg(t, b, dm, "gone2"); m.Text != "wrapped edit" || !m.Edited {
		t.Fatalf("wrapped edit-only entry: %+v", m)
	}
	if m := mustMsg(t, b, dm, "gone3"); m.Text != "second" || !m.Edited {
		t.Fatalf("second edit lost: %+v", m)
	}
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		if ok, _ := b.st().HasMessage(dm, id); ok {
			t.Fatalf("edit envelope %s stored as a row", id)
		}
	}
	evs := drain(b)
	if len(ofType(evs, model.EventChatListRefresh)) != 1 || len(ofType(evs, model.EventNewMessage)) != 0 {
		t.Fatalf("events %+v", evs)
	}
	if c := mustChat(t, b, dm); c.Unread != 0 {
		t.Fatalf("history edit counted unread: %d", c.Unread)
	}
}

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// I3: a fresh install creates private dirs (0700) and databases (0600),
// including the WAL companions SQLite creates next to them.
func TestNewCreatesPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	cfg, cache := filepath.Join(dir, "config"), filepath.Join(dir, "cache")
	b, err := New(Options{ConfigDir: cfg, CacheDir: cache, Log: waLog.Noop})
	if err != nil {
		t.Fatal(err)
	}
	// Write something so the data database has a WAL.
	if err := b.st().SaveMessage(model.Message{ChatID: dm, ID: "m", SenderID: dm, At: t0}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{cfg, cache} {
		if m := modeOf(t, d); m != 0o700 {
			t.Errorf("%s mode %o, want 700", d, m)
		}
	}
	checkDBs := func() {
		t.Helper()
		for _, db := range []string{"session.db", "data.db"} {
			for _, suffix := range []string{"", "-wal", "-shm"} {
				p := filepath.Join(cfg, db+suffix)
				if _, err := os.Stat(p); err != nil {
					if suffix == "" {
						t.Errorf("%s missing", p)
					}
					continue
				}
				if m := modeOf(t, p); m != 0o600 {
					t.Errorf("%s mode %o, want 600", p, m)
				}
			}
		}
	}
	checkDBs()
	if _, err := os.Stat(filepath.Join(cfg, "data.db-wal")); err != nil {
		t.Errorf("data.db-wal not created: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	checkDBs()
}

// I3: broader modes left by an older version are tightened on open.
func TestNewTightensExistingPermissions(t *testing.T) {
	dir := t.TempDir()
	cfg, cache := filepath.Join(dir, "config"), filepath.Join(dir, "cache")
	for _, d := range []string{cfg, cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A previous run's databases, world-readable.
	b, err := New(Options{ConfigDir: cfg, CacheDir: cache, Log: waLog.Noop})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"session.db", "data.db"} {
		if err := os.Chmod(filepath.Join(cfg, f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, "data.db-shm"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(cfg, "data.db-shm"), 0o666); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{cfg, cache} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b, err = New(Options{ConfigDir: cfg, CacheDir: cache, Log: waLog.Noop})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	for _, d := range []string{cfg, cache} {
		if m := modeOf(t, d); m != 0o700 {
			t.Errorf("%s mode %o, want 700", d, m)
		}
	}
	for _, f := range []string{"session.db", "data.db", "data.db-shm"} {
		if m := modeOf(t, filepath.Join(cfg, f)); m != 0o600 {
			t.Errorf("%s mode %o, want 600", f, m)
		}
	}
}

// I3: a config path that cannot be secured fails New.
func TestNewFailsWhenDatabaseCannotBeCreated(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	if err := os.MkdirAll(filepath.Join(cfg, "data.db"), 0o700); err != nil { // a directory in the way
		t.Fatal(err)
	}
	if _, err := New(Options{ConfigDir: cfg, CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop}); err == nil {
		t.Fatal("New succeeded with a directory as data.db")
	}
}

// M1: Close does not wait for a dial in progress: it cancels it.
func TestCloseCancelsConnect(t *testing.T) {
	for _, paired := range []bool{true, false} {
		var b *Backend
		if paired {
			b = newPairedOffline(t)
		} else {
			b, _ = newTestBackend(t)
		}
		fl := &fakeLogin{waClient: b.client(), block: true, dialing: make(chan struct{})}
		setClient(b, fl)
		loginErr := make(chan error, 1)
		go func() { loginErr <- b.Login(context.Background()) }()
		<-fl.dialing
		closed := make(chan error, 1)
		go func() { closed <- b.Close() }()
		select {
		case err := <-closed:
			if err != nil {
				t.Fatalf("paired=%v: Close: %v", paired, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("paired=%v: Close hung behind Connect", paired)
		}
		select {
		case err := <-loginErr:
			// Paired, Login returns at once and the background dial is
			// what Close cancels; unpaired, Login itself was dialling.
			if (err == nil) != paired {
				t.Fatalf("paired=%v: Login after Close: %v", paired, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("paired=%v: Login never returned", paired)
		}
	}
}

const bad = "Al\xffice\xc3" // invalid UTF-8 from a remote peer

func isClean(t *testing.T, what, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Errorf("%s not valid UTF-8: %q", what, s)
	}
	if !strings.Contains(s, "�") {
		t.Errorf("%s lost the replacement character: %q", what, s)
	}
}

// M3: remote strings are valid UTF-8 once inside the backend.
func TestRemoteStringsSanitized(t *testing.T) {
	in := info(dm, dm, false)
	in.PushName = bad
	c := convert(in, &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String(bad + ".pdf")}}, nil)
	isClean(t, "sender name", c.msg.SenderName)
	isClean(t, "file name", c.msg.FileName)
	isClean(t, "media file name", c.media.FileName)

	c = convert(info(dm, dm, false), &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{
		Name: proto.String(bad), Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String(bad)}}}}, nil)
	isClean(t, "poll text", c.msg.Text)
	isClean(t, "poll name", c.poll.Name)
	isClean(t, "poll option", c.poll.Options[0])

	c = convert(info(dm, dm, false), &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("see https://x.example"), MatchedText: proto.String("https://x.example"),
		Title: proto.String(bad), Description: proto.String(bad)}}, nil)
	if c.preview == nil {
		t.Fatal("no preview")
	}
	isClean(t, "preview title", c.preview.Title)
	isClean(t, "preview description", c.preview.Description)

	for _, ci := range []types.ContactInfo{{FullName: bad}, {FirstName: bad}, {PushName: bad}, {BusinessName: bad}} {
		isClean(t, "contact name", contactName(ci))
	}

	b, _ := newTestBackend(t)
	b.contacts = fakeContacts{"777@s.whatsapp.net": {FullName: bad, FirstName: bad, PushName: bad}}
	ct := b.contactFor(jid("777@s.whatsapp.net"))
	isClean(t, "contact full name", ct.FullName)
	isClean(t, "contact first name", ct.FirstName)
	isClean(t, "contact push name", ct.PushName)

	// Group names from group info and from history sync.
	b.storeGroup("1-2@g.us", bad, types.EmptyJID, false, false)
	isClean(t, "group name", mustChat(t, b, "1-2@g.us").Name)
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType:      waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(group), Name: proto.String(bad)}},
	}})
	isClean(t, "history group name", mustChat(t, b, group).Name)

	// A live message: the stored row and the event carry valid text.
	in = info(dm, dm, false)
	in.ID, in.PushName = "u1", bad
	b.handleEvent(&events.Message{Info: in, Message: text("hi")})
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
	isClean(t, "event sender name", evs[0].Message.SenderName)
}
