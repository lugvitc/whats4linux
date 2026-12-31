package store

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestStartupQueriesUseIndexes(t *testing.T) {
	s := newTestStore(t)
	// Explain the same statements used by the store, including their bindings.
	check := func(query, index string, args ...any) {
		t.Helper()
		if p := planOf(t, s, query, args...); !strings.Contains(p, index) {
			t.Errorf("missing %s in plan for %s:\n%s", index, query, p)
		}
	}
	check(markInterruptedSQL, "messages_pending_send", model.StatusUnconfirmed)
	check(lidParticipantsSQL, "messages_lid_sender")
	check(lidParticipantsSQL, "messages_reply_sender")
	check(rewriteReplySenderSQL, "messages_reply_sender", "1@lid", "2@s.whatsapp.net")
	check(lastEntitiesSQL("", true), "SEARCH e USING PRIMARY KEY")
}

func TestUpgradeStartupIndexes(t *testing.T) {
	for _, version := range []int{16, 17} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "data.db")
			db := openRaw(t, path)
			if _, err := db.Exec(v1Fixture(t)); err != nil {
				t.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := migrate(tx, 1, version); err != nil {
				t.Fatal(err)
			}
			if version == 17 {
				// Reproduce the first PR builds that also indexed every seq.
				if _, err := tx.Exec("CREATE INDEX messages_max_seq ON messages(seq)"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := tx.Exec(fmt.Sprintf("UPDATE messages SET seq=42; PRAGMA user_version=%d", version)); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}

			// Fail the last DDL statement, after seeding the counter.
			if _, err := db.Exec("CREATE TABLE messages_lid_sender (conflict INTEGER)"); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(path); err == nil {
				s.Close()
				t.Fatal("upgrade succeeded with a conflicting table")
			} else if !strings.Contains(err.Error(), "migrate to version 18") {
				t.Fatal(err)
			}
			if userVersion(t, db) != version || len(columns(t, db, "message_sequence")) != 0 {
				t.Fatal("failed upgrade was not rolled back")
			}
			if _, err := db.Exec("DROP TABLE messages_lid_sender"); err != nil {
				t.Fatal(err)
			}
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if n := count(t, s, "SELECT count(*) FROM sqlite_master WHERE name='messages_max_seq'"); n != 0 {
				t.Fatal("full sequence index retained")
			}
			if seq, err := s.SaveMessageSeq(msg("c", "new", 1, "after upgrade")); err != nil || seq != 43 {
				t.Fatalf("sequence %d, want 43: %v", seq, err)
			}
		})
	}
}

func TestArrivalSequenceTransactions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	open := func() *Store {
		t.Helper()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	a, b := open(), open()
	put := func(s *Store, id string, want int64) {
		t.Helper()
		if seq, err := s.SaveMessageSeq(msg("c", id, 1, "sample")); err != nil || seq != want {
			t.Fatalf("save %s: sequence %d, want %d: %v", id, seq, want, err)
		}
	}
	put(a, "one", 1)
	m := msg("c", "two", 1, "two")
	if seq, ok, err := b.SaveMessageIfAbsent(m); err != nil || !ok || seq != 2 {
		t.Fatalf("second writer: %d %v %v", seq, ok, err)
	}
	put(b, "one", 1)
	if _, ok, err := a.SaveMessageIfAbsent(m); ok || err != nil {
		t.Fatalf("duplicate: %v %v", ok, err)
	}

	// Fail a dependent write after inserting the message and advancing the counter.
	mustExec(t, a, `CREATE TRIGGER fail_entity BEFORE INSERT ON message_entities
  BEGIN SELECT RAISE(ABORT,'test rollback'); END`)
	bad := msg("c", "bad", 1, "bold")
	bad.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
	if _, err := a.SaveMessageSeq(bad); err == nil || !strings.Contains(err.Error(), "test rollback") {
		t.Fatalf("expected rollback, got %v", err)
	}
	mustExec(t, a, "DROP TRIGGER fail_entity")
	mustExec(t, a, `INSERT INTO messages(chat_jid,id,sender_jid,ts,from_me,kind) VALUES('c','legacy','s',1,0,0)`)
	put(b, "legacy", 3)
	mustExec(t, a, "DELETE FROM messages WHERE seq=3")
	for _, s := range []*Store{a, b} {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	put(open(), "later", 4)
}

func TestChatKeysAndUnnamedGroups(t *testing.T) {
	s := newTestStore(t)
	mustExec(t, s, `INSERT INTO chats(jid, kind, name, is_parent, archived) VALUES
  ('parent', ?, NULL, 1, 1), ('group', ?, '', 0, 0), ('named', ?, 'Team', 0, 0), ('123@lid', ?, NULL, 0, 0)`,
		model.ChatCommunity, model.ChatGroup, model.ChatGroup, model.ChatDirect)
	// Neither metadata lookup should need preview tables.
	mustExec(t, s, "DROP TABLE message_entities")
	keys, err := s.ChatKeys()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, k := range keys {
		got[k.ID] = k.IsParent
	}
	if !reflect.DeepEqual(got, map[string]bool{"parent": true, "group": false, "named": false, "123@lid": false}) {
		t.Fatalf("keys: %v", got)
	}
	if ids, err := s.UnnamedGroups(); err != nil || !reflect.DeepEqual(ids, []string{"group", "parent"}) {
		t.Fatalf("unnamed groups: %v %v", ids, err)
	}
}

// Both preview strategies must use the same visible message and preserve
// entity order, including when the last stored message is hidden.
func TestPreviewEntitiesAcrossHistorySizes(t *testing.T) {
	s := newTestStore(t)
	current := msg("group", "current", 30, "one two")
	current.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 3}, {Type: textfmt.Bold, Offset: 4, Length: 3}}
	for _, m := range []model.Message{current, hiddenMsg("group", "hidden", 40)} {
		mustSave(t, s, m)
		touch(t, s, m)
	}
	check := func() {
		t.Helper()
		c := chatByID(t, s, "group")
		if c.LastMessage != current.Text || !reflect.DeepEqual(c.LastEntities, current.Entities) {
			t.Fatalf("wrong preview: %q %+v", c.LastMessage, c.LastEntities)
		}
	}
	check()
	for i := range 12 {
		old := msg("group", fmt.Sprint(i), int64(i+1), "old")
		old.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 3}}
		mustSave(t, s, old)
	}
	check()
}
