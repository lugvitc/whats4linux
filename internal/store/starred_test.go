package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// checkV6 asserts the v6 star table, its index and the view-once column.
func checkV6(t *testing.T, db *sql.DB) {
	t.Helper()
	want := map[string]string{"chat_jid": "TEXT", "message_id": "TEXT", "starred_at": "INTEGER"}
	if c := columns(t, db, "starred_messages"); len(c) != 3 || c["chat_jid"] != want["chat_jid"] ||
		c["message_id"] != want["message_id"] || c["starred_at"] != want["starred_at"] {
		t.Fatalf("starred_messages columns = %v", c)
	}
	if c := columns(t, db, "messages"); c["view_once"] != "INTEGER" {
		t.Fatalf("messages lacks view_once: %v", c)
	}
	if c := columns(t, db, "message_media"); c["media_key_timestamp"] != "INTEGER" {
		t.Fatalf("message_media lacks media_key_timestamp: %v", c)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'starred_messages_at'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("index starred_messages_at: %d %v", n, err)
	}
}

// v5Fixture builds a version 5 database at path (v4 fixture plus step 5)
// with a forwarded message and a viewed status.
func v5Fixture(t *testing.T, path string) {
	t.Helper()
	v4Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(migrations[3]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO status_views (status_id, viewed_at) VALUES ('st1', 5);
INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, text, forwarded, edited) VALUES ('g@g.us', 'fw', 'p@s.whatsapp.net', 8, 0, 0, 'fwd text', 1, 1);
INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, text) VALUES ('g@g.us', 'img', 'p@s.whatsapp.net', 9, 0, 1, '');
INSERT INTO message_media (chat_jid, message_id, type, direct_path, media_key, file_length) VALUES ('g@g.us', 'img', 1, '/v/x', x'0102', 42);
PRAGMA user_version = 5;`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateFromV5(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v5Fixture(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v5: %v", err)
	}
	checkV6(t, s.db)
	if v := userVersion(t, s.db); v != 6 {
		t.Fatalf("user_version %d", v)
	}
	m, err := s.Message("g@g.us", "fw")
	if err != nil || m.Text != "fwd text" || !m.Forwarded || m.ForwardingScore != 1 || !m.Edited || m.ViewOnce || m.Starred {
		t.Fatalf("v5 message after upgrade %+v %v", m, err)
	}
	if md, err := s.Media("g@g.us", "img"); err != nil || md.DirectPath != "/v/x" || md.FileLength != 42 ||
		len(md.MediaKey) != 2 || md.MediaKeyTimestamp != 0 {
		t.Fatalf("v5 media after upgrade %+v %v", md, err)
	}
	if v, err := s.StatusViewed([]string{"st1"}); err != nil || !v["st1"] {
		t.Fatalf("v5 status view lost %v %v", v, err)
	}
	if timer, _, err := s.ChatEphemeral("g@g.us"); err != nil || timer != 604800 {
		t.Fatalf("v4 timer lost %d %v", timer, err)
	}
	if _, err := s.SetStarred("g@g.us", "fw", true, time.Unix(50, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // reopening is a no-op and keeps the rows
		s2, err := Open(path)
		if err != nil {
			t.Fatalf("reopen v6: %v", err)
		}
		if m, err := s2.Message("g@g.us", "fw"); err != nil || !m.Starred {
			t.Fatalf("star lost on reopen %+v %v", m, err)
		}
		if err := s2.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateV6FailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v5Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(`CREATE TABLE starred_messages (x TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migrate to version 6") {
		t.Fatalf("Open = %v, want a v6 migration error", err)
	}
	raw = openRaw(t, path)
	defer raw.Close()
	if v := userVersion(t, raw); v != 5 {
		t.Fatalf("user_version after failed migration = %d, want 5", v)
	}
	if c := columns(t, raw, "messages"); c["view_once"] != "" {
		t.Fatalf("partial migration added view_once: %v", c)
	}
	if c := columns(t, raw, "message_media"); c["media_key_timestamp"] != "" {
		t.Fatalf("partial migration added media_key_timestamp: %v", c)
	}
}

func TestSetStarred(t *testing.T) {
	s := newTestStore(t)
	chat := "c@s.whatsapp.net"
	mustSave(t, s, msg(chat, "1", 10, "one"))
	if ch, err := s.SetStarred(chat, "1", true, time.Unix(100, 0)); err != nil || !ch {
		t.Fatalf("star %v %v", ch, err)
	}
	// Starring twice changes nothing and keeps the first time.
	if ch, err := s.SetStarred(chat, "1", true, time.Unix(200, 0)); err != nil || ch {
		t.Fatalf("star twice %v %v", ch, err)
	}
	if n := count(t, s, `SELECT starred_at FROM starred_messages WHERE message_id = '1'`); n != 100 {
		t.Fatalf("starred_at %d", n)
	}
	if m, _ := s.Message(chat, "1"); !m.Starred {
		t.Fatal("not starred")
	}
	// A re-save (history sync) keeps the star.
	mustSave(t, s, msg(chat, "1", 10, "one again"))
	if m, _ := s.Message(chat, "1"); !m.Starred {
		t.Fatal("re-save dropped the star")
	}
	if ch, err := s.SetStarred(chat, "1", false, time.Time{}); err != nil || !ch {
		t.Fatalf("unstar %v %v", ch, err)
	}
	if ch, err := s.SetStarred(chat, "1", false, time.Time{}); err != nil || ch {
		t.Fatalf("unstar twice %v %v", ch, err)
	}
	if m, _ := s.Message(chat, "1"); m.Starred {
		t.Fatal("still starred")
	}
	// A star before its message is stored shows once the message arrives.
	if ch, err := s.SetStarred(chat, "later", true, time.Unix(300, 0)); err != nil || !ch {
		t.Fatalf("early star %v %v", ch, err)
	}
	if list, _ := s.StarredMessages(chat, 0); len(list) != 0 {
		t.Fatalf("unstored message listed %+v", list)
	}
	mustSave(t, s, msg(chat, "later", 20, "arrived"))
	if m, _ := s.Message(chat, "later"); !m.Starred {
		t.Fatal("early star not applied")
	}
	if _, err := s.SetStarred("", "1", true, time.Now()); err == nil {
		t.Fatal("empty chat accepted")
	}
	if _, err := s.SetStarred(chat, "", true, time.Now()); err == nil {
		t.Fatal("empty id accepted")
	}
}

func TestStarredMessages(t *testing.T) {
	s := newTestStore(t)
	a, b := "a@s.whatsapp.net", "b@g.us"
	m1 := msg(a, "a1", 10, "x y")
	m1.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 2, Length: 1}}
	mustSave(t, s, m1)
	mustSave(t, s, msg(a, "a2", 20, "a two"))
	mustSave(t, s, msg(b, "b1", 30, "b one"))
	mustSave(t, s, msg(b, "b2", 40, "b two"))
	for id, at := range map[string]int64{"a1": 100, "a2": 300, "b1": 200, "b2": 300} {
		chat := a
		if strings.HasPrefix(id, "b") {
			chat = b
		}
		if _, err := s.SetStarred(chat, id, true, time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.StarredMessages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(all))
	for i, m := range all {
		ids[i] = m.ID
	}
	// Starred time descending; ties: newer message first.
	if strings.Join(ids, ",") != "b2,a2,b1,a1" {
		t.Fatalf("order %v", ids)
	}
	if last := all[3]; len(last.Entities) != 1 || last.Entities[0].Type != textfmt.Bold || !last.Starred {
		t.Fatalf("entities %+v", last)
	}
	if one, _ := s.StarredMessages(a, 0); len(one) != 2 || one[0].ID != "a2" {
		t.Fatalf("chat a %+v", one)
	}
	if lim, _ := s.StarredMessages("", 1); len(lim) != 1 {
		t.Fatalf("limit %d", len(lim))
	}
	if lim, _ := s.StarredMessages("", MaxStarred+1); len(lim) != 4 {
		t.Fatalf("over limit %d", len(lim))
	}
	// Revoked messages leave the list.
	if err := s.MarkDeleted(b, "b2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.StarredMessages(b, 0); len(got) != 1 || got[0].ID != "b1" {
		t.Fatalf("after revoke %+v", got)
	}
	// Revoking unstars (WhatsApp drops the star of a revoked message).
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages WHERE chat_jid = ? AND message_id = 'b2'`, b); n != 0 {
		t.Fatalf("star row of a revoked message kept (%d)", n)
	}
	if m, _ := s.Message(b, "b2"); m.Starred {
		t.Fatalf("revoked message still starred %+v", m)
	}
	if none, _ := s.StarredMessages("nobody@s.whatsapp.net", 0); len(none) != 0 {
		t.Fatalf("unknown chat %+v", none)
	}
}

func TestStarsFollowDeleteAndMerge(t *testing.T) {
	s := newTestStore(t)
	lid, pn := "111@lid", "999@s.whatsapp.net"
	mustSave(t, s, msg(lid, "x", 10, "x"))
	mustSave(t, s, msg(lid, "dup", 11, "dup"))
	mustSave(t, s, msg(pn, "dup", 11, "dup"))
	mustSave(t, s, msg(pn, "gone", 12, "gone"))
	for _, k := range [][2]string{{lid, "x"}, {lid, "dup"}, {pn, "dup"}, {pn, "gone"}} {
		if _, err := s.SetStarred(k[0], k[1], true, time.Unix(5, 0)); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.DeleteMessagesFull(pn, []string{"gone"})
	if err != nil || len(res.Removed) != 1 {
		t.Fatalf("delete %+v %v", res, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages WHERE message_id = 'gone'`); n != 0 {
		t.Fatal("star of a deleted message kept")
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages WHERE chat_jid = ?`, lid); n != 0 {
		t.Fatalf("%d stars left on the LID chat", n)
	}
	if m, err := s.Message(pn, "x"); err != nil || !m.Starred {
		t.Fatalf("moved star %+v %v", m, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages WHERE chat_jid = ?`, pn); n != 2 {
		t.Fatalf("%d stars on the PN chat", n)
	}
}

func TestForwardingScoreAndViewOnceRoundTrip(t *testing.T) {
	s := newTestStore(t)
	chat := "c@s.whatsapp.net"
	cases := []struct {
		id        string
		fwd       bool
		score     int
		wantScore int
	}{
		{"plain", false, 0, 0},
		{"fwd-unknown", true, 0, 1},
		{"fwd-3", true, 3, 3},
		{"fwd-many", true, 127, 127},
	}
	for _, c := range cases {
		m := msg(chat, c.id, 10, "t")
		m.Forwarded, m.ForwardingScore = c.fwd, c.score
		mustSave(t, s, m)
		got, err := s.Message(chat, c.id)
		if err != nil || got.ForwardingScore != c.wantScore || got.Forwarded != c.fwd {
			t.Errorf("%s: %+v %v", c.id, got, err)
		}
	}
	vo := msg(chat, "vo", 11, "")
	vo.Kind, vo.ViewOnce = model.KindImage, true
	mustSave(t, s, vo)
	if got, _ := s.Message(chat, "vo"); !got.ViewOnce {
		t.Fatal("view once lost")
	}
	vo.ID = "vo2"
	if _, ins, err := s.SaveMessageIfAbsent(vo); err != nil || !ins {
		t.Fatal(err)
	}
	if got, _ := s.Message(chat, "vo2"); !got.ViewOnce {
		t.Fatal("view once lost (if absent)")
	}
}

func TestStarsClosedStore(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := s.SetStarred("c@s.whatsapp.net", "1", true, time.Now()); err == nil {
		t.Fatal("star on a closed store")
	}
	if _, err := s.StarredMessages("", 0); err == nil {
		t.Fatal("list on a closed store")
	}
	if _, err := s.RestoreText("c@s.whatsapp.net", "1", "y", "x", nil, false); err == nil {
		t.Fatal("restore on a closed store")
	}
}

// Revoking a message drops only its own star row.
func TestMarkDeletedUnstarsOnlyThatMessage(t *testing.T) {
	s := newTestStore(t)
	a, b := "a@s.whatsapp.net", "b@s.whatsapp.net"
	mustSave(t, s, msg(a, "1", 1, "x"))
	mustSave(t, s, msg(a, "2", 2, "y"))
	mustSave(t, s, msg(b, "1", 3, "z"))
	at := time.Unix(100, 0)
	for _, k := range [][2]string{{a, "1"}, {a, "2"}, {b, "1"}} {
		if _, err := s.SetStarred(k[0], k[1], true, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MarkDeleted(a, "1"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages`); n != 2 {
		t.Fatalf("%d star rows left, want 2", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages WHERE chat_jid = ? AND message_id = '1'`, a); n != 0 {
		t.Fatal("revoked message's star kept")
	}
	// Revoking an unstarred message and a missing one.
	if err := s.MarkDeleted(a, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDeleted(a, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// A star replayed later (app-state full sync) does not come back on
	// the revoked message; a star of an unknown message still records.
	if changed, err := s.SetStarred(a, "1", true, at); err != nil || changed {
		t.Fatalf("star of a revoked message = %v, %v", changed, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM starred_messages WHERE chat_jid = ? AND message_id = '1'`, a); n != 0 {
		t.Fatal("revoked message starred again")
	}
	if changed, err := s.SetStarred(a, "later", true, at); err != nil || !changed {
		t.Fatalf("star of an unknown message = %v, %v", changed, err)
	}
}
