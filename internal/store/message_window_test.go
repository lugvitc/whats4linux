package store

import (
	"fmt"
	"testing"
)

func TestMessagesAfterUsesTimestampAndIDCursor(t *testing.T) {
	ms := newTestMessageStore(t)
	for _, row := range []struct {
		id, chat string
		ts       int64
	}{
		{"a", "chat", 100}, {"b", "chat", 100}, {"c", "chat", 100},
		{"d", "chat", 101}, {"other", "other-chat", 101},
	} {
		insertTestMessage(t, ms, row.id, row.chat, row.ts, "")
	}

	page, more, err := ms.GetDecodedMessagesAfter("chat", 100, "a", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].Info.ID != "b" || page[1].Info.ID != "c" || !more {
		t.Fatalf("first page: messages=%v more=%v", messageIDs(page), more)
	}
	page, more, err = ms.GetDecodedMessagesAfter("chat", 100, "c", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].Info.ID != "d" || more {
		t.Fatalf("second page: messages=%v more=%v", messageIDs(page), more)
	}
}

func TestMessageWindowLoadsTargetWithoutPagingFromLatest(t *testing.T) {
	ms := newTestMessageStore(t)
	for i := 0; i < 200; i++ {
		id := fmt.Sprintf("id-%03d", i)
		insertTestMessage(t, ms, id, "chat", 100, "")
	}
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

func TestMessageWindowAtZeroTimestampKeepsOlderPaging(t *testing.T) {
	ms := newTestMessageStore(t)
	insertTestMessage(t, ms, "oldest", "chat", 0, "")
	insertTestMessage(t, ms, "newer", "chat", 1, "")
	window, err := ms.GetMessageWindow("chat", "oldest", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(window.Messages) != 2 || window.Messages[0].Info.ID != "oldest" || window.Messages[1].Info.ID != "newer" || !window.HasOlder {
		t.Fatalf("unexpected zero-timestamp window: %+v", window)
	}
	older, err := ms.GetDecodedMessagesPaged("chat", 0, "oldest", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(older) != 0 {
		t.Fatalf("zero-timestamp cursor returned duplicate messages: %v", messageIDs(older))
	}
}
