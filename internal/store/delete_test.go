package store

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func lastID(t *testing.T, s *Store, chat string) string {
	t.Helper()
	var id *string
	if err := s.db.QueryRow(`SELECT last_message_id FROM chats WHERE jid = ?`, chat).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == nil {
		return ""
	}
	return *id
}

func TestDeleteMessages(t *testing.T) {
	s := newTestStore(t)
	const chat = "c@s.whatsapp.net"
	for i, id := range []string{"a", "b", "c", "d"} {
		m := msg(chat, id, int64(100+i), "text "+id)
		m.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, false); err != nil {
			t.Fatal(err)
		}
		addAux(t, s, chat, id)
	}
	// Another chat with the same IDs is untouched.
	mustSave(t, s, msg("o@s.whatsapp.net", "a", 1, "other"))

	got, err := s.DeleteMessages(chat, []string{"b", "zz", "b", "", "a"})
	if err != nil || !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("DeleteMessages = %v, %v", got, err)
	}
	for _, id := range []string{"a", "b"} {
		if ok, _ := s.HasMessage(chat, id); ok {
			t.Errorf("%s still stored", id)
		}
		for _, at := range auxTables {
			if n := childCount(t, s, at.table, at.idCol, chat, id); n != 0 {
				t.Errorf("%s rows of %s left: %d", at.table, id, n)
			}
		}
	}
	for _, at := range auxTables {
		if n := childCount(t, s, at.table, at.idCol, chat, "c"); n == 0 {
			t.Errorf("%s rows of kept message c gone", at.table)
		}
	}
	if ok, _ := s.HasMessage("o@s.whatsapp.net", "a"); !ok {
		t.Fatal("other chat's message deleted")
	}
	// The preview (d) was not deleted: unchanged.
	if id := lastID(t, s, chat); id != "d" {
		t.Fatalf("preview %q, want d", id)
	}
	before, _ := s.Chat(chat)
	// Deleting the preview moves it to the newest remaining message.
	if got, err := s.DeleteMessages(chat, []string{"d"}); err != nil || len(got) != 1 {
		t.Fatalf("delete d: %v %v", got, err)
	}
	after, _ := s.Chat(chat)
	if id := lastID(t, s, chat); id != "c" || after.LastMessage != "text c" {
		t.Fatalf("preview %q (%q), want c", id, after.LastMessage)
	}
	if !after.LastAt.Equal(before.LastAt) {
		t.Fatalf("last activity moved %v -> %v", before.LastAt, after.LastAt)
	}
	// All deleted: no preview, the row stays.
	if got, err := s.DeleteMessages(chat, []string{"c"}); err != nil || len(got) != 1 {
		t.Fatalf("delete c: %v %v", got, err)
	}
	if id := lastID(t, s, chat); id != "" {
		t.Fatalf("preview %q after deleting all", id)
	}
	if c, err := s.Chat(chat); err != nil || c.LastMessage != "" {
		t.Fatalf("chat after deleting all: %+v %v", c, err)
	}
	// Nothing to delete.
	for _, ids := range [][]string{nil, {}, {""}, {"missing"}} {
		if got, err := s.DeleteMessages(chat, ids); err != nil || len(got) != 0 {
			t.Errorf("DeleteMessages(%q) = %v, %v", ids, got, err)
		}
	}
	if _, err := s.DeleteMessages("", []string{"a"}); err == nil {
		t.Fatal("empty chat JID accepted")
	}
	// Unknown chat (no chats row) is fine.
	mustSave(t, s, msg("norow@s.whatsapp.net", "x", 1, "x"))
	if got, err := s.DeleteMessages("norow@s.whatsapp.net", []string{"x"}); err != nil || len(got) != 1 {
		t.Fatalf("chat without row: %v %v", got, err)
	}
}

func TestDeleteMessagesTieOrder(t *testing.T) {
	s := newTestStore(t)
	const chat = "t@s.whatsapp.net"
	// Same second: arrival order (seq) decides the newest remaining.
	for _, id := range []string{"z", "y", "x"} {
		m := msg(chat, id, 50, id)
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DeleteMessages(chat, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if id := lastID(t, s, chat); id != "y" {
		t.Fatalf("preview %q, want y (latest arrival)", id)
	}
}

func TestDeleteMessagesChunked(t *testing.T) {
	s := newTestStore(t)
	const chat = "big@g.us"
	const n = 1200
	ids := make([]string, 0, n+1)
	for i := range n {
		id := fmt.Sprintf("m%04d", i)
		m := msg(chat, id, int64(i+1), id)
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, false); err != nil {
			t.Fatal(err)
		}
		if i%2 == 1 || i == n-1 {
			ids = append(ids, id)
		}
	}
	ids = append(ids, "unknown")
	got, err := s.DeleteMessages(chat, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n/2 || got[0] != "m0001" || got[len(got)-1] != "m1199" {
		t.Fatalf("deleted %d (%v..)", len(got), got[:min(3, len(got))])
	}
	if c := count(t, s, `SELECT COUNT(*) FROM messages WHERE chat_jid = ?`, chat); c != n/2 {
		t.Fatalf("%d left, want %d", c, n/2)
	}
	if id := lastID(t, s, chat); id != "m1198" {
		t.Fatalf("preview %q, want m1198", id)
	}
}

func TestDeleteMessagesClosed(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "a", 1, "a"))
	_ = s.Close()
	if _, err := s.DeleteMessages("c", []string{"a"}); err == nil {
		t.Fatal("closed store deleted")
	}
}

func TestDeleteMessagesUnread(t *testing.T) {
	s := newTestStore(t)
	const chat = "u@s.whatsapp.net"
	add := func(id string, ts int64, fromMe bool, kind model.MessageKind) {
		t.Helper()
		m := msg(chat, id, ts, id)
		m.FromMe, m.Kind = fromMe, kind
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, !fromMe && kind != model.KindUnsupported && kind != model.KindPinNotice); err != nil {
			t.Fatal(err)
		}
	}
	add("read", 1, false, model.KindText) // older than the unread ones
	if err := s.ClearUnread(chat); err != nil {
		t.Fatal(err)
	}
	add("u1", 2, false, model.KindText)
	add("own", 3, true, model.KindText)
	add("notice", 4, false, model.KindPinNotice)
	add("u2", 5, false, model.KindImage)
	add("unsup", 6, false, model.KindUnsupported)
	if c, _ := s.Chat(chat); c.Unread != 2 {
		t.Fatalf("unread %d before", c.Unread)
	}
	// Read, own, notice and unsupported messages leave the count alone.
	res, err := s.DeleteMessagesFull(chat, []string{"read", "own", "notice", "unsup"})
	if err != nil || len(res.Removed) != 4 || res.UnreadDropped != 0 {
		t.Fatalf("non-unread delete %+v %v", res, err)
	}
	if c, _ := s.Chat(chat); c.Unread != 2 {
		t.Fatalf("unread %d after deleting read messages", c.Unread)
	}
	res, err = s.DeleteMessagesFull(chat, []string{"u2"})
	if err != nil || res.UnreadDropped != 1 {
		t.Fatalf("unread delete %+v %v", res, err)
	}
	if c, _ := s.Chat(chat); c.Unread != 1 {
		t.Fatalf("unread %d, want 1", c.Unread)
	}
	// A count larger than the stored messages never goes negative.
	if err := s.SetUnread(chat, 50); err != nil {
		t.Fatal(err)
	}
	if res, _ := s.DeleteMessagesFull(chat, []string{"u1"}); res.UnreadDropped != 1 {
		t.Fatalf("dropped %d", res.UnreadDropped)
	}
	if c, _ := s.Chat(chat); c.Unread != 49 {
		t.Fatalf("unread %d, want 49", c.Unread)
	}
}

func TestDeleteMessagesMediaAndImages(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "data.db"), WithCacheDir(filepath.Join(dir, "cache")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	const chat, other = "m@s.whatsapp.net", "o@s.whatsapp.net"
	sha := []byte("0123456789abcdef0123456789abcdef")
	for _, k := range [][2]string{{chat, "a"}, {chat, "b"}, {chat, "c"}, {other, "f"}, {other, "a2"}} {
		mustSave(t, s, msg(k[0], k[1], 1, k[1]))
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveMedia(chat, "a", Media{Type: 1, Mimetype: "image/jpeg", FileSHA256: sha}))
	must(s.SaveMedia(other, "f", Media{Type: 1, Mimetype: "image/jpeg", FileSHA256: sha})) // forwarded copy
	must(s.SaveMedia(chat, "b", Media{Type: 3, Mimetype: "application/pdf", FileName: "x.pdf", FileSHA256: []byte("other-hash-other-hash-other-hash!")}))
	pa, err := s.SaveImage("a", []byte("img-a"), "image/png", 1, 1)
	must(err)
	pc, err := s.SaveImage("c", []byte("img-shared"), "image/png", 1, 1)
	must(err)
	_, err = s.SaveImage("a2", []byte("img-shared"), "image/png", 1, 1) // same bytes, other message
	must(err)

	res, err := s.DeleteMessagesFull(chat, []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]DeletedMedia{}
	for _, d := range res.Media {
		got[d.MessageID] = d
	}
	if len(got) != 2 || !got["a"].Shared || got["b"].Shared || got["b"].FileName != "x.pdf" || got["b"].Mimetype != "application/pdf" {
		t.Fatalf("media %+v", res.Media)
	}
	if _, err := s.Image("a"); err == nil {
		t.Fatal("image_index row of a kept")
	}
	if _, err := os.Stat(pa); !os.IsNotExist(err) {
		t.Fatalf("image file of a kept: %v", err)
	}
	if _, err := os.Stat(pc); err != nil {
		t.Fatalf("shared image file removed: %v", err)
	}
	// The same ID stored in another chat keeps its index row.
	mustSave(t, s, msg(other, "dup", 1, "x"))
	mustSave(t, s, msg(chat, "dup", 1, "x"))
	_, err = s.SaveImage("dup", []byte("dup"), "image/png", 1, 1)
	must(err)
	if _, err := s.DeleteMessagesFull(chat, []string{"dup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Image("dup"); err != nil {
		t.Fatalf("other chat's image row dropped: %v", err)
	}
	// Without a cache dir nothing is removed and nothing fails.
	s2 := newTestStore(t)
	mustSave(t, s2, msg(chat, "z", 1, "z"))
	mustExec(t, s2, `INSERT INTO image_index (message_id, sha256, mime) VALUES ('z', 'abc', 'image/png')`)
	if res, err := s2.DeleteMessagesFull(chat, []string{"z"}); err != nil || len(res.Removed) != 1 {
		t.Fatalf("no cache dir %+v %v", res, err)
	}
}

func TestSaveMessageIfAbsent(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "n1", 5, "")
	m.Kind, m.ReplyToID, m.ReplyToSender = model.KindPinNotice, "t", "x@s"
	seq, ok, err := s.SaveMessageIfAbsent(m)
	if err != nil || !ok || seq == 0 {
		t.Fatalf("first insert %d %v %v", seq, ok, err)
	}
	m.Text = "changed"
	if seq2, ok, err := s.SaveMessageIfAbsent(m); err != nil || ok || seq2 != 0 {
		t.Fatalf("second insert %d %v %v", seq2, ok, err)
	}
	got, err := s.Message("c", "n1")
	if err != nil || got.Text != "" || got.Kind != model.KindPinNotice || got.ReplyToID != "t" || got.Seq != seq {
		t.Fatalf("stored %+v %v", got, err)
	}
	// Snippet and entities are stored like SaveMessage.
	r := msg("c", "r1", 6, "bold")
	r.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
	r.ReplyToID, r.ReplyToKind, r.ReplyToText = "t", model.KindImage, "cap"
	if _, ok, err := s.SaveMessageIfAbsent(r); err != nil || !ok {
		t.Fatal(err)
	}
	if got, _ := s.Message("c", "r1"); len(got.Entities) != 1 || got.ReplyToKind != model.KindImage || got.ReplyToText != "cap" {
		t.Fatalf("stored %+v", got)
	}
	if _, _, err := s.SaveMessageIfAbsent(model.Message{ChatID: "c"}); err == nil {
		t.Fatal("empty ID accepted")
	}
	bad := msg("c", "bad", 1, "é")
	bad.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 1, Length: 1}}
	if _, _, err := s.SaveMessageIfAbsent(bad); err == nil {
		t.Fatal("split entity accepted")
	}
	_ = s.Close()
	if _, _, err := s.SaveMessageIfAbsent(msg("c", "late", 1, "x")); err == nil {
		t.Fatal("closed store saved")
	}
}

func TestDeleteMessagesFaults(t *testing.T) {
	const chat = "f@s.whatsapp.net"
	for _, tc := range []struct{ name, sql string }{
		{"chats read", `DROP TABLE chats`},
		{"media read", `DROP TABLE message_media`},
		{"delete", `CREATE TRIGGER no_del BEFORE DELETE ON messages BEGIN SELECT RAISE(ABORT, 'no'); END`},
		{"images", `DROP TABLE image_index`},
		{"chat update", `CREATE TRIGGER no_upd BEFORE UPDATE ON chats BEGIN SELECT RAISE(ABORT, 'no'); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			for i, id := range []string{"a", "b"} {
				m := msg(chat, id, int64(i+1), id)
				mustSave(t, s, m)
				if err := s.TouchChat(chat, id, m.At, true); err != nil {
					t.Fatal(err)
				}
			}
			mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, file_sha256) VALUES (?, 'b', 1, x'00')`, chat)
			mustExec(t, s, tc.sql)
			if res, err := s.DeleteMessagesFull(chat, []string{"b"}); err == nil {
				t.Fatalf("no error: %+v", res)
			}
			if tc.name != "chats read" {
				if ok, _ := s.HasMessage(chat, "b"); !ok {
					t.Fatal("not rolled back")
				}
			}
		})
	}
}

func TestDeleteMessagesImageRemoveFailure(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "data.db"), WithCacheDir(filepath.Join(dir, "cache")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	mustSave(t, s, msg("c", "a", 1, "a"))
	p, err := s.SaveImage("a", []byte("img"), "image/png", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the file by a non-empty directory: removal fails, only logged.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if res, err := s.DeleteMessagesFull("c", []string{"a"}); err != nil || len(res.Removed) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("directory gone: %v", err)
	}
}

func TestTimelineNoticesDoNotDisplaceUnreadOrPreview(t *testing.T) {
	s := newTestStore(t)
	const chat = "555@s.whatsapp.net"
	for i, k := range []model.MessageKind{model.KindText, model.KindGroupNotice, model.KindText, model.KindCall, model.KindGroupNotice} {
		id := fmt.Sprint(i)
		m := msg(chat, id, int64(i+1), id)
		m.Kind, m.FromMe = k, false
		mustSave(t, s, m)
		if k != model.KindGroupNotice {
			if err := s.TouchChat(chat, id, m.At, i == 2); err != nil {
				t.Fatal(err)
			}
		}
	}
	res, err := s.DeleteMessagesFull(chat, []string{"2", "3"})
	if err != nil || res.UnreadDropped != 1 || lastID(t, s, chat) != "0" {
		t.Fatalf("wrong unread count or fallback preview: %+v %v", res, err)
	}
}
