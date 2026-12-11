package store

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/query"
)

func TestMessageIDsAfterUsesTimestampAndIDCursor(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE messages (message_id TEXT, chat_jid TEXT, timestamp INTEGER)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, chat string
		ts       int64
	}{
		{"a", "chat", 100}, {"b", "chat", 100}, {"c", "chat", 100},
		{"d", "chat", 101}, {"other", "other-chat", 101},
	} {
		if _, err := db.Exec(`INSERT INTO messages VALUES (?, ?, ?)`, row.id, row.chat, row.ts); err != nil {
			t.Fatal(err)
		}
	}

	ms := &MessageStore{db: db}
	ids, more, err := ms.getMessageIDsAfter("chat", 100, "a", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "b" || ids[1] != "c" || !more {
		t.Fatalf("first page: ids=%v more=%v", ids, more)
	}
	ids, more, err = ms.getMessageIDsAfter("chat", 100, "c", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "d" || more {
		t.Fatalf("second page: ids=%v more=%v", ids, more)
	}
}

func TestMessageWindowLoadsTargetWithoutPagingFromLatest(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		query.CreateMessagesTable,
		query.CreateMessageMediaTable,
		query.CreateLinkPreviewsTable,
		query.CreateReactionsTable,
		query.CreatePollsTable,
		query.CreatePollVotesTable,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 200; i++ {
		id := fmt.Sprintf("id-%03d", i)
		if _, err := db.Exec(`INSERT INTO messages (message_id, chat_jid, sender_jid, timestamp, is_from_me, text) VALUES (?, 'chat', 'sender', 100, 0, ?)`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	ms := &MessageStore{
		db:            db,
		writeCh:       make(chan writeRequest, 1),
		writerDone:    make(chan struct{}),
		reactionCache: misc.NewNMap[string, string, []string](),
	}
	go ms.runWriter()
	defer ms.Close()

	window, err := ms.GetMessageWindow("chat", "id-100", 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(window.Messages) != 51 {
		t.Fatalf("expected 51 messages around target, got %d", len(window.Messages))
	}
	if window.Messages[0].Info.ID != "id-075" || window.Messages[25].Info.ID != "id-100" || window.Messages[50].Info.ID != "id-125" {
		t.Fatalf("unexpected search window around target: first=%s middle=%s last=%s count=%d", window.Messages[0].Info.ID, window.Messages[25].Info.ID, window.Messages[50].Info.ID, len(window.Messages))
	}
	if !window.HasOlder || !window.HasNewer {
		t.Fatalf("expected older and newer pages: %+v", window)
	}
}
