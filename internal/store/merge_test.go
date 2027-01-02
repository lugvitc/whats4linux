package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	lid = "123456789@lid"
	pn  = "15550001111@s.whatsapp.net"
)

func TestMergeChatDuplicateIDs(t *testing.T) {
	s := newTestStore(t)

	// PN copy of "X" with its own entities and reactions.
	pnX := msg(pn, "X", 100, "pn copy")
	pnX.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 2}}
	mustSave(t, s, pnX)
	addAux(t, s, pn, "X")
	mustExec(t, s, `UPDATE reactions SET emoji = 'PN' WHERE chat_jid = ? AND message_id = 'X'`, pn)

	// LID copy of "X" with different children, plus a LID-only message "Y".
	lidX := msg(lid, "X", 100, "lid copy")
	lidX.Entities = []model.Entity{{Type: 2, Offset: 0, Length: 3}, {Type: 3, Offset: 4, Length: 4}}
	lidX.SenderID = lid
	mustSave(t, s, lidX)
	addAux(t, s, lid, "X")
	mustExec(t, s, `UPDATE reactions SET emoji = 'LID' WHERE chat_jid = ? AND message_id = 'X'`, lid)
	lidY := msg(lid, "Y", 200, "only lid")
	lidY.SenderID = lid
	lidY.ReplyToID, lidY.ReplyToSender = "X", lid
	lidY.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 4}}
	mustSave(t, s, lidY)
	addAux(t, s, lid, "Y")

	if err := s.UpsertChat(ChatPatch{JID: pn, Name: ptr("PN name")}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(pn, "X", time.Unix(100, 0), true); err != nil {
		t.Fatal(err)
	}
	pinLID := time.Unix(777, 0)
	if err := s.UpsertChat(ChatPatch{JID: lid, Name: ptr("LID name"), PinnedAt: &pinLID}); err != nil {
		t.Fatal(err)
	}
	mustArchive(t, s, lid, true, time.Time{})
	for range 2 {
		if err := s.TouchChat(lid, "Y", time.Unix(200, 0), true); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}

	// Messages: X once (PN copy), Y moved.
	if n := count(t, s, `SELECT COUNT(*) FROM messages WHERE chat_jid = ?`, lid); n != 0 {
		t.Fatalf("LID messages left: %d", n)
	}
	page, err := s.Messages(pn, 50, nil)
	if err != nil || len(page) != 2 || page[0].ID != "X" || page[1].ID != "Y" {
		t.Fatalf("PN messages: %+v %v", page, err)
	}
	if page[0].Text != "pn copy" || !reflect.DeepEqual(page[0].Entities, pnX.Entities) {
		t.Fatalf("PN copy of X not kept: %+v", page[0])
	}
	if !reflect.DeepEqual(page[1].Entities, lidY.Entities) || page[1].ChatID != pn {
		t.Fatalf("Y entities not carried: %+v", page[1])
	}
	if page[1].SenderID != pn || page[1].ReplyToSender != pn {
		t.Fatalf("LID sender not canonicalised: %+v", page[1])
	}
	for _, a := range auxTables {
		if n := count(t, s, `SELECT COUNT(*) FROM `+a.table+` WHERE chat_jid = ?`, lid); n != 0 {
			t.Errorf("%s: %d LID rows left", a.table, n)
		}
		if a.table == "message_entities" {
			continue
		}
		if n := childCount(t, s, a.table, a.idCol, pn, "X"); n != 1 {
			t.Errorf("%s: X has %d rows, want 1", a.table, n)
		}
		if n := childCount(t, s, a.table, a.idCol, pn, "Y"); n != 1 {
			t.Errorf("%s: Y has %d rows, want 1", a.table, n)
		}
	}
	var emoji string
	if err := s.db.QueryRow(`SELECT emoji FROM reactions WHERE chat_jid = ? AND message_id = 'X'`, pn).Scan(&emoji); err != nil || emoji != "PN" {
		t.Fatalf("kept reaction = %q, %v; want PN copy", emoji, err)
	}

	// Chat rows merged.
	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 {
		t.Fatalf("chats = %+v", chats)
	}
	c := chats[0]
	if c.ID != pn || c.Name != "PN name" || c.Unread != 3 || !c.Pinned || !c.PinnedAt.Equal(pinLID) ||
		!c.Archived || !c.LastAt.Equal(time.Unix(200, 0)) || c.LastMessage != "only lid" {
		t.Fatalf("merged chat: %+v", c)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key violations: %d", n)
	}
}

func TestMergeChatWithoutPNRow(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(lid, "A", 10, "a"))
	addAux(t, s, lid, "A")
	mute := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := s.UpsertChat(ChatPatch{JID: lid, Kind: ptr(model.ChatDirect), Name: ptr("Lid only"), MutedUntil: &mute}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(lid, "A", time.Unix(10, 0), true); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	chats, err := s.Chats()
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats: %+v %v", chats, err)
	}
	c := chats[0]
	if c.ID != pn || c.Name != "Lid only" || c.Unread != 1 || !c.Muted || !c.MutedUntil.Equal(mute) || c.LastMessage != "a" {
		t.Fatalf("created PN chat: %+v", c)
	}
	for _, a := range auxTables[1:] {
		if n := childCount(t, s, a.table, a.idCol, pn, "A"); n != 1 {
			t.Errorf("%s: %d rows", a.table, n)
		}
	}
}

func TestMergeChatRowRules(t *testing.T) {
	s := newTestStore(t)
	future := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	soon := time.Now().Add(time.Hour).Truncate(time.Second)
	pinPN, pinLID := time.Unix(900, 0), time.Unix(800, 0)

	// PN row: empty name, newer pin, later mute, newer activity.
	if err := s.UpsertChat(ChatPatch{JID: pn, Name: ptr(""), Kind: ptr(model.ChatDirect), PinnedAt: &pinPN, MutedUntil: &future}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(pn, "P", time.Unix(300, 0), false); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ChatPatch{JID: lid, Name: ptr("From LID"), PinnedAt: &pinLID, MutedUntil: &soon, ParentJID: ptr("x@g.us")}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(lid, "L", time.Unix(100, 0), true); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	c := chatByID(t, s, pn)
	if c.Name != "From LID" || !c.PinnedAt.Equal(pinPN) || !c.MutedUntil.Equal(future) || c.Unread != 1 ||
		!c.LastAt.Equal(time.Unix(300, 0)) || c.Archived || c.ParentJID != "" {
		t.Fatalf("merged: %+v", c)
	}
	var last string
	if err := s.db.QueryRow(`SELECT last_message_id FROM chats WHERE jid = ?`, pn).Scan(&last); err != nil || last != "P" {
		t.Fatalf("last_message_id = %q %v", last, err)
	}

	// Mute forever on either side wins; a merge onto an existing row with no LID row is a no-op for chats.
	const lid2 = "999@lid"
	if err := s.UpsertChat(ChatPatch{JID: lid2, MutedUntil: ptr(MuteForever)}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid2, pn); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, pn); !c.Muted || !c.MutedUntil.IsZero() {
		t.Fatalf("forever mute lost: %+v", c)
	}
	if err := s.MergeChat("nobody@lid", pn); err != nil {
		t.Fatalf("merge of unknown chat: %v", err)
	}
	if chats, _ := s.Chats(); len(chats) != 1 {
		t.Fatalf("chats after no-op merge: %+v", chats)
	}
	// Messages without any chat rows still move.
	mustSave(t, s, msg("m@lid", "Z", 1, "z"))
	if err := s.MergeChat("m@lid", "m@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Message("m@s.whatsapp.net", "Z"); err != nil {
		t.Fatal(err)
	}
}

func TestMergeChatValidation(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(pn, "1", 1, "x"))
	if err := s.MergeChat("", pn); err == nil {
		t.Fatal("empty from must fail")
	}
	if err := s.MergeChat(lid, ""); err == nil {
		t.Fatal("empty to must fail")
	}
	if err := s.MergeChat(pn, pn); err != nil {
		t.Fatalf("self merge: %v", err)
	}
	if _, err := s.Message(pn, "1"); err != nil {
		t.Fatalf("self merge lost data: %v", err)
	}
}

// TestMergeChatAtomic: a failure while merging chat rows rolls back the
// message move too.
func TestMergeChatAtomic(t *testing.T) {
	s := newTestStore(t)
	m := msg(lid, "A", 1, "a")
	m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 1}}
	mustSave(t, s, m)
	addAux(t, s, lid, "A")
	mustExec(t, s, `DROP TABLE chats`)
	if err := s.MergeChat(lid, pn); err == nil {
		t.Fatal("merge without chats table must fail")
	}
	got, err := s.Message(lid, "A")
	if err != nil || len(got.Entities) != 1 {
		t.Fatalf("message not rolled back: %+v %v", got, err)
	}
	for _, a := range auxTables {
		if n := childCount(t, s, a.table, a.idCol, lid, "A"); n != 1 {
			t.Errorf("%s: %d rows after rollback", a.table, n)
		}
	}
}

// I2: merging a LID chat rewrites the LID peer as receipt recipient in the
// merged chat; a PN receipt for the same message wins the PK conflict.
func TestMergeChatReceipts(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(pn, "P", 5, "pn msg"))
	receipt(t, s, pn, "P", lid, 3, 50) // LID recipient on a PN-chat message
	receipt(t, s, pn, "P", pn, 4, 60)  // conflict: PN row kept, gains the read time
	mustSave(t, s, msg(lid, "L", 10, "lid msg"))
	receipt(t, s, lid, "L", lid, 3, 70) // moves with the message, then rewritten
	mustSave(t, s, msg("g@g.us", "G", 1, "group"))
	receipt(t, s, "g@g.us", "G", lid, 2, 80) // other chat: MergeChat leaves it (RewriteSender's job)

	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if got := receiptRows(t, s, pn, "P"); !reflect.DeepEqual(got, []string{pn + "/0/50/60"}) {
		t.Fatalf("P receipts = %v", got)
	}
	if got := receiptRows(t, s, pn, "L"); !reflect.DeepEqual(got, []string{pn + "/0/70/0"}) {
		t.Fatalf("L receipts = %v", got)
	}
	if got := receiptRows(t, s, "g@g.us", "G"); !reflect.DeepEqual(got, []string{lid + "/80/0/0"}) {
		t.Fatalf("G receipts = %v", got)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key violations: %d", n)
	}
}
