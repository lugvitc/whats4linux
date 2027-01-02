package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// archiveDay is when the chat of these tests is archived, in seconds.
const archiveDay = 1700000000

func archivedAt(sec int64) time.Time { return time.Unix(archiveDay+sec, 0) }

func mustArchive(t *testing.T, s *Store, jid string, archived bool, at time.Time) {
	t.Helper()
	if err := s.SetArchive(jid, archived, at); err != nil {
		t.Fatal(err)
	}
}

func mustAutoUnarchive(t *testing.T, s *Store, on bool, at time.Time) bool {
	t.Helper()
	moved, err := s.SetAutoUnarchive(on, at)
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

// receive stores a message and lets it unarchive its chat, like the backend.
func receive(t *testing.T, s *Store, m model.Message) bool {
	t.Helper()
	mustSave(t, s, m)
	if err := s.TouchChat(m.ChatID, m.ID, m.At, false); err != nil {
		t.Fatal(err)
	}
	moved, err := s.UnarchiveOnMessage(m.ChatID)
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

func isArchived(t *testing.T, s *Store, jid string) bool {
	t.Helper()
	c, err := s.Chat(jid)
	if err != nil {
		t.Fatal(err)
	}
	return c.Archived
}

// fact is something that reaches us: a message, a decision of the user or
// the setting. Decisions and settings come from the server in their order,
// some of them never, and the latest of each is repeated by every full sync.
type fact struct {
	kind  string
	apply func(*testing.T, *Store)
}

const (
	message  = "message"
	decision = "decision"
	setting  = "setting"
)

func incoming(id string, sec int64) fact {
	return fact{message, func(t *testing.T, s *Store) { receive(t, s, msg(pn, id, archiveDay+sec, id)) }}
}

func own(id string, sec int64) fact {
	return fact{message, func(t *testing.T, s *Store) {
		m := msg(pn, id, archiveDay+sec, id)
		m.FromMe = true
		receive(t, s, m)
	}}
}

func archive(on bool, sec int64) fact {
	return fact{decision, func(t *testing.T, s *Store) { mustArchive(t, s, pn, on, archivedAt(sec)) }}
}

func autoUnarchive(on bool, sec int64) fact {
	return fact{setting, func(t *testing.T, s *Store) { mustAutoUnarchive(t, s, on, archivedAt(sec)) }}
}

// arrivals calls f with every order in which facts can arrive.
func arrivals(facts []fact, f func(order []int)) {
	var next func(order []int)
	next = func(order []int) {
		if len(order) == len(facts) {
			f(order)
			return
		}
	candidates:
		for i := range facts {
			for j := range facts {
				used := slices.Contains(order, j)
				if used && j == i || !used && j < i && facts[j].kind == facts[i].kind && facts[i].kind != message {
					continue candidates
				}
			}
			next(append(slices.Clone(order), i))
		}
	}
	next(nil)
}

func TestArchiveHoldsInAnyOrder(t *testing.T) {
	on := autoUnarchive(true, -100)
	for _, tc := range []struct {
		name  string
		facts []fact
		want  bool
	}{
		{"no message", []fact{archive(true, 0), on}, true},
		{"newer message", []fact{archive(true, 0), on, incoming("m", 1)}, false},
		{"older message", []fact{archive(true, 0), on, incoming("m", -1)}, true},
		{"message in the same second", []fact{archive(true, 0), on, incoming("m", 0)}, true},
		{"older and newer message", []fact{archive(true, 0), on, incoming("a", -1), incoming("b", 1)}, false},
		{"own message", []fact{archive(true, 0), on, own("m", 1)}, true},
		{"never archived", []fact{on, incoming("m", 1)}, false},

		{"setting unknown", []fact{archive(true, 0), incoming("m", 1)}, true},
		{"kept archived", []fact{archive(true, 0), autoUnarchive(false, -100), incoming("m", 1)}, true},
		{"on after the message", []fact{archive(true, 0), autoUnarchive(true, 2), incoming("m", 1)}, true},
		{"on in the message's second", []fact{archive(true, 0), autoUnarchive(true, 1), incoming("m", 1)}, false},
		{"off before the message", []fact{archive(true, 0), on, autoUnarchive(false, 5), incoming("m", 6)}, true},
		{"off in the message's second", []fact{archive(true, 0), on, autoUnarchive(false, 5), incoming("m", 5)}, true},
		{"off after the message", []fact{archive(true, 0), on, autoUnarchive(false, 5), incoming("m", 4)}, false},
		{"off between two messages", []fact{archive(true, 0), on, autoUnarchive(false, 5), incoming("a", 4), incoming("b", 6)}, false},
		{"off and on again", []fact{archive(true, 0), on, autoUnarchive(false, 5), autoUnarchive(true, 7), incoming("m", 6)}, true},
		{"off twice, on between them unseen", []fact{archive(true, 0), autoUnarchive(false, 5), autoUnarchive(false, 9), incoming("m", 7)}, true},
		{"on, then off twice", []fact{archive(true, 0), on, autoUnarchive(false, 5), autoUnarchive(false, 9), incoming("m", 7)}, true},
		{"on twice, off between them unseen", []fact{archive(true, 0), on, autoUnarchive(true, 5), incoming("m", 6)}, false},
		{"on by a fast clock, then off", []fact{archive(true, 0), autoUnarchive(true, 5000), autoUnarchive(false, 5), incoming("m", 6)}, true},
		{"off by a fast clock, then on", []fact{archive(true, 0), autoUnarchive(false, 5000), autoUnarchive(true, 5), incoming("m", 6)}, false},

		{"archived again", []fact{archive(true, 0), on, incoming("m", 1), archive(true, 2)}, true},
		{"archived again, then a message", []fact{archive(true, 0), on, incoming("a", 1), archive(true, 2), incoming("b", 3)}, false},
		{"unarchived by hand", []fact{archive(true, 0), on, archive(false, 1)}, false},
		{"unarchived by hand after a message, then off", []fact{archive(true, 0), on, incoming("m", 6), archive(false, 7), autoUnarchive(false, 5)}, false},
		{"archived by a fast clock, then unarchived", []fact{archive(true, 5000), on, archive(false, 1), incoming("m", 2)}, false},
		{"archived after unarchiving by hand", []fact{archive(false, 0), on, archive(true, 1), incoming("m", 0)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orders := 0
			arrivals(tc.facts, func(order []int) {
				orders++
				s := newTestStore(t)
				latest := map[string]fact{}
				for _, i := range order {
					tc.facts[i].apply(t, s)
					latest[tc.facts[i].kind] = tc.facts[i]
				}
				for sync, repeated := range [][]string{nil, {decision, setting}, {setting, decision}} {
					for _, kind := range repeated {
						if f, ok := latest[kind]; ok {
							f.apply(t, s)
						}
					}
					if got := isArchived(t, s, pn); got != tc.want {
						t.Fatalf("order %v, after %d full syncs: archived = %v, want %v", order, sync, got, tc.want)
					}
				}
				_ = s.Close()
			})
			if orders < 2 {
				t.Fatalf("only %d orders tried", orders)
			}
		})
	}
}

// Which messages count is written in SQL; it must agree with the model.
func TestArchiveRuleMessageKinds(t *testing.T) {
	s := newTestStore(t)
	mustAutoUnarchive(t, s, true, archivedAt(-100))
	notices := 0
	for k := model.MessageKind(0); k < 64; k++ {
		for _, deleted := range []bool{false, true} {
			chat := fmt.Sprintf("%d%v@s.whatsapp.net", k, deleted)
			mustArchive(t, s, chat, true, archivedAt(0))
			m := msg(chat, "m", archiveDay+1, "x")
			m.Kind, m.Deleted = k, deleted
			want := !k.IsNotice() && !Hidden(m)
			if !want {
				notices++
			}
			if moved := receive(t, s, m); moved != want || isArchived(t, s, chat) == want {
				t.Errorf("kind %d, deleted %v: moved %v, want %v", k, deleted, moved, want)
			}
		}
	}
	if notices < 7 { // three kinds of notice twice, unsupported once
		t.Fatalf("only %d messages without effect", notices)
	}
}

// The setting moves every chat concerned and no other, both ways, and tells
// whether any moved.
func TestSetAutoUnarchiveMovesAllChats(t *testing.T) {
	s := newTestStore(t)
	for i := range 3 {
		chat := fmt.Sprintf("new%d@s.whatsapp.net", i)
		receive(t, s, msg(chat, "m", archiveDay+1, "x"))
		mustArchive(t, s, chat, true, archivedAt(0))
	}
	receive(t, s, msg("old@s.whatsapp.net", "m", archiveDay-1, "x"))
	receive(t, s, msg("normal@s.whatsapp.net", "m", archiveDay+1, "x"))
	mustArchive(t, s, "old@s.whatsapp.net", true, archivedAt(0))
	mustArchive(t, s, "empty@s.whatsapp.net", true, archivedAt(0))
	for i, step := range []struct {
		on       bool
		at       time.Time
		moved    bool
		archived int
	}{
		{false, archivedAt(-5), false, 5},
		{true, archivedAt(-4), true, 2},
		{true, archivedAt(-4), false, 2},
		{false, archivedAt(2), false, 2}, // the messages came before
		{false, archivedAt(1), true, 5},  // now they did not
		{false, archivedAt(1), false, 5},
		{true, archivedAt(1), true, 2},
		{false, time.Unix(0, 0), true, 5}, // without a time
		{false, time.Unix(0, 0), false, 5},
	} {
		moved := mustAutoUnarchive(t, s, step.on, step.at)
		if n := count(t, s, `SELECT COUNT(*) FROM chats WHERE archived = 1`); n != step.archived || moved != step.moved {
			t.Fatalf("step %d: moved %v, %d archived, want %v, %d", i, moved, n, step.moved, step.archived)
		}
		if isArchived(t, s, "normal@s.whatsapp.net") || !isArchived(t, s, "old@s.whatsapp.net") || !isArchived(t, s, "empty@s.whatsapp.net") {
			t.Fatalf("step %d moved the wrong chats", i)
		}
	}
}

// What the phone says at pairing holds from then on, until app state knows
// better.
func TestSeedAutoUnarchive(t *testing.T) {
	seed := func(s *Store, sec int64) {
		t.Helper()
		if err := s.SeedAutoUnarchive(archivedAt(sec)); err != nil {
			t.Fatal(err)
		}
	}
	s := newTestStore(t)
	mustArchive(t, s, pn, true, archivedAt(0))
	seed(s, 5)
	if receive(t, s, msg(pn, "before", archiveDay+4, "x")) || !receive(t, s, msg(pn, "after", archiveDay+5, "x")) {
		t.Fatal("the seed must count from its time on")
	}
	s = newTestStore(t)
	mustArchive(t, s, pn, true, archivedAt(0))
	mustAutoUnarchive(t, s, false, archivedAt(-1))
	seed(s, 2)
	if receive(t, s, msg(pn, "m", archiveDay+3, "x")) {
		t.Fatal("the seed replaced a known setting")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedAutoUnarchive(archivedAt(0)); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

// A chat that a message took out stays out when the message is deleted or
// disappears, and when chats are kept archived from then on.
func TestUnarchivedChatStaysOut(t *testing.T) {
	s := newTestStore(t)
	mustAutoUnarchive(t, s, true, archivedAt(-100))
	mustArchive(t, s, pn, true, archivedAt(0))
	receive(t, s, msg(pn, "m", archiveDay+1, "x"))
	mustExec(t, s, `DELETE FROM messages`)
	mustAutoUnarchive(t, s, false, archivedAt(5))
	for range 2 { // full syncs
		mustArchive(t, s, pn, true, archivedAt(0))
		if isArchived(t, s, pn) {
			t.Fatal("back in the archive")
		}
	}
	mustArchive(t, s, pn, true, archivedAt(6))
	if !isArchived(t, s, pn) {
		t.Fatal("archiving again did nothing")
	}

	// Of several messages the first took it out.
	s = newTestStore(t)
	mustAutoUnarchive(t, s, true, archivedAt(-100))
	receive(t, s, msg(pn, "a", archiveDay+4, "x"))
	receive(t, s, msg(pn, "b", archiveDay+6, "x"))
	mustArchive(t, s, pn, true, archivedAt(0))
	mustExec(t, s, `DELETE FROM messages`)
	mustAutoUnarchive(t, s, false, archivedAt(5))
	if isArchived(t, s, pn) {
		t.Fatal("a later message counted instead of the first")
	}
}

// A message only touches its own chat.
func TestUnarchiveOnMessageLeavesOtherChats(t *testing.T) {
	s := newTestStore(t)
	mustAutoUnarchive(t, s, true, archivedAt(-100))
	mustArchive(t, s, pn, true, archivedAt(0))
	mustArchive(t, s, lid, true, archivedAt(0))
	mustSave(t, s, msg(lid, "m", archiveDay+1, "x"))
	if !receive(t, s, msg(pn, "m", archiveDay+1, "x")) {
		t.Fatal("not moved")
	}
	if !isArchived(t, s, lid) {
		t.Fatal("another chat moved")
	}
	for _, chat := range []string{pn, "unknown@s.whatsapp.net", ""} {
		if moved, err := s.UnarchiveOnMessage(chat); moved || err != nil {
			t.Fatalf("%q: moved %v, %v", chat, moved, err)
		}
	}
}

// Merging a chat's LID and number rows keeps it archived if either is, by
// the latest archiving and the messages of both.
func TestMergeChatArchive(t *testing.T) {
	type row struct {
		archivedAt, message int64 // seconds; 0: none
	}
	for _, tc := range []struct {
		name    string
		lid, pn row
		deleted bool // the messages were deleted before the merge
		want    bool
	}{
		{"neither", row{0, 1}, row{0, 1}, false, false},
		{"only the LID", row{2, 0}, row{0, 1}, false, true},
		{"only the number", row{0, 1}, row{2, 0}, false, true},
		{"message under the LID", row{0, 5}, row{2, 0}, false, false},
		{"message under the number", row{2, 0}, row{0, 5}, false, false},
		{"message before the later archiving", row{1, 2}, row{3, 0}, false, true},
		{"deleted message before the later archiving", row{1, 2}, row{3, 0}, true, true},
		{"deleted message in the second of the later archiving", row{1, 3}, row{3, 0}, true, true},
		{"deleted message after both", row{1, 5}, row{3, 0}, true, false},
		{"deleted message after both, number", row{3, 0}, row{1, 5}, true, false},
	} {
		s := newTestStore(t)
		mustAutoUnarchive(t, s, true, archivedAt(-100))
		for jid, r := range map[string]row{lid: tc.lid, pn: tc.pn} {
			if r.archivedAt > 0 {
				mustArchive(t, s, jid, true, archivedAt(r.archivedAt))
			}
			if r.message > 0 {
				receive(t, s, msg(jid, jid, archiveDay+r.message, "x"))
			}
		}
		if tc.deleted {
			mustExec(t, s, `DELETE FROM messages`)
		}
		if err := s.MergeChat(lid, pn); err != nil {
			t.Fatal(err)
		}
		if got := isArchived(t, s, pn); got != tc.want {
			t.Errorf("%s: archived = %v, want %v", tc.name, got, tc.want)
		}
		// Later facts find the merged row as if it had always been one.
		if at := max(tc.lid.archivedAt, tc.pn.archivedAt); at > 0 {
			mustArchive(t, s, pn, true, archivedAt(at))
			if got := isArchived(t, s, pn); got != tc.want {
				t.Errorf("%s, after a full sync: archived = %v, want %v", tc.name, got, tc.want)
			}
		}
	}

	// A number without a row takes the LID's.
	s := newTestStore(t)
	mustArchive(t, s, lid, true, archivedAt(1))
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	mustAutoUnarchive(t, s, true, archivedAt(-100))
	if receive(t, s, msg(pn, "a", archiveDay+1, "x")) || !receive(t, s, msg(pn, "b", archiveDay+2, "x")) {
		t.Fatal("the time of the archiving was lost")
	}
}

func TestArchiveFailures(t *testing.T) {
	s := newTestStore(t)
	mustArchive(t, s, pn, true, archivedAt(0))
	if err := s.SetArchive("", true, archivedAt(0)); err == nil {
		t.Error("archived a chat without a JID")
	}
	mustExec(t, s, `DROP TABLE unarchive_period`)
	if moved, err := s.UnarchiveOnMessage(pn); moved || err == nil {
		t.Errorf("UnarchiveOnMessage: %v, %v", moved, err)
	}
	if moved, err := s.SetAutoUnarchive(true, archivedAt(0)); moved || err == nil {
		t.Errorf("SetAutoUnarchive: %v, %v", moved, err)
	}
	if err := s.SetArchive(lid, true, archivedAt(0)); err == nil {
		t.Error("SetArchive ignored the failure")
	}
	if count(t, s, `SELECT COUNT(*) FROM chats WHERE jid = ?`, lid) != 0 {
		t.Error("half a change was kept")
	}
	if err := s.MergeChat(pn, lid); err == nil {
		t.Error("MergeChat ignored the failure")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetArchive(pn, true, archivedAt(0)); !errors.Is(err, ErrClosed) {
		t.Errorf("SetArchive after Close: %v", err)
	}
	if _, err := s.UnarchiveOnMessage(pn); err == nil {
		t.Error("UnarchiveOnMessage after Close succeeded")
	}
}

// Upgrading keeps the archive. The next full sync tells when the chats were
// archived; one it does not know stays until a new message.
func TestUpgradeKeepsArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const unsynced, empty, normal = "unsynced@s.whatsapp.net", "empty@s.whatsapp.net", "normal@s.whatsapp.net"
	for _, chat := range []string{pn, lid, unsynced, normal} {
		receive(t, s, msg(chat, "m", archiveDay+1, "x"))
	}
	for _, chat := range []string{pn, lid, unsynced, empty} {
		mustArchive(t, s, chat, true, archivedAt(0))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw := openRaw(t, path)
	if _, err := raw.Exec(`ALTER TABLE chats DROP COLUMN archive_at; ALTER TABLE chats DROP COLUMN unarchived_at;
		DROP TABLE unarchive_period; PRAGMA user_version = 18`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	archived := func(want map[string]bool) {
		t.Helper()
		for chat, want := range want {
			if got := isArchived(t, s, chat); got != want {
				t.Errorf("%s: archived = %v, want %v", chat, got, want)
			}
		}
	}
	for range 2 { // the second time it is up to date
		if s, err = Open(path); err != nil {
			t.Fatal(err)
		}
		if v := userVersion(t, s.db); v != schemaVersion {
			t.Fatalf("version %d", v)
		}
		archived(map[string]bool{pn: true, lid: true, unsynced: true, empty: true, normal: false})
		if n := count(t, s, `SELECT COUNT(*) FROM chats WHERE archived <> (archive_at > 0) OR unarchived_at <> 0`); n != 0 {
			t.Fatalf("%d rows contradict themselves", n)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustArchive(t, s, pn, true, archivedAt(0))
	mustAutoUnarchive(t, s, true, archivedAt(-1))
	mustArchive(t, s, lid, true, archivedAt(2)) // archived after its message
	archived(map[string]bool{pn: false, lid: true, unsynced: true, empty: true, normal: false})
	for _, chat := range []string{unsynced, empty} {
		if !receive(t, s, msg(chat, "new", archiveDay+3, "x")) {
			t.Errorf("%s: a new message did not take it out", chat)
		}
	}
}
