package store

import (
	"database/sql"
	"strings"
	"testing"
)

func TestSearchMessagesFiltersVisibleTextChatAndDate(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE messages (message_id TEXT, chat_jid TEXT, sender_jid TEXT, is_from_me INTEGER, timestamp INTEGER, text TEXT)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, chat, sender, text string
		isFromMe               int
		timestamp              int64
	}{
		{"newer", "chat-a", "alice", "Hello <b>world</b> &amp; friends", 0, 200},
		{"older", "chat-a", "alice", "hello world", 0, 100},
		{"other-chat", "chat-b", "alice", "hello world", 0, 150},
		{"markup", "chat-a", "bob", `<a href="https://hello-world.example">link</a>`, 0, 175},
		{"media", "chat-a", "bob", "", 0, 160},
		{"own", "chat-a", "old-own-jid", "hello world", 1, 180},
	} {
		if _, err := db.Exec(`INSERT INTO messages VALUES (?, ?, ?, ?, ?, ?)`, row.id, row.chat, row.sender, row.isFromMe, row.timestamp, row.text); err != nil {
			t.Fatal(err)
		}
	}

	messageStore := &MessageStore{db: db}
	results, err := messageStore.SearchMessages("chat-a", "hello world", "alice", 150, 250, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].MessageID != "newer" || results[0].Snippet != "Hello world & friends" {
		t.Fatalf("unexpected text matches: %+v", results)
	}

	results, err = messageStore.SearchMessages("chat-a", "", "", 150, 250, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 || results[0].MessageID != "newer" || results[1].MessageID != "own" || results[2].MessageID != "markup" || results[3].MessageID != "media" {
		t.Fatalf("unexpected date matches: %+v", results)
	}

	results, err = messageStore.SearchMessages("chat-a", "hello-world.example", "", 0, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("matched hidden link markup: %+v", results)
	}
	results, err = messageStore.SearchMessages("chat-a", "", "me", 0, 0, 100)
	if err != nil || len(results) != 1 || results[0].MessageID != "own" {
		t.Fatalf("own messages: results=%+v err=%v", results, err)
	}
	results, err = messageStore.SearchMessages("chat-a", "", "", 0, 160, 100)
	if err != nil || len(results) != 1 || results[0].MessageID != "older" {
		t.Fatalf("through-only date filter: results=%+v err=%v", results, err)
	}
	senders, err := messageStore.ListMessageSenders("chat-a")
	if err != nil || len(senders) != 3 || senders[0] != "alice" || senders[1] != "me" || senders[2] != "bob" {
		t.Fatalf("senders: %v err=%v", senders, err)
	}
}

func TestSearchSnippetUsesUnicodeCharacterOffsets(t *testing.T) {
	for _, prefix := range []string{"Ⱥ", "K", "İ"} {
		plain := strings.Repeat(prefix, 300) + " needle"
		snippet := searchSnippet(plain, "needle")
		if !strings.Contains(snippet, "needle") {
			t.Fatalf("snippet lost match after %q: %q", prefix, snippet)
		}
	}
}

func TestVisibleMessageTextSeparatesListItems(t *testing.T) {
	if got := visibleMessageText("<ul><li>apple</li><li>banana</li></ul>"); got != "apple banana" {
		t.Fatalf("list items joined: %q", got)
	}
}

func TestSearchMessagesIncludesSenderAliases(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE messages (message_id TEXT, chat_jid TEXT, sender_jid TEXT, is_from_me INTEGER, timestamp INTEGER, text TEXT)`); err != nil {
		t.Fatal(err)
	}
	for i, sender := range []string{"12345@s.whatsapp.net", "12345:7@s.whatsapp.net", "98765@lid"} {
		if _, err := db.Exec(`INSERT INTO messages VALUES (?, 'chat', ?, 0, ?, 'hello')`, string(rune('a'+i)), sender, i); err != nil {
			t.Fatal(err)
		}
	}
	ms := &MessageStore{db: db}
	results, err := ms.SearchMessages("chat", "hello", "12345@s.whatsapp.net", 0, 0, 100, "12345:7@s.whatsapp.net", "98765@lid")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Fatalf("expected all aliases, got %+v", results)
	}
}
