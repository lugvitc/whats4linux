package store

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// v3Fixture builds a version 3 database at path (v2 fixture plus step 3)
// with a marked-unread chat.
func v3Fixture(t *testing.T, path string) {
	t.Helper()
	v2Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(migrations[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE chats SET marked_unread = 1 WHERE jid = 'g@g.us'; PRAGMA user_version = 3;`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateFromV3(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v3Fixture(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v3: %v", err)
	}
	defer s.Close()
	checkV3(t, s.db)
	c, err := s.Chat("g@g.us")
	if err != nil || c.Name != "Group" || !c.MarkedUnread {
		t.Fatalf("chat after upgrade %+v %v", c, err)
	}
	if m, err := s.Message("g@g.us", "old"); err != nil || m.Text != "kept across upgrade" || m.ReplyToText != "snippet" {
		t.Fatalf("message after upgrade %+v %v", m, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts`); n != 6 {
		t.Fatalf("receipts after upgrade %d", n)
	}
	if timer, since, err := s.ChatEphemeral("g@g.us"); err != nil || timer != 0 || since != 0 {
		t.Fatalf("default timer %d %d %v", timer, since, err)
	}
}

func TestMigrateV4FailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v3Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(`ALTER TABLE chats ADD COLUMN ephemeral_since INTEGER`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migrate to version 4") {
		t.Fatalf("Open = %v, want a v4 migration error", err)
	}
	raw = openRaw(t, path)
	defer raw.Close()
	if v := userVersion(t, raw); v != 3 {
		t.Fatalf("user_version after failed migration = %d, want 3", v)
	}
	if c := columns(t, raw, "chats"); c["ephemeral_timer"] != "" {
		t.Fatalf("partial migration left ephemeral_timer: %v", c)
	}
}

func TestChatEphemeralOrdering(t *testing.T) {
	s := newTestStore(t)
	const dm = "1@s.whatsapp.net"
	if timer, since, err := s.ChatEphemeral(dm); err != nil || timer != 0 || since != 0 {
		t.Fatalf("unknown chat %d %d %v", timer, since, err)
	}
	steps := []struct {
		timer   uint32
		since   int64
		changed bool
		want    uint32
	}{
		{86400, 100, true, 86400},
		{604800, 50, false, 86400}, // older: ignored
		{86400, 100, false, 86400}, // same setting replayed
		{0, 100, true, 0},          // equal time: replaces
		{7776000, 200, true, 7776000},
		{7776000, 300, false, 7776000}, // newer time, same value
		{0, -5, false, 7776000},        // negative counts as 0: older
	}
	for i, st := range steps {
		changed, err := s.SetChatEphemeral(dm, st.timer, st.since)
		if err != nil || changed != st.changed {
			t.Fatalf("step %d: changed %v err %v", i, changed, err)
		}
		if timer, _, _ := s.ChatEphemeral(dm); timer != st.want {
			t.Fatalf("step %d: timer %d, want %d", i, timer, st.want)
		}
	}
	if _, since, _ := s.ChatEphemeral(dm); since != 300 {
		t.Fatalf("since %d", since)
	}
	// Rows are created with the right kind; a huge timer round-trips.
	if _, err := s.SetChatEphemeral("2-2@g.us", 1<<32-1, 1); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Chat("2-2@g.us"); err != nil || c.Kind != model.ChatGroup {
		t.Fatalf("group row %+v %v", c, err)
	}
	if timer, _, _ := s.ChatEphemeral("2-2@g.us"); timer != 1<<32-1 {
		t.Fatalf("max timer %d", timer)
	}
	mustExec(t, s, `UPDATE chats SET ephemeral_timer = -1 WHERE jid = '2-2@g.us'`)
	if timer, _, _ := s.ChatEphemeral("2-2@g.us"); timer != 0 {
		t.Fatalf("corrupt negative timer read as %d", timer)
	}
	if c, err := s.Chat("3@s.whatsapp.net"); err == nil {
		t.Fatalf("read created a row %+v", c)
	}
	if _, _, err := s.ChatEphemeral(""); err == nil {
		t.Fatal("empty JID read")
	}
	if _, err := s.SetChatEphemeral("", 1, 1); err == nil {
		t.Fatal("empty JID write")
	}
}

func TestChatEphemeralConcurrent(t *testing.T) {
	s := newTestStore(t)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.SetChatEphemeral("c@s.whatsapp.net", uint32(i), int64(i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if timer, since, _ := s.ChatEphemeral("c@s.whatsapp.net"); timer != 49 || since != 49 {
		t.Fatalf("newest lost: %d %d", timer, since)
	}
}

func TestChatEphemeralPersistsAndClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetChatEphemeral("p@s.whatsapp.net", 604800, 42); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := s.SetChatEphemeral("p@s.whatsapp.net", 0, 43); !errors.Is(err, ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
	if _, _, err := s.ChatEphemeral("p@s.whatsapp.net"); err == nil {
		t.Fatal("read after close")
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if timer, since, err := s2.ChatEphemeral("p@s.whatsapp.net"); err != nil || timer != 604800 || since != 42 {
		t.Fatalf("after reopen %d %d %v", timer, since, err)
	}
}

func TestMergeChatKeepsNewerEphemeral(t *testing.T) {
	s := newTestStore(t)
	const lid, pn = "111@lid", "999@s.whatsapp.net"
	set := func(j string, timer uint32, since int64) {
		t.Helper()
		if _, err := s.SetChatEphemeral(j, timer, since); err != nil {
			t.Fatal(err)
		}
	}
	// LID newer: wins.
	set(lid, 86400, 20)
	set(pn, 604800, 10)
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if timer, since, _ := s.ChatEphemeral(pn); timer != 86400 || since != 20 {
		t.Fatalf("newer LID setting lost: %d %d", timer, since)
	}
	// PN newer (and ties): PN kept.
	set(lid, 0, 20)
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if timer, _, _ := s.ChatEphemeral(pn); timer != 86400 {
		t.Fatalf("tie overwrote the PN setting: %d", timer)
	}
	// No PN row: the LID row (with its setting) is renamed.
	set("222@lid", 7776000, 5)
	if err := s.MergeChat("222@lid", "333@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if timer, since, _ := s.ChatEphemeral("333@s.whatsapp.net"); timer != 7776000 || since != 5 {
		t.Fatalf("renamed row %d %d", timer, since)
	}
}

func TestSetChatEphemeralTxErrors(t *testing.T) {
	s := newTestStore(t)
	mustExec(t, s, `CREATE TRIGGER refuse BEFORE INSERT ON chats WHEN NEW.jid = 'refused@s.whatsapp.net'
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	mustExec(t, s, `CREATE TRIGGER vanish AFTER INSERT ON chats WHEN NEW.jid = 'gone@s.whatsapp.net'
		BEGIN DELETE FROM chats WHERE jid = NEW.jid; END`)
	for _, j := range []string{"refused@s.whatsapp.net", "gone@s.whatsapp.net"} {
		if changed, err := s.SetChatEphemeral(j, 1, 1); err == nil || changed {
			t.Errorf("%s: changed %v err %v", j, changed, err)
		}
	}
}

// An untimed snapshot value fills only an unknown setting; it never
// replaces a timed one or an untimed live one (since 0 ties).
func TestFillChatEphemeral(t *testing.T) {
	s := newTestStore(t)
	const dm = "5@s.whatsapp.net"
	if changed, err := s.FillChatEphemeral(dm, 0); err != nil || changed {
		t.Fatalf("zero fill %v %v", changed, err)
	}
	if _, err := s.Chat(dm); err == nil {
		t.Fatal("zero fill created a row")
	}
	if changed, err := s.FillChatEphemeral(dm, 86400); err != nil || !changed {
		t.Fatalf("fill unknown %v %v", changed, err)
	}
	if timer, since, _ := s.ChatEphemeral(dm); timer != 86400 || since != 0 {
		t.Fatalf("filled %d %d", timer, since)
	}
	// A live untimed value (since 0) still replaces a filled one...
	if changed, err := s.SetChatEphemeral(dm, 604800, 0); err != nil || !changed {
		t.Fatalf("live untimed %v %v", changed, err)
	}
	// ...but a later snapshot fill does not replace the live one.
	if changed, err := s.FillChatEphemeral(dm, 86400); err != nil || changed {
		t.Fatalf("fill over live %v %v", changed, err)
	}
	if timer, _, _ := s.ChatEphemeral(dm); timer != 604800 {
		t.Fatalf("live untimed overwritten: %d", timer)
	}
	// A timed setting is never filled over, even when it is "off".
	const g = "9-9@g.us"
	if _, err := s.SetChatEphemeral(g, 0, 10); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.FillChatEphemeral(g, 86400); err != nil || changed {
		t.Fatalf("fill over timed off %v %v", changed, err)
	}
	if c, err := s.Chat(g); err != nil || c.Kind != model.ChatGroup {
		t.Fatalf("group row %+v %v", c, err)
	}
	if changed, err := s.FillChatEphemeral("7-7@g.us", 1<<32-1); err != nil || !changed {
		t.Fatalf("new group fill %v %v", changed, err)
	}
	if c, err := s.Chat("7-7@g.us"); err != nil || c.Kind != model.ChatGroup {
		t.Fatalf("filled group row %+v %v", c, err)
	}
	if _, err := s.FillChatEphemeral("", 1); err == nil {
		t.Fatal("empty JID fill")
	}
	_ = s.Close()
	if _, err := s.FillChatEphemeral(dm, 1); !errors.Is(err, ErrClosed) {
		t.Fatalf("fill after close = %v", err)
	}
}
