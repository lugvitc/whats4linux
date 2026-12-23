package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestSaveAndPage(t *testing.T) {
	s := newTestStore(t)
	const total = 500
	r := rand.New(rand.NewPCG(1, 2))
	perm := r.Perm(total)
	var all []model.Message
	for i := range total {
		// Groups of three share a timestamp; IDs are shuffled so ID order
		// differs from insertion (arrival) order within a timestamp, which
		// is the order the store keeps.
		m := msg("chat", fmt.Sprintf("id%04d", perm[i]), int64(1_700_000_000+i/3), fmt.Sprint(i))
		all = append(all, m)
	}
	// Insert in random order; the arrival sequence follows it.
	for k, i := range r.Perm(total) {
		mustSave(t, s, all[i])
		all[i].Seq = int64(k + 1)
	}
	mustSave(t, s, msg("other", "id0000", 1_800_000_000, "other chat"))
	sort.Slice(all, func(i, j int) bool { return model.CursorOf(all[i]).Before(model.CursorOf(all[j])) })

	var got []model.Message
	var cur *model.Cursor
	pages := 0
	for {
		page, err := s.Messages("chat", 50, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		pages++
		if len(page) > 50 {
			t.Fatalf("page of %d", len(page))
		}
		for i := 1; i < len(page); i++ {
			if !model.CursorOf(page[i-1]).Before(model.CursorOf(page[i])) {
				t.Fatalf("page not oldest->newest at %d: %v / %v", i, page[i-1].ID, page[i].ID)
			}
		}
		got = append(append([]model.Message{}, page...), got...)
		c := model.CursorOf(page[0])
		if pages%2 == 0 {
			c.Seq = 0 // an ID-only cursor: the store looks the sequence up
		}
		cur = &c
	}
	if pages != total/50 {
		t.Fatalf("pages = %d", pages)
	}
	if len(got) != total {
		t.Fatalf("got %d messages, want %d", len(got), total)
	}
	seen := map[string]bool{}
	for i := range got {
		if seen[got[i].ID] {
			t.Fatalf("duplicate %s", got[i].ID)
		}
		seen[got[i].ID] = true
		if got[i].ID != all[i].ID || !got[i].At.Equal(all[i].At) || got[i].Text != all[i].Text || got[i].Seq != all[i].Seq {
			t.Fatalf("at %d got %s@%v want %s@%v", i, got[i].ID, got[i].At, all[i].ID, all[i].At)
		}
		if got[i].ChatID != "chat" {
			t.Fatalf("chat leak: %+v", got[i])
		}
	}
}

func TestMessagesLimitClamp(t *testing.T) {
	s := newTestStore(t)
	for i := range 230 {
		mustSave(t, s, msg("c", fmt.Sprintf("%03d", i), int64(i), "x"))
	}
	for _, tc := range []struct{ limit, want int }{{-5, 1}, {0, 1}, {1, 1}, {200, 200}, {201, 200}, {1 << 30, 200}} {
		got, err := s.Messages("c", tc.limit, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tc.want {
			t.Errorf("limit %d -> %d, want %d", tc.limit, len(got), tc.want)
		}
		if got[len(got)-1].ID != "229" {
			t.Errorf("limit %d: newest = %s", tc.limit, got[len(got)-1].ID)
		}
	}
	empty, err := s.Messages("none", 10, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty chat: %v %v", empty, err)
	}
	c := model.Cursor{At: time.Unix(0, 0), ID: "000"}
	if before, err := s.Messages("c", 10, &c); err != nil || len(before) != 0 {
		t.Fatalf("before oldest: %v %v", before, err)
	}
}

func TestSaveMessageRoundTrip(t *testing.T) {
	s := newTestStore(t)
	in := model.Message{
		ID: "ABC", ChatID: "g@g.us", SenderID: "u@s.whatsapp.net", SenderName: "ignored",
		FromMe: true, At: time.Unix(1_700_000_123, 0), Kind: model.KindImage,
		Text: "héllo *wörld* 🎉", Status: model.StatusDelivered, Edited: true, Forwarded: true,
		Entities: []model.Entity{
			{Type: 1, Offset: 7, Length: 6},
			{Type: 10, Offset: 0, Length: 6, Data: "u@s.whatsapp.net"},
		},
		ReplyToID: "Q1", ReplyToSender: "q@s.whatsapp.net",
	}
	mustSave(t, s, in)
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, file_name) VALUES ('g@g.us', 'ABC', 1, 'photo.jpg')`)
	got, err := s.Message("g@g.us", "ABC")
	if err != nil {
		t.Fatal(err)
	}
	want := in
	want.SenderName = ""
	want.FileName = "photo.jpg"
	want.Seq = 1
	want.ForwardingScore = 1 // a forward with no known score counts once
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip\n got %+v\nwant %+v", got, want)
	}
	page, err := s.Messages("g@g.us", 10, nil)
	if err != nil || len(page) != 1 || !reflect.DeepEqual(page[0], want) {
		t.Fatalf("Messages round trip: %+v %v", page, err)
	}
	plain := msg("g@g.us", "P", 1, "plain")
	mustSave(t, s, plain)
	if got, _ := s.Message("g@g.us", "P"); got.Entities != nil || got.FileName != "" {
		t.Fatalf("plain message: %+v", got)
	}
}

func TestSaveMessageValidation(t *testing.T) {
	s := newTestStore(t)
	if err := s.SaveMessage(msg("", "1", 1, "x")); err == nil {
		t.Fatal("empty chat must fail")
	}
	if err := s.SaveMessage(msg("c", "", 1, "x")); err == nil {
		t.Fatal("empty id must fail")
	}
	if err := s.EditMessage("", "1", "x", nil); err == nil {
		t.Fatal("EditMessage empty chat must fail")
	}
	if err := s.MarkDeleted("c", ""); err == nil {
		t.Fatal("MarkDeleted empty id must fail")
	}
	// Out-of-range entities are dropped, valid ones kept in order.
	m := msg("c", "1", 1, "abcdef")
	m.Entities = []model.Entity{
		{Type: 1, Offset: -1, Length: 2},
		{Type: 2, Offset: 0, Length: 0},
		{Type: 3, Offset: 4, Length: 3},
		{Type: 4, Offset: 2, Length: 2},
		{Type: 5, Offset: 7, Length: 1},
		{Type: 6, Offset: 0, Length: 6},
	}
	mustSave(t, s, m)
	got, _ := s.Message("c", "1")
	want := []model.Entity{{Type: 4, Offset: 2, Length: 2}, {Type: 6, Offset: 0, Length: 6}}
	if !reflect.DeepEqual(got.Entities, want) {
		t.Fatalf("entities = %+v, want %+v", got.Entities, want)
	}
	// Very long text and many entities survive intact.
	long := strings.Repeat("é", 100_000)
	m2 := msg("c", "long", 2, long)
	for i := range 1000 {
		m2.Entities = append(m2.Entities, model.Entity{Type: 1, Offset: i * 2, Length: 2})
	}
	mustSave(t, s, m2)
	got2, _ := s.Message("c", "long")
	if got2.Text != long || len(got2.Entities) != 1000 || got2.Entities[999].Offset != 1998 {
		t.Fatalf("long message: len=%d ents=%d", len(got2.Text), len(got2.Entities))
	}
	// Unicode / quote-heavy IDs and JIDs are just data.
	odd := msg(`c'"; DROP TABLE messages;--`, `id'"`, 3, "x")
	mustSave(t, s, odd)
	if _, err := s.Message(odd.ChatID, odd.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEntitiesReplacedOnSave(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "1", 1, "bold italic")
	m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 4}, {Type: 2, Offset: 5, Length: 6}}
	mustSave(t, s, m)
	m.Text = "strike"
	m.Entities = []model.Entity{{Type: 3, Offset: 0, Length: 6}}
	mustSave(t, s, m)
	got, _ := s.Message("c", "1")
	if got.Text != "strike" || !reflect.DeepEqual(got.Entities, m.Entities) {
		t.Fatalf("after resave: %+v", got)
	}
	m.Entities = nil
	mustSave(t, s, m)
	if n := count(t, s, `SELECT COUNT(*) FROM message_entities`); n != 0 {
		t.Fatalf("entities left: %d", n)
	}
}

func TestSaveMessageUpsertKeepsProgress(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "1", 1, "x")
	m.Status = model.StatusRead
	mustSave(t, s, m)
	m.Status = model.StatusSent
	m.Text = "y"
	mustSave(t, s, m)
	got, _ := s.Message("c", "1")
	if got.Status != model.StatusRead || got.Text != "y" {
		t.Fatalf("resave downgraded status or skipped text: %+v", got)
	}
	m.Status = model.StatusPlayed
	mustSave(t, s, m)
	if got, _ := s.Message("c", "1"); got.Status != model.StatusPlayed {
		t.Fatalf("resave must advance status: %v", got.Status)
	}

	// A revoked message stays revoked when re-delivered (e.g. history sync).
	if err := s.MarkDeleted("c", "1"); err != nil {
		t.Fatal(err)
	}
	m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 1}}
	mustSave(t, s, m)
	got, _ = s.Message("c", "1")
	if !got.Deleted || got.Text != "" || got.Entities != nil {
		t.Fatalf("revoked message resurrected: %+v", got)
	}

	// Saving an already-deleted message stores no text or entities.
	d := msg("c", "2", 2, "secret")
	d.Deleted = true
	d.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 1}}
	mustSave(t, s, d)
	got, _ = s.Message("c", "2")
	if !got.Deleted || got.Text != "" || got.Entities != nil {
		t.Fatalf("deleted save: %+v", got)
	}
}

func TestEdit(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "1", 1, "old *text*")
	m.Entities = []model.Entity{{Type: 1, Offset: 4, Length: 4}}
	mustSave(t, s, m)
	ents := []model.Entity{{Type: 2, Offset: 0, Length: 3}, {Type: 3, Offset: 9, Length: 99}}
	if err := s.EditMessage("c", "1", "new text!", ents); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Message("c", "1")
	if got.Text != "new text!" || !got.Edited || !reflect.DeepEqual(got.Entities, ents[:1]) {
		t.Fatalf("after edit: %+v", got)
	}
	if err := s.EditMessage("c", "missing", "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edit missing: %v", err)
	}
	if err := s.EditMessage("other", "1", "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edit wrong chat: %v", err)
	}
	if err := s.MarkDeleted("c", "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditMessage("c", "1", "zombie", ents); err != nil {
		t.Fatalf("edit of revoked message: %v", err)
	}
	if got, _ := s.Message("c", "1"); got.Text != "" || got.Entities != nil {
		t.Fatalf("edit resurrected revoked message: %+v", got)
	}
}

func TestMarkDeleted(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "1", 1, "secret")
	m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 6}}
	mustSave(t, s, m)
	mustSave(t, s, msg("c", "2", 2, "keep"))
	if err := s.MarkDeleted("c", "1"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Message("c", "1")
	if !got.Deleted || got.Text != "" || got.Entities != nil {
		t.Fatalf("after MarkDeleted: %+v", got)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_entities WHERE message_id = '1'`); n != 0 {
		t.Fatalf("entities left: %d", n)
	}
	if got, _ := s.Message("c", "2"); got.Deleted || got.Text != "keep" {
		t.Fatalf("other message touched: %+v", got)
	}
	if err := s.MarkDeleted("c", "1"); err != nil {
		t.Fatalf("idempotent MarkDeleted: %v", err)
	}
	if err := s.MarkDeleted("c", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestSetStatusNeverDowngrades(t *testing.T) {
	statuses := []model.MessageStatus{
		model.StatusPending, model.StatusSent, model.StatusDelivered,
		model.StatusRead, model.StatusPlayed, model.StatusFailed, model.StatusUnconfirmed,
	}
	advances := func(cur, next model.MessageStatus) bool {
		if next == model.StatusFailed || next == model.StatusUnconfirmed {
			return cur == model.StatusPending
		}
		if cur == model.StatusUnconfirmed {
			return next >= model.StatusSent && next <= model.StatusPlayed
		}
		return next > cur
	}
	s := newTestStore(t)
	for _, cur := range statuses {
		for _, next := range statuses {
			id := fmt.Sprintf("%d-%d", cur, next)
			m := msg("c", id, 1, "x")
			m.Status = cur
			mustSave(t, s, m)
			if err := s.SetStatus("c", []string{id}, next); err != nil {
				t.Fatal(err)
			}
			got, _ := s.Message("c", id)
			want := cur
			if advances(cur, next) {
				want = next
			}
			if got.Status != want {
				t.Errorf("%v -> %v: got %v, want %v", cur, next, got.Status, want)
			}
		}
	}
	// Batch update, unknown IDs ignored, other chats untouched.
	for _, id := range []string{"a", "b"} {
		mustSave(t, s, msg("d", id, 1, "x"))
		mustSave(t, s, msg("e", id, 1, "x"))
	}
	if err := s.SetStatus("d", []string{"a", "b", "zzz"}, model.StatusRead); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if got, _ := s.Message("d", id); got.Status != model.StatusRead {
			t.Errorf("d/%s = %v", id, got.Status)
		}
		if got, _ := s.Message("e", id); got.Status != model.StatusPending {
			t.Errorf("e/%s = %v", id, got.Status)
		}
	}
	if err := s.SetStatus("d", nil, model.StatusRead); err != nil {
		t.Fatalf("empty ids: %v", err)
	}
	// More IDs than SQLite's variable limit are handled in chunks.
	many := make([]string, 0, 1200)
	for i := range 1200 {
		id := fmt.Sprintf("m%04d", i)
		many = append(many, id)
		mustSave(t, s, msg("big", id, 1, "x"))
	}
	if err := s.SetStatus("big", many, model.StatusDelivered); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM messages WHERE chat_jid = 'big' AND status = ?`, int(model.StatusDelivered)); n != 1200 {
		t.Fatalf("chunked update = %d", n)
	}
}

func TestMarkInterruptedSends(t *testing.T) {
	s := newTestStore(t)
	for _, m := range []model.Message{
		{ID: "own", ChatID: "c", FromMe: true, Status: model.StatusPending},
		{ID: "other", ChatID: "c", FromMe: false, Status: model.StatusPending},
		{ID: "sent", ChatID: "c", FromMe: true, Status: model.StatusSent},
	} {
		mustSave(t, s, m)
	}
	if err := s.MarkInterruptedSends(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]model.MessageStatus{"own": model.StatusUnconfirmed, "other": model.StatusPending, "sent": model.StatusSent} {
		got, err := s.Message("c", id)
		if err != nil || got.Status != want {
			t.Fatalf("%s: status %v, err %v", id, got.Status, err)
		}
	}
}

func TestMessageNotFound(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Message("c", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestEntitiesOnRuneBoundaries(t *testing.T) {
	s := newTestStore(t)
	text := "héllo 👍 x" // é is 2 bytes at 1..3, 👍 is 4 bytes at 7..11
	ok := msg("c", "ok", 1, text)
	ok.Entities = []model.Entity{{Type: 1, Offset: 1, Length: 2}, {Type: 2, Offset: 7, Length: 4}}
	mustSave(t, s, ok)

	bad := []model.Entity{
		{Type: 1, Offset: 2, Length: 1}, // starts inside é
		{Type: 1, Offset: 0, Length: 2}, // ends inside é
		{Type: 1, Offset: 8, Length: 3}, // starts inside 👍
		{Type: 1, Offset: 7, Length: 2}, // ends inside 👍
	}
	for i, e := range bad {
		m := msg("c", "bad", 2, text)
		m.Entities = []model.Entity{e}
		err := s.SaveMessage(m)
		if !errors.Is(err, ErrInvalidEntity) {
			t.Fatalf("SaveMessage bad[%d] err = %v, want ErrInvalidEntity", i, err)
		}
		if _, err := s.Message("c", "bad"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("rejected message stored: %v", err)
		}
		if err := s.EditMessage("c", "ok", text, []model.Entity{e}); !errors.Is(err, ErrInvalidEntity) {
			t.Fatalf("EditMessage bad[%d] err = %v, want ErrInvalidEntity", i, err)
		}
	}
	got, _ := s.Message("c", "ok")
	if got.Edited || len(got.Entities) != 2 {
		t.Fatalf("rejected edit changed the message: %+v", got)
	}
	// A deleted message ignores its entities, so no validation error.
	del := msg("c", "del", 3, text)
	del.Deleted = true
	del.Entities = []model.Entity{bad[0]}
	mustSave(t, s, del)
	// Out-of-range entities are still dropped silently (not rejected).
	oor := msg("c", "oor", 4, text)
	oor.Entities = []model.Entity{{Type: 1, Offset: 100, Length: 1}}
	mustSave(t, s, oor)
}
