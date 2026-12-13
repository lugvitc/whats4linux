package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

const winChat = "win@s.whatsapp.net"

func msgIDs(msgs []model.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}

func mustMessage(t *testing.T, s *Store, id string) model.Message {
	t.Helper()
	m, err := s.Message(winChat, id)
	if err != nil {
		t.Fatalf("Message(%s): %v", id, err)
	}
	return m
}

func TestMessagesAfterCursorTiesAndSeq(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(winChat, "old", 10, "x"))
	for _, id := range []string{"c", "a", "d", "b"} { // one second, arrival order c a d b
		mustSave(t, s, msg(winChat, id, 50, "x"))
	}
	mustSave(t, s, msg(winChat, "new", 90, "x"))
	mustSave(t, s, msg("other@s.whatsapp.net", "z", 60, "x"))
	a := mustMessage(t, s, "a")
	cases := []struct {
		name      string
		limit     int
		after     model.Cursor
		want      []string
		wantNewer bool
	}{
		{"cursor of a stored message", 10, model.CursorOf(a), []string{"d", "b", "new"}, false},
		{"seq looked up by ID", 10, model.Cursor{At: a.At, ID: "a"}, []string{"d", "b", "new"}, false},
		{"limit reports newer", 2, model.CursorOf(a), []string{"d", "b"}, true},
		{"exact fit has no newer", 3, model.CursorOf(a), []string{"d", "b", "new"}, false},
		{"unknown ID compares by ID", 10, model.Cursor{At: a.At, ID: "bb"}, []string{"c", "d", "new"}, false},
		{"time only", 10, model.Cursor{At: time.Unix(10, 0)}, []string{"old", "c", "a", "d", "b", "new"}, false},
		{"before everything", 10, model.Cursor{At: time.Unix(0, 0)}, []string{"old", "c", "a", "d", "b", "new"}, false},
		{"at the newest", 10, model.CursorOf(mustMessage(t, s, "new")), []string{}, false},
		{"limit 0 clamps to 1", 0, model.Cursor{At: time.Unix(0, 0)}, []string{"old"}, true},
	}
	for _, c := range cases {
		got, newer, err := s.MessagesAfter(winChat, c.limit, c.after)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if ids := msgIDs(got); !reflect.DeepEqual(ids, c.want) || newer != c.wantNewer {
			t.Errorf("%s: got %q newer=%v, want %q newer=%v", c.name, ids, newer, c.want, c.wantNewer)
		}
	}
}

func TestMessagesAfterLimitCap(t *testing.T) {
	s := newTestStore(t)
	for i := 0; i < maxPage+3; i++ {
		mustSave(t, s, msg(winChat, fmt.Sprintf("m%03d", i), int64(i+1), "x"))
	}
	got, newer, err := s.MessagesAfter(winChat, maxPage+50, model.Cursor{At: time.Unix(0, 0)})
	if err != nil || len(got) != maxPage || !newer || got[0].ID != "m000" {
		t.Fatalf("cap: %d msgs newer=%v err=%v", len(got), newer, err)
	}
}

func TestMessagesAfterHidesHidden(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(winChat, "a", 1, "x"))
	h := msg(winChat, "h", 2, "")
	h.Kind = model.KindUnsupported
	mustSave(t, s, h)
	d := msg(winChat, "d", 3, "")
	d.Kind, d.Deleted = model.KindUnsupported, true // revoked: shown as deleted
	mustSave(t, s, d)
	e := msg(winChat, "e", 4, "bold")
	e.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
	mustSave(t, s, e)
	got, newer, err := s.MessagesAfter(winChat, 2, model.CursorOf(mustMessage(t, s, "a")))
	if err != nil || !reflect.DeepEqual(msgIDs(got), []string{"d", "e"}) || newer {
		t.Fatalf("got %q newer=%v err=%v", msgIDs(got), newer, err)
	}
	if got[0].Kind != model.KindDeleted || len(got[1].Entities) != 1 {
		t.Fatalf("rows not fully read: %+v", got)
	}
}

func TestMessagesAroundCentresTarget(t *testing.T) {
	s := newTestStore(t)
	for i := 0; i < 200; i++ { // all in one second: only seq orders them
		mustSave(t, s, msg(winChat, fmt.Sprintf("m%03d", 199-i), 1000, "x"))
	}
	// Saved in reverse ID order, so arrival order m199, m198, ..., m000.
	got, older, newer, err := s.MessagesAround(winChat, "m100", 25)
	if err != nil {
		t.Fatal(err)
	}
	ids := msgIDs(got)
	if len(ids) != 51 || ids[25] != "m100" || ids[0] != "m125" || ids[50] != "m075" || !older || !newer {
		t.Fatalf("window: %d msgs first=%s centre=%s last=%s older=%v newer=%v", len(ids), ids[0], ids[25], ids[len(ids)-1], older, newer)
	}
	for i := 1; i < len(got); i++ {
		if !model.CursorOf(got[i-1]).Before(model.CursorOf(got[i])) {
			t.Fatalf("not in timeline order at %d: %s, %s", i, got[i-1].ID, got[i].ID)
		}
	}
}

func TestMessagesAroundEdges(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(winChat, "zero", 0, "epoch"))
	for i := 1; i <= 5; i++ {
		mustSave(t, s, msg(winChat, fmt.Sprintf("m%d", i), int64(i*10), "x"))
	}
	cases := []struct {
		id        string
		radius    int
		want      []string
		wantNewer bool
	}{
		{"zero", 2, []string{"zero", "m1", "m2"}, true},
		{"m1", 2, []string{"zero", "m1", "m2", "m3"}, true},
		{"m5", 2, []string{"m3", "m4", "m5"}, false},
		{"m3", 10, []string{"zero", "m1", "m2", "m3", "m4", "m5"}, false},
		{"m3", 2, []string{"m1", "m2", "m3", "m4", "m5"}, false},
	}
	for _, c := range cases {
		got, older, newer, err := s.MessagesAround(winChat, c.id, c.radius)
		if err != nil {
			t.Fatalf("%s: %v", c.id, err)
		}
		// Older paging is always worth trying: stored rows or the phone's history.
		if ids := msgIDs(got); !reflect.DeepEqual(ids, c.want) || !older || newer != c.wantNewer {
			t.Errorf("%s/%d: got %q older=%v newer=%v, want %q older=true newer=%v", c.id, c.radius, ids, older, newer, c.want, c.wantNewer)
		}
	}
}

func TestMessagesAroundMissingOrHidden(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(winChat, "a", 1, "x"))
	h := msg(winChat, "h", 2, "")
	h.Kind = model.KindUnsupported
	mustSave(t, s, h)
	mustSave(t, s, msg(winChat, "del", 3, "gone soon"))
	if err := s.MarkDeleted(winChat, "del"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"missing", "h", ""} {
		if _, _, _, err := s.MessagesAround(winChat, id, 5); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v, want ErrNotFound", id, err)
		}
	}
	if _, _, _, err := s.MessagesAround("other@s.whatsapp.net", "a", 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong chat: %v, want ErrNotFound", err)
	}
	got, _, _, err := s.MessagesAround(winChat, "del", 5)
	if err != nil || !reflect.DeepEqual(msgIDs(got), []string{"a", "del"}) || got[1].Kind != model.KindDeleted {
		t.Fatalf("deleted target: %q %v", msgIDs(got), err)
	}
}

func TestMessagesAroundRadiusClamp(t *testing.T) {
	s := newTestStore(t)
	for i := 0; i < 120; i++ {
		mustSave(t, s, msg(winChat, fmt.Sprintf("m%03d", i), int64(i+1), "x"))
	}
	cases := map[int]int{0: DefaultWindowRadius, -4: DefaultWindowRadius, 1: 1, 7: 7, MaxWindowRadius: MaxWindowRadius, MaxWindowRadius + 1: MaxWindowRadius, 1 << 30: MaxWindowRadius}
	for radius, want := range cases {
		got, _, _, err := s.MessagesAround(winChat, "m060", radius)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2*want+1 {
			t.Errorf("radius %d: %d msgs, want %d", radius, len(got), 2*want+1)
		}
	}
}

func TestWindowClosedStore(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(winChat, "a", 1, "x"))
	mustSave(t, s, msg(winChat, "b", 2, "x"))
	if _, _, err := s.MessagesAfter(winChat, 5, model.Cursor{At: time.Unix(1, 0), ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.MessagesAfter(winChat, 5, model.Cursor{At: time.Unix(0, 0)}); err == nil {
		t.Error("MessagesAfter on a closed store succeeded")
	}
	if _, _, err := s.MessagesAfter(winChat, 5, model.Cursor{At: time.Unix(1, 0), ID: "a"}); err == nil {
		t.Error("MessagesAfter (seq lookup) on a closed store succeeded")
	}
	if _, _, _, err := s.MessagesAround(winChat, "a", 5); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("MessagesAround on a closed store: %v", err)
	}
}

func TestWindowCorruptRows(t *testing.T) {
	t.Run("after scan", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(winChat, "a", 1, "x"))
		mustSave(t, s, msg(winChat, "b", 2, "x"))
		mustExec(t, s, `UPDATE messages SET status = 'x' WHERE id = 'b'`)
		if _, _, err := s.MessagesAfter(winChat, 5, model.Cursor{At: time.Unix(0, 0)}); err == nil {
			t.Fatal("corrupt row: no error")
		}
		if _, _, _, err := s.MessagesAround(winChat, "a", 5); err == nil {
			t.Fatal("corrupt newer row: no error")
		}
	})
	t.Run("older scan", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(winChat, "a", 1, "x"))
		mustSave(t, s, msg(winChat, "b", 2, "x"))
		mustExec(t, s, `UPDATE messages SET status = 'x' WHERE id = 'a'`)
		if _, _, _, err := s.MessagesAround(winChat, "b", 5); err == nil {
			t.Fatal("corrupt older row: no error")
		}
	})
	t.Run("entities", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(winChat, "a", 1, "x"))
		e := msg(winChat, "b", 2, "bold")
		e.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
		mustSave(t, s, e)
		mustExec(t, s, `UPDATE message_entities SET offset = 'x'`)
		if _, _, err := s.MessagesAfter(winChat, 5, model.Cursor{At: time.Unix(0, 0)}); err == nil {
			t.Fatal("corrupt entity: no error")
		}
	})
}
