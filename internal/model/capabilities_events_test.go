package model

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCalendarEventDraft(t *testing.T) {
	ev := CalendarEvent{Title: "Design review", StartAt: time.Now().Truncate(time.Second), HasReminder: true, ReminderOffsetSec: 7200, ExtraGuestsAllowed: true, IsCall: true, JoinLink: "https://call.whatsapp.com/video/" + testCallToken}
	n := ev.Draft()
	if err := n.Validate(); err != nil || !n.IsCall || !n.HasReminder || !n.ExtraGuestsAllowed || n.ReminderOffsetSec != 7200 {
		t.Fatalf("draft lost fields %+v %v", n, err)
	}
	for _, modify := range []func(*NewEvent){
		func(e *NewEvent) { e.Title = " \t " },
		func(e *NewEvent) { e.Title = strings.Repeat("a", 101) },
		func(e *NewEvent) { e.Description = "\xff" },
		func(e *NewEvent) { e.EndAt = e.StartAt.Add(time.Millisecond) },
		func(e *NewEvent) { e.StartAt = time.Time{} },
		func(e *NewEvent) { e.JoinLink = "https://call.whatsapp.com/video/" },
		func(e *NewEvent) { e.JoinLink = "file:///tmp/video" },
		func(e *NewEvent) { e.JoinLink = "https://example.org/video/" + testCallToken },
		func(e *NewEvent) { e.JoinLink += "#\r\nEND:VEVENT" },
	} {
		draft := n
		modify(&draft)
		if err := draft.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid draft %+v", draft)
		}
	}
}
