package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// checkV7 asserts the v7 business card table (keys, cascades) and the
// video-note column.
func checkV7(t *testing.T, db *sql.DB) {
	t.Helper()
	want := map[string]string{"chat_jid": "TEXT", "message_id": "TEXT", "format": "INTEGER", "title": "TEXT",
		"footer": "TEXT", "actions_json": "TEXT"}
	if c := columns(t, db, "business_cards"); fmt.Sprint(c) != fmt.Sprint(want) {
		t.Fatalf("business_cards columns = %v", c)
	}
	var sqlText string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'business_cards'`).Scan(&sqlText); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"WITHOUT ROWID", "ON DELETE CASCADE", "ON UPDATE CASCADE", "REFERENCES messages", "PRIMARY KEY (chat_jid, message_id)"} {
		if !strings.Contains(sqlText, s) {
			t.Fatalf("business_cards DDL lacks %q: %s", s, sqlText)
		}
	}
	if c := columns(t, db, "message_media"); c["ptv"] != "INTEGER" {
		t.Fatalf("message_media lacks ptv: %v", c)
	}
	if columns(t, db, "message_media")["album_id"] != "TEXT" {
		t.Fatal("missing album ID after migration")
	}
	if v := userVersion(t, db); v != schemaVersion || schemaVersion < 7 {
		t.Fatalf("user_version = %d (schemaVersion %d), want latest", v, schemaVersion)
	}
}

// v6Fixture builds a version 6 database at path (v5 fixture plus step 6)
// with a starred message and a video row.
func v6Fixture(t *testing.T, path string) {
	t.Helper()
	v5Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(migrations[4]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO starred_messages (chat_jid, message_id, starred_at) VALUES ('g@g.us', 'fw', 40);
INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, text, view_once) VALUES ('g@g.us', 'vid', 'p@s.whatsapp.net', 10, 0, 2, 'clip', 1);
INSERT INTO message_media (chat_jid, message_id, type, direct_path, seconds, media_key_timestamp) VALUES ('g@g.us', 'vid', 2, '/v/v', 5, 77);
PRAGMA user_version = 6;`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateFreshV7(t *testing.T) {
	s := newTestStore(t)
	checkV7(t, s.db)
	mustSave(t, s, msg("c", "1", 1, "x"))
	if err := s.SaveBusinessCard("c", "1", model.BusinessCard{Format: model.CardList}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO business_cards (chat_jid, message_id, format, actions_json) VALUES ('c', 'nope', 0, '[]')`); err == nil {
		t.Fatal("FK must reject an orphan card")
	}
}

func TestMigrateV6ToV7(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v6Fixture(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v6: %v", err)
	}
	checkV7(t, s.db)
	checkV6(t, s.db)
	checkV5(t, s.db)
	m, err := s.Message("g@g.us", "vid")
	if err != nil || m.Text != "clip" || !m.ViewOnce || m.Kind != model.KindVideo {
		t.Fatalf("v6 message after upgrade %+v %v", m, err)
	}
	if m, err := s.Message("g@g.us", "fw"); err != nil || !m.Starred {
		t.Fatalf("v6 star lost %+v %v", m, err)
	}
	md, err := s.Media("g@g.us", "vid")
	if err != nil || md.PTV || md.Seconds != 5 || md.MediaKeyTimestamp != 77 || md.DirectPath != "/v/v" {
		t.Fatalf("v6 media after upgrade %+v %v", md, err)
	}
	if n, all := count(t, s, `SELECT COUNT(*) FROM message_media WHERE ptv = 0`), count(t, s, `SELECT COUNT(*) FROM message_media`); n != all || n < 2 {
		t.Fatalf("ptv default for old rows: %d of %d", n, all)
	}
	if cards, err := s.BusinessCardsFor("g@g.us", []string{"vid", "fw", "old"}); err != nil || len(cards) != 0 {
		t.Fatalf("fresh business_cards %v %v", cards, err)
	}
	card := model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{{Kind: model.ActionReply, Label: "Yes", ID: "y"}}}
	if err := s.SaveBusinessCard("g@g.us", "fw", card); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // reopening is a no-op and keeps the rows
		s2, err := Open(path)
		if err != nil {
			t.Fatalf("reopen v7: %v", err)
		}
		checkV7(t, s2.db)
		if got, err := s2.BusinessCard("g@g.us", "fw"); err != nil || !got.Equal(&card) {
			t.Fatalf("card lost on reopen %+v %v", got, err)
		}
		if err := s2.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateV7StrayTableFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v6Fixture(t, path)
	raw := openRaw(t, path)
	// A stray table of the name the step creates makes it fail after the
	// ALTER of the same step ran: nothing of the step may remain.
	if _, err := raw.Exec(`CREATE TABLE business_cards (x TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migrate to version 7") {
		t.Fatalf("Open = %v, want a v7 migration error", err)
	}
	raw = openRaw(t, path)
	defer raw.Close()
	if v := userVersion(t, raw); v != 6 {
		t.Fatalf("user_version after failed migration = %d, want 6", v)
	}
	if c := columns(t, raw, "message_media"); c["ptv"] != "" {
		t.Fatalf("partial migration added ptv: %v", c)
	}
	if c := columns(t, raw, "business_cards"); fmt.Sprint(c) != "map[x:TEXT]" {
		t.Fatalf("stray table changed: %v", c)
	}
	var n int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM starred_messages`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("v6 data damaged: %d %v", n, err)
	}
}

func TestMigrateRefusesFutureVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v6Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("Open = %v, want a newer-schema error", err)
	}
}

func fullCard() model.BusinessCard {
	return model.BusinessCard{Format: model.CardInteractive, Title: "Plans *x*", Footer: "Acme", Actions: []model.CardAction{
		{Kind: model.ActionReply, Label: "Annual", ID: "annual", Description: "save", Section: "Plans", Flow: model.FlowSingleSelect},
		{Kind: model.ActionReply, Label: "Yes", ID: "y", Index: 2},
		{Kind: model.ActionURL, Label: "Site", Value: "https://example.com/a?b=1&c=2"},
		{Kind: model.ActionCall, Label: "Call", Value: "+1 555 0100"},
		{Kind: model.ActionCopy, Label: "Code", Value: "SAVE10"},
		{Kind: model.ActionUnsupported, Label: "Phone only"},
		{Kind: model.ActionUnsupported},
	}}
}

func TestSaveBusinessCardRoundTrip(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "Plans x\nbody"))
	card := fullCard()
	if err := s.SaveBusinessCard("c", "1", card); err != nil {
		t.Fatal(err)
	}
	got, err := s.BusinessCard("c", "1")
	if err != nil || !reflect.DeepEqual(got, card) {
		t.Fatalf("round trip\n got  %+v %v\n want %+v", got, err, card)
	}
	// Saving again replaces the card.
	card2 := model.BusinessCard{Format: model.CardButtons}
	if err := s.SaveBusinessCard("c", "1", card2); err != nil {
		t.Fatal(err)
	}
	if got, err := s.BusinessCard("c", "1"); err != nil || !reflect.DeepEqual(got, card2) {
		t.Fatalf("replace %+v %v", got, err)
	}
	// Unsafe input is sanitized before it is stored.
	bad := model.BusinessCard{Format: model.CardTemplate, Footer: "f\xff", Actions: []model.CardAction{
		{Kind: model.ActionURL, Label: "x", Value: "javascript:alert(1)"},
		{Kind: model.ActionReply, Label: "no id"},
	}}
	if err := s.SaveBusinessCard("c", "1", bad); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT actions_json FROM business_cards`).Scan(&raw); err != nil || strings.Contains(raw, "javascript") {
		t.Fatalf("unsafe value stored: %s %v", raw, err)
	}
	got, _ = s.BusinessCard("c", "1")
	if got.Footer != "f�" || got.Actions[0].Kind != model.ActionUnsupported || got.Actions[1].Kind != model.ActionUnsupported {
		t.Fatalf("sanitized %+v", got)
	}
	// Errors.
	if err := s.SaveBusinessCard("c", "missing", card); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("missing message: %v", err)
	}
	if err := s.SaveBusinessCard("", "1", card); err == nil {
		t.Fatal("empty chat accepted")
	}
	if _, err := s.BusinessCard("c", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing card: %v", err)
	}
	// A deleted message never gets a card (a late save is a no-op).
	mustSave(t, s, msg("c", "2", 2, "x"))
	if err := s.MarkDeleted("c", "2"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBusinessCard("c", "2", card); err != nil {
		t.Fatal(err)
	}
	if n := childCount(t, s, "business_cards", "message_id", "c", "2"); n != 0 {
		t.Fatal("card saved on a deleted message")
	}
}

// Corrupt rows (hand-edited or from a broken build) read as no card and
// are re-sanitized; they never fail the batch.
func TestBusinessCardCorruptRows(t *testing.T) {
	s := newTestStore(t)
	for _, id := range []string{"bad", "future", "good"} {
		mustSave(t, s, msg("c", id, 1, id))
	}
	mustExec(t, s, `INSERT INTO business_cards (chat_jid, message_id, format, actions_json) VALUES ('c', 'bad', 0, '{not json')`)
	mustExec(t, s, `INSERT INTO business_cards (chat_jid, message_id, format, title, footer, actions_json) VALUES
		('c', 'future', 1, 't', 'f', '[{"k":9,"l":"New","i":"x","v":"v"},{"k":2,"l":"Site","v":"file:///etc/passwd"},{"k":1,"l":"Ok","i":"ok","f":"quick_reply"}]')`)
	if err := s.SaveBusinessCard("c", "good", model.BusinessCard{Format: model.CardList}); err != nil {
		t.Fatal(err)
	}
	cards, err := s.BusinessCardsFor("c", []string{"bad", "future", "good"})
	if err != nil || len(cards) != 2 {
		t.Fatalf("%v %v", cards, err)
	}
	f := cards["future"]
	want := []model.CardAction{{Kind: model.ActionUnsupported, Label: "New"}, {Kind: model.ActionUnsupported, Label: "Site"},
		{Kind: model.ActionReply, Label: "Ok", ID: "ok", Flow: model.FlowQuickReply}}
	if f.Format != model.CardTemplate || f.Title != "t" || f.Footer != "f" || !reflect.DeepEqual(f.Actions, want) {
		t.Fatalf("future %+v", f)
	}
	if _, err := s.BusinessCard("c", "bad"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("corrupt card: %v", err)
	}
}

func TestBusinessCardsForBatchWrongChat(t *testing.T) {
	s := newTestStore(t)
	var ids []string
	for i := range idChunk + 3 {
		id := fmt.Sprintf("m%04d", i)
		ids = append(ids, id)
		mustSave(t, s, msg("a", id, int64(i), "x"))
		if i%2 == 0 {
			if err := s.SaveBusinessCard("a", id, model.BusinessCard{Format: model.CardButtons, Footer: id}); err != nil {
				t.Fatal(err)
			}
		}
	}
	mustSave(t, s, msg("b", "m0000", 1, "other chat, same ID"))
	cards, err := s.BusinessCardsFor("a", append(ids, "unknown"))
	if err != nil || len(cards) != (idChunk+3+1)/2 {
		t.Fatalf("%d cards %v", len(cards), err)
	}
	if cards["m0502"].Footer != "m0502" || cards["m0000"].Footer != "m0000" {
		t.Fatal("cards keyed wrongly")
	}
	// The same ID in another chat has no card: lookups are per chat.
	if cards, err := s.BusinessCardsFor("b", []string{"m0000"}); err != nil || len(cards) != 0 {
		t.Fatalf("wrong chat %v %v", cards, err)
	}
	if _, err := s.BusinessCard("b", "m0000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong chat card: %v", err)
	}
	if cards, err := s.BusinessCardsFor("a", nil); err != nil || len(cards) != 0 {
		t.Fatalf("no IDs %v %v", cards, err)
	}
}

func TestMarkDeletedDropsCard(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	if err := s.SaveBusinessCard("c", "1", fullCard()); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDeleted("c", "1"); err != nil {
		t.Fatal(err)
	}
	if n := childCount(t, s, "business_cards", "message_id", "c", "1"); n != 0 {
		t.Fatal("revoke kept the card")
	}
	// Even a row left over (hand-made) is never read for a deleted message.
	mustExec(t, s, `INSERT INTO business_cards (chat_jid, message_id, format, actions_json) VALUES ('c', '1', 0, '[]')`)
	if cards, err := s.BusinessCardsFor("c", []string{"1"}); err != nil || len(cards) != 0 {
		t.Fatalf("deleted message card read: %v %v", cards, err)
	}
}

func TestEditDropsCard(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	mustSave(t, s, msg("c", "2", 2, "y"))
	for _, id := range []string{"1", "2"} {
		if err := s.SaveBusinessCard("c", id, fullCard()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EditMessage("c", "1", "plain now", nil); err != nil {
		t.Fatal(err)
	}
	if n := childCount(t, s, "business_cards", "message_id", "c", "1"); n != 0 {
		t.Fatal("edit kept the card")
	}
	if n := childCount(t, s, "business_cards", "message_id", "c", "2"); n != 1 {
		t.Fatal("edit of another message dropped this card")
	}
	if err := s.EditMessage("c", "missing", "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edit missing: %v", err)
	}
}

func TestMergeChatMovesCard(t *testing.T) {
	s := newTestStore(t)
	lid, pn := "1@lid", "9@s.whatsapp.net"
	mustSave(t, s, msg(lid, "A", 1, "a"))
	mustSave(t, s, msg(lid, "X", 2, "dup"))
	mustSave(t, s, msg(pn, "X", 2, "dup"))
	for _, k := range [][2]string{{lid, "A"}, {lid, "X"}} {
		if err := s.SaveBusinessCard(k[0], k[1], model.BusinessCard{Format: model.CardList, Footer: k[0]}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if c, err := s.BusinessCard(pn, "A"); err != nil || c.Footer != lid {
		t.Fatalf("card did not move: %+v %v", c, err)
	}
	// The duplicate's card goes with the dropped LID copy; the PN copy had none.
	if _, err := s.BusinessCard(pn, "X"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dropped duplicate's card: %v", err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM business_cards WHERE chat_jid = ?`, lid); n != 0 {
		t.Fatalf("%d cards left under the LID", n)
	}
}

func TestDeleteMessagesCascadesCard(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	mustSave(t, s, msg("c", "2", 2, "y"))
	for _, id := range []string{"1", "2"} {
		if err := s.SaveBusinessCard("c", id, fullCard()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DeleteMessages("c", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM business_cards`); n != 1 {
		t.Fatalf("%d cards after deleting one message", n)
	}
	if _, err := s.BusinessCard("c", "2"); err != nil {
		t.Fatal(err)
	}
}

func TestMediaPTVRoundTrip(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "1", 1, "")
	m.Kind = model.KindVideo
	mustSave(t, s, m)
	if err := s.SaveMedia("c", "1", Media{Type: 2, DirectPath: "/v", PTV: true, Seconds: 9}); err != nil {
		t.Fatal(err)
	}
	if md, err := s.Media("c", "1"); err != nil || !md.PTV || md.Seconds != 9 {
		t.Fatalf("%+v %v", md, err)
	}
	if err := s.SaveMedia("c", "1", Media{Type: 2, DirectPath: "/v"}); err != nil {
		t.Fatal(err)
	}
	if md, err := s.Media("c", "1"); err != nil || md.PTV {
		t.Fatalf("re-save without PTV %+v %v", md, err)
	}
}

// Read and write failures surface as errors (never a partial result), and
// a failing card delete rolls the edit or revoke back.
func TestBusinessCardStoreErrors(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	mustSave(t, s, msg("c", "2", 2, "y"))
	// An unreadable column fails the batch.
	mustExec(t, s, `INSERT INTO business_cards (chat_jid, message_id, format, actions_json) VALUES ('c', '1', 'not a number', '[]')`)
	if _, err := s.BusinessCardsFor("c", []string{"1"}); err == nil {
		t.Fatal("scan error hidden")
	}
	mustExec(t, s, `PRAGMA foreign_keys = OFF`)
	mustExec(t, s, `DROP TABLE business_cards`)
	if _, err := s.BusinessCard("c", "1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("query error: %v", err)
	}
	if err := s.EditMessage("c", "1", "edited", nil); err == nil {
		t.Fatal("edit ignored the failed card delete")
	}
	if err := s.MarkDeleted("c", "2"); err == nil {
		t.Fatal("revoke ignored the failed card delete")
	}
	for _, id := range []string{"1", "2"} {
		if m, err := s.Message("c", id); err != nil || m.Edited || m.Deleted {
			t.Fatalf("not rolled back: %+v %v", m, err)
		}
	}
}

// TestBusinessCardOldRowsFolded: rows stored before labels were folded
// (bidi controls, line breaks) read back folded, so a reply's text equals
// the button text.
func TestBusinessCardOldRowsFolded(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "old", 1, "old"))
	mustExec(t, s, `INSERT INTO business_cards (chat_jid, message_id, format, actions_json) VALUES
		('c', 'old', 2, '[{"k":1,"l":"‮Yes‬\nplease","i":"y","d":"\tsave⁩","s":"Plans‏\n2"}]')`)
	c, err := s.BusinessCard("c", "old")
	if err != nil {
		t.Fatal(err)
	}
	want := model.CardAction{Kind: model.ActionReply, Label: "Yes please", ID: "y", Description: "save", Section: "Plans 2"}
	if len(c.Actions) != 1 || c.Actions[0] != want {
		t.Fatalf("old row %+v", c.Actions)
	}
	if got := model.ReplyText(c.Format, c.Actions[0]); got != "Yes please\nsave" {
		t.Fatalf("reply text %q", got)
	}
}
