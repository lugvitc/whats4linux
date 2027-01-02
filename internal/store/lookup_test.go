package store

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestChatByJID(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Chat("nope@s.whatsapp.net"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing chat: %v", err)
	}
	m := msg("a@s.whatsapp.net", "1", 100, "hi")
	mustSave(t, s, m)
	if err := s.TouchChat(m.ChatID, m.ID, m.At, true); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ChatPatch{JID: m.ChatID, MutedUntil: ptr(MuteForever)}); err != nil {
		t.Fatal(err)
	}
	mustArchive(t, s, m.ChatID, true, time.Time{})
	if err := s.UpsertChat(ChatPatch{JID: "b@s.whatsapp.net"}); err != nil {
		t.Fatal(err)
	}
	c, err := s.Chat(m.ChatID)
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	var fromAll model.Chat
	for _, x := range all {
		if x.ID == m.ChatID {
			fromAll = x
		}
	}
	if !reflect.DeepEqual(c, fromAll) {
		t.Fatalf("Chat = %+v, Chats has %+v", c, fromAll)
	}
	if c.LastMessage != "hi" || c.Unread != 1 || !c.Archived || !c.Muted || !c.LastAt.Equal(time.Unix(100, 0)) {
		t.Fatalf("unexpected chat %+v", c)
	}
	// SQL metacharacters are bound, not interpolated.
	if _, err := s.Chat("x' OR '1'='1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("injection-shaped JID: %v", err)
	}
	mustExec(t, s, `DROP TABLE messages`)
	if _, err := s.Chat(m.ChatID); err == nil {
		t.Fatal("query error not reported")
	}
}

func TestHasMessage(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("a@s.whatsapp.net", "1", 1, "x"))
	if ok, err := s.HasMessage("a@s.whatsapp.net", "1"); err != nil || !ok {
		t.Fatalf("stored: %v %v", ok, err)
	}
	if err := s.MarkDeleted("a@s.whatsapp.net", "1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasMessage("a@s.whatsapp.net", "1"); err != nil || !ok {
		t.Fatalf("deleted still stored: %v %v", ok, err)
	}
	for _, k := range [][2]string{{"a@s.whatsapp.net", "2"}, {"b@s.whatsapp.net", "1"}, {"", ""}} {
		if ok, err := s.HasMessage(k[0], k[1]); err != nil || ok {
			t.Fatalf("%v: %v %v", k, ok, err)
		}
	}
	mustExec(t, s, `DROP TABLE message_entities`)
	mustExec(t, s, `DROP TABLE messages`)
	if _, err := s.HasMessage("a@s.whatsapp.net", "1"); err == nil {
		t.Fatal("query error not reported")
	}
}

func TestLIDParticipants(t *testing.T) {
	s := newTestStore(t)
	if got, err := s.LIDParticipants(); err != nil || got != nil {
		t.Fatalf("empty store: %v %v", got, err)
	}
	at := time.Unix(10, 0)
	m := msg("g@g.us", "1", 1, "x")
	m.SenderID, m.ReplyToID, m.ReplyToSender = "1@lid", "q", "2@lid"
	mustSave(t, s, m)
	m2 := msg("g@g.us", "2", 2, "y")
	m2.SenderID = "9@s.whatsapp.net"
	mustSave(t, s, m2)
	if err := s.AddReaction("g@g.us", "1", "3@lid", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyMessagePin("g@g.us", "1", "4@lid", true, at, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPollVote("g@g.us", "1", "5@lid", []string{"a"}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.CallStarted("c", "6@lid", "7@lid", "incoming", "ringing", at, false); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReaction("g@g.us", "2", "1@lid", "🔥"); err != nil { // duplicate LID
		t.Fatal(err)
	}
	got, err := s.LIDParticipants()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1@lid", "2@lid", "3@lid", "4@lid", "5@lid", "6@lid", "7@lid"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	mustExec(t, s, `DROP TABLE call_history`)
	if _, err := s.LIDParticipants(); err == nil {
		t.Fatal("query error not reported")
	}
}

func TestAdvanceStatusReportsChanges(t *testing.T) {
	s := newTestStore(t)
	for _, id := range []string{"a", "b", "c"} {
		mustSave(t, s, msg("x@s.whatsapp.net", id, 1, id))
	}
	if err := s.SetStatus("x@s.whatsapp.net", []string{"b"}, model.StatusRead); err != nil {
		t.Fatal(err)
	}
	got, err := s.AdvanceStatus("x@s.whatsapp.net", []string{"a", "b", "c", "missing"}, model.StatusDelivered)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("changed = %v (b is already read, missing is unknown)", got)
	}
	if got, err := s.AdvanceStatus("x@s.whatsapp.net", []string{"a"}, model.StatusDelivered); err != nil || len(got) != 0 {
		t.Fatalf("repeat: %v %v", got, err)
	}
	if got, err := s.AdvanceStatus("x@s.whatsapp.net", nil, model.StatusRead); err != nil || got != nil {
		t.Fatalf("empty: %v %v", got, err)
	}
	many := make([]string, 1200)
	for i := range many {
		many[i] = fmt.Sprint("m", i)
		mustSave(t, s, msg("y@s.whatsapp.net", many[i], 1, "x"))
	}
	if got, err := s.AdvanceStatus("y@s.whatsapp.net", many, model.StatusSent); err != nil || len(got) != 1200 {
		t.Fatalf("chunked: %d %v", len(got), err)
	}
	mustExec(t, s, `DROP TABLE message_entities`)
	mustExec(t, s, `DROP TABLE messages`)
	if _, err := s.AdvanceStatus("x@s.whatsapp.net", []string{"a"}, model.StatusRead); err == nil {
		t.Fatal("error not reported")
	}
}
