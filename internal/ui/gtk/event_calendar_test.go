package gtkui

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestEventCalendar(t *testing.T) {
	start := time.Date(2026, 12, 28, 19, 0, 0, 0, time.FixedZone("Local", 19800))
	ev := model.CalendarEvent{ID: "abc", ChatID: "group@g.us", StartAt: start, EndAt: start.Add(time.Hour),
		Title: "Call, team; one", Description: strings.Repeat("🎉", 30) + "\r\nEND:VEVENT\nBEGIN:VEVENT", Location: "Room\\2",
		JoinLink: "https://call.whatsapp.com/video/AAAAAAAAAAAAAAAAAAAAAA"}
	raw := eventCalendar(ev, start)
	if !utf8.ValidString(raw) {
		t.Fatal("split UTF-8")
	}
	for _, line := range strings.Split(raw, "\r\n") {
		if len(line) > 75 || strings.ContainsAny(line, "\r\n") {
			t.Fatalf("bad line %q", line)
		}
	}
	data := strings.ReplaceAll(raw, "\r\n ", "")
	for _, want := range []string{"DTSTART:20261228T133000Z\r\n", "DTEND:20261228T143000Z\r\n", "SUMMARY:Call\\, team\\; one", "LOCATION:Room\\\\2", "\\nEND:VEVENT\\nBEGIN:VEVENT", "URL:" + ev.JoinLink} {
		if !strings.Contains(data, want) {
			t.Fatalf("missing %q in %s", want, data)
		}
	}
	if strings.Count(data, "\r\nBEGIN:VEVENT\r\n") != 1 || strings.Contains(data, ev.ChatID) {
		t.Fatalf("unexpected calendar contents %s", data)
	}
}

// Whoever sends an event writes its link. It must not add lines to the file.
func TestEventCalendarHostileLink(t *testing.T) {
	start := time.Date(2027, 1, 3, 9, 0, 0, 0, time.UTC)
	for _, tail := range []string{"#\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nSUMMARY:Another", "#\nATTENDEE:x", "#\rATTENDEE:x", "?a=b", "#"} {
		ev := model.CalendarEvent{ID: "abc", ChatID: "group@g.us", StartAt: start, Title: "Call", JoinLink: "https://call.whatsapp.com/video/AAAAAAAAAAAAAAAAAAAAAA" + tail}
		want := ev
		want.JoinLink = ""
		if raw := eventCalendar(ev, start); raw != eventCalendar(want, start) {
			t.Errorf("link with %q got into the file:\n%s", tail, raw)
		}
	}
}

func TestEventFilters(t *testing.T) {
	now := time.Now()
	future := now.Add(time.Hour)
	rows := []model.CalendarEvent{
		{ID: "cancelled", Canceled: true, StartAt: future},
		{ID: "finished", StartAt: now.Add(-time.Hour)},
		{ID: "host", FromMe: true, StartAt: future, IsCall: true},
		{ID: "legacy", Legacy: true, StartAt: future},
		{ID: "ongoing", StartAt: now.Add(-time.Hour), EndAt: future, ChatName: "Remote team"},
		{ID: "answer", StartAt: future, JoinLink: "https://call.whatsapp.com/voice/AAAAAAAAAAAAAAAAAAAAAA", SelfRSVP: model.EventRSVPMaybe},
	}
	up, past := partitionEvents(rows, eventsFilterAll, "", now)
	if len(up) != 4 || len(past) != 2 || up[0].ID != "ongoing" {
		t.Fatalf("upcoming %v past %v", up, past)
	}
	up, past = partitionEvents(rows, eventsFilterNotResponded, "", now)
	if len(up) != 1 || len(past) != 0 || up[0].ID != "ongoing" {
		t.Fatalf("not responded %v past %v", up, past)
	}
	up, _ = partitionEvents(rows, eventsFilterScheduledCalls, "", now)
	if len(up) != 2 {
		t.Fatalf("scheduled calls: %v", up)
	}
	up, _ = partitionEvents(rows, eventsFilterAll, "remote", now)
	if len(up) != 1 || up[0].ID != "ongoing" {
		t.Fatal("chat search")
	}
}
