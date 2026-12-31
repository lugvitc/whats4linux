package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCalendarEventsSaveListAndRSVP(t *testing.T) {
	s := newTestStore(t)
	start := time.Unix(1700000000, 0)
	ev := model.CalendarEvent{
		ID: "ev1", ChatID: "chat@s.whatsapp.net", HostJID: "host@s.whatsapp.net", HostName: "Host",
		Title: "Meetup", Description: "desc", Location: "Here", StartAt: start,
		Invited: 3, Going: 1, SelfRSVP: model.EventRSVPNone,
	}
	if err := s.SaveMessage(model.Message{ID: ev.ID, ChatID: ev.ChatID, SenderID: ev.HostJID, At: ev.StartAt, Text: ev.Title, Kind: model.KindEvent, Event: &ev}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListEvents(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("list=%+v err=%v", got, err)
	}
	if got[0].ID != "ev1" || got[0].Title != "Meetup" || !got[0].StartAt.Equal(start) || got[0].Going != 1 {
		t.Fatalf("got=%+v", got[0])
	}

	updated, err := s.ApplyEventSenderRSVP("chat@s.whatsapp.net", "ev1", "me", model.EventRSVPGoing, "me", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if updated.SelfRSVP != model.EventRSVPGoing || updated.Going != 2 {
		t.Fatalf("updated=%+v", updated)
	}

	// idempotent / change RSVP
	updated, err = s.ApplyEventSenderRSVP("chat@s.whatsapp.net", "ev1", "me", model.EventRSVPDeclined, "me", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if updated.SelfRSVP != model.EventRSVPDeclined || updated.Going != 1 {
		t.Fatalf("updated2=%+v", updated)
	}

	one, err := s.Event("chat@s.whatsapp.net", "ev1")
	if err != nil || one.SelfRSVP != model.EventRSVPDeclined {
		t.Fatalf("one=%+v err=%v", one, err)
	}

	_, err = s.ApplyEventSenderRSVP("chat@s.whatsapp.net", "missing", "me", model.EventRSVPGoing, "me", time.Now())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err=%v", err)
	}
}

func TestCalendarEventSenderRSVPs(t *testing.T) {
	s := newTestStore(t)
	ev := model.CalendarEvent{ID: "ev2", ChatID: "g@g.us", HostJID: "host@s.whatsapp.net", Title: "Party", StartAt: time.Unix(1700000000, 0)}
	if err := s.SaveMessage(model.Message{ID: ev.ID, ChatID: ev.ChatID, SenderID: ev.HostJID, At: ev.StartAt, Text: ev.Title, Kind: model.KindEvent, Event: &ev}); err != nil {
		t.Fatal(err)
	}
	self := "me@s.whatsapp.net"
	got, err := s.ApplyEventSenderRSVP("g@g.us", "ev2", "a@s.whatsapp.net", model.EventRSVPGoing, self, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Going != 1 || got.Maybe != 0 || got.SelfRSVP != model.EventRSVPNone {
		t.Fatalf("after a going: %+v", got)
	}
	got, err = s.ApplyEventSenderRSVP("g@g.us", "ev2", "b@s.whatsapp.net", model.EventRSVPMaybe, self, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Going != 1 || got.Maybe != 1 {
		t.Fatalf("after b maybe: %+v", got)
	}
	// sender changes response
	got, err = s.ApplyEventSenderRSVP("g@g.us", "ev2", "a@s.whatsapp.net", model.EventRSVPDeclined, self, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Going != 0 || got.Maybe != 1 {
		t.Fatalf("after a declined: %+v", got)
	}
	// self response updates self_rsvp too
	got, err = s.ApplyEventSenderRSVP("g@g.us", "ev2", self, model.EventRSVPGoing, self, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.SelfRSVP != model.EventRSVPGoing || got.Going != 1 || got.Maybe != 1 {
		t.Fatalf("after self going: %+v", got)
	}
}

func TestCalendarLifecycle(t *testing.T) {
	s := newTestStore(t)
	at := time.Now().Truncate(time.Second)
	ev := model.CalendarEvent{ID: "event", ChatID: "123@g.us", Title: "Original", StartAt: at.Add(time.Hour), Going: 1}
	m := model.Message{ID: ev.ID, ChatID: ev.ChatID, SenderID: "123@s.whatsapp.net", At: at, Text: ev.Title, Kind: model.KindEvent, Event: &ev}
	if err := s.SaveMessage(m); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			sender := fmt.Sprint(i)
			if _, err := s.ApplyEventSenderRSVP(ev.ChatID, ev.ID, sender, model.EventRSVPGoing, "me", at); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	ev.Title = "Edited"
	if err := s.ApplyEventEdit(ev, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	older := ev
	older.Title = "Outdated"
	if err := s.ApplyEventEdit(older, at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale edit: %v", err)
	}
	if _, err := s.RestoreEvent(older); err != nil {
		t.Fatal(err)
	}
	for _, ts := range []time.Time{at.Add(time.Minute), at, at.Add(time.Minute)} {
		response := model.EventRSVPMaybe
		if ts.Equal(at) {
			response = model.EventRSVPDeclined
		}
		if _, err := s.ApplyEventSenderRSVP(ev.ChatID, ev.ID, "1", response, "me", ts); err != nil {
			t.Fatal(err)
		}
	}
	found, err := s.EventsFor(ev.ChatID, []string{ev.ID})
	if got := found[ev.ID]; err != nil || got.Title != "Edited" || got.Going != 12 || got.Maybe != 1 {
		t.Fatalf("replay: %+v %v", got, err)
	}
	if msg, err := s.Message(ev.ChatID, ev.ID); err != nil || msg.Text != ev.Title {
		t.Fatalf("message: %+v %v", msg, err)
	}
	ev.Canceled = true
	if err := s.ApplyEventEdit(ev, at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyEventEdit(older, at.Add(3*time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resurrected cancellation: %v", err)
	}
	if _, err := s.ApplyEventSenderRSVP(ev.ChatID, ev.ID, "2", model.EventRSVPMaybe, "me", at); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("late RSVP: %v", err)
	}
	if err := s.MarkDeleted(ev.ChatID, ev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreEvent(older); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Event(ev.ChatID, ev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked event: %v", err)
	}
	if rows, err := s.EventGuests(t.Context(), ev.ChatID, ev.ID); err != nil || len(rows) != 0 {
		t.Fatalf("orphan guests: %+v %v", rows, err)
	}
}

func TestCalendarBackfill(t *testing.T) {
	s := newTestStore(t)
	m := model.Message{ChatID: "123@g.us", SenderID: "456@s.whatsapp.net", ID: "plain", At: time.Date(2026, 12, 28, 15, 0, 0, 0, time.Local), Kind: model.KindText, Text: "📅 A normal message\nMore text"}
	if err := s.SaveMessage(m); err != nil {
		t.Fatal(err)
	}
	m.ID = "legacy"
	m.Text = "📅 New Year\nFri, Jan 1 · 3:04 PM\n📍 Hall"
	if err := s.SaveMessage(m); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.ListEvents(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	evs, err := s.ListEvents(t.Context())
	if err != nil || len(evs) != 1 || !evs[0].Legacy || evs[0].StartAt.Year() != 2027 || evs[0].Location != "Hall" {
		t.Fatalf("import: %+v %v", evs, err)
	}
	ev := evs[0]
	ev.Title = "Real event"
	if _, err := s.RestoreEvent(ev); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Event(m.ChatID, m.ID); err != nil || got.Legacy || got.Title != ev.Title {
		t.Fatalf("upgrade: %+v %v", got, err)
	}
	if _, err := s.DeleteMessages(m.ChatID, []string{m.ID}); err != nil {
		t.Fatal(err)
	}
	if es, err := s.ListEvents(t.Context()); err != nil || len(es) != 0 {
		t.Fatalf("deleted: %+v %v", es, err)
	}
}

func TestCalendarPreviewUpgrade(t *testing.T) {
	for _, responses := range []bool{false, true} {
		s := newTestStore(t)
		m := model.Message{ChatID: "123@g.us", ID: "event", At: time.Now(), Kind: model.KindEvent, Text: "Lunch"}
		if err := s.SaveMessage(m); err != nil {
			t.Fatal(err)
		}
		if err := s.write(func(tx *sql.Tx) error {
			_, err := tx.Exec(`CREATE TABLE calendar_events AS SELECT '123@g.us' chat_jid,'event' id,'Host' host_name,'Lunch' title,'' description,'' location,'' join_link,0 is_call,0 canceled,42 start_at,0 end_at,0 invited,1 going,0 maybe,0 self_rsvp`)
			if err != nil {
				return err
			}
			if responses {
				if _, err := tx.Exec(`CREATE TABLE calendar_event_rsvps AS SELECT '123@g.us' chat_jid,'event' event_id,'me' sender_jid,1 rsvp,42 updated_at`); err != nil {
					return err
				}
			}
			return initCalendar(tx)
		}); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Event(m.ChatID, m.ID); err != nil || got.Title != m.Text {
			t.Fatalf("preview: %+v %v", got, err)
		}
		if gs, err := s.EventGuests(t.Context(), m.ChatID, m.ID); err != nil || len(gs) != boolInt(responses) {
			t.Fatalf("guests: %+v %v", gs, err)
		}
	}
}
