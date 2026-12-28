package store

import (
	"errors"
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
	if err := s.SaveEvent(ev); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListEvents()
	if err != nil || len(got) != 1 {
		t.Fatalf("list=%+v err=%v", got, err)
	}
	if got[0].ID != "ev1" || got[0].Title != "Meetup" || !got[0].StartAt.Equal(start) || got[0].Going != 1 {
		t.Fatalf("got=%+v", got[0])
	}

	updated, err := s.SetEventRSVP("chat@s.whatsapp.net", "ev1", model.EventRSVPGoing)
	if err != nil {
		t.Fatal(err)
	}
	if updated.SelfRSVP != model.EventRSVPGoing || updated.Going != 2 {
		t.Fatalf("updated=%+v", updated)
	}

	// idempotent / change RSVP
	updated, err = s.SetEventRSVP("chat@s.whatsapp.net", "ev1", model.EventRSVPDeclined)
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

	_, err = s.SetEventRSVP("chat@s.whatsapp.net", "missing", model.EventRSVPGoing)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err=%v", err)
	}
}
