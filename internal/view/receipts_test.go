package view

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func rt(h, m int) time.Time { return time.Date(2026, 12, 12, h, m, 0, 0, time.UTC) }

func titles(ss []ReceiptSection) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Title)
	}
	return out
}

func names(s ReceiptSection) []string {
	var out []string
	for _, r := range s.Rows {
		out = append(out, r.Name)
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestReceiptSections(t *testing.T) {
	info := model.MessageInfo{ChatID: "g@g.us", Recipients: []model.RecipientStatus{
		{JID: "1", Name: "Zed", Status: model.StatusRead, ReadAt: rt(10, 0), DeliveredAt: rt(9, 59)},
		{JID: "2", Name: "amy", Status: model.StatusRead, ReadAt: rt(10, 5)},
		{JID: "3", Name: "Bob", Status: model.StatusDelivered, DeliveredAt: rt(9, 58)},
		{JID: "4", Name: "Cat", Status: model.StatusSent},
		{JID: "5", Name: "Dan", Status: model.StatusPlayed, PlayedAt: rt(10, 7), ReadAt: rt(10, 6)},
		{JID: "6", Name: "Eve", Status: model.StatusPending},
		{JID: "7", Name: "Fay", Status: model.StatusFailed},
		{JID: "8", Name: "Gus", Status: model.StatusDelivered}, // time unknown
		{JID: "9", Name: "Hal", Status: model.StatusSent, DeliveredAt: rt(9, 0)},
		{JID: "10", Name: "ann", Status: model.StatusRead, ReadAt: rt(10, 0)},
	}}
	got := ReceiptSections(info)
	if !eq(titles(got), []string{"Read by", "Played by", "Delivered to", "Sent to"}) {
		t.Fatalf("%v", titles(got))
	}
	// newest first, tie by name case-insensitively
	if !eq(names(got[0]), []string{"Dan", "amy", "ann", "Zed"}) {
		t.Fatalf("read: %v", names(got[0]))
	}
	if !eq(names(got[1]), []string{"Dan"}) {
		t.Fatalf("played: %v", names(got[1]))
	}
	// Zed (read, delivered known), Bob 9:58, Hal 9:00 (delivered time known despite Sent), Gus unknown last
	if !eq(names(got[2]), []string{"Zed", "Bob", "Hal", "Gus"}) {
		t.Fatalf("delivered: %v", names(got[2]))
	}
	if !eq(names(got[3]), []string{"Cat"}) {
		t.Fatalf("sent: %v", names(got[3]))
	}
}

func TestReceiptSectionsDirect(t *testing.T) {
	info := model.MessageInfo{ChatID: "a@s.whatsapp.net", Recipients: []model.RecipientStatus{
		{JID: "a@s.whatsapp.net", Name: "Amy", Status: model.StatusRead, ReadAt: rt(10, 5), DeliveredAt: rt(10, 1)},
	}}
	got := ReceiptSections(info)
	if !eq(titles(got), []string{"Read", "Delivered"}) {
		t.Fatalf("%v", titles(got))
	}
	info.Recipients[0] = model.RecipientStatus{Name: "Amy", Status: model.StatusSent}
	if got := ReceiptSections(info); !eq(titles(got), []string{"Sent"}) {
		t.Fatalf("%v", titles(got))
	}
	info.Recipients[0] = model.RecipientStatus{Name: "Amy", Status: model.StatusPlayed, PlayedAt: rt(10, 9)}
	if got := ReceiptSections(info); !eq(titles(got), []string{"Read", "Played"}) {
		t.Fatalf("%v", titles(got))
	}
}

func TestReceiptSectionsEmpty(t *testing.T) {
	if len(ReceiptSections(model.MessageInfo{})) != 0 {
		t.Fatal("empty")
	}
	if len(ReceiptSections(model.MessageInfo{ChatID: "g@g.us", Recipients: []model.RecipientStatus{{Status: model.StatusPending}}})) != 0 {
		t.Fatal("pending only")
	}
	// same JID, tie broken by JID
	got := ReceiptSections(model.MessageInfo{ChatID: "g@g.us", Recipients: []model.RecipientStatus{
		{JID: "b", Name: "X", Status: model.StatusSent}, {JID: "a", Name: "X", Status: model.StatusSent}}})
	if got[0].Rows[0].JID != "a" {
		t.Fatal("jid tiebreak")
	}
}

func TestRecipientTime(t *testing.T) {
	r := model.RecipientStatus{ReadAt: rt(1, 0), PlayedAt: rt(2, 0), DeliveredAt: rt(3, 0)}
	for title, want := range map[string]time.Time{
		TitleReadBy: r.ReadAt, TitleRead: r.ReadAt, TitlePlayedBy: r.PlayedAt, TitlePlayed: r.PlayedAt,
		TitleDeliveredTo: r.DeliveredAt, TitleDelivered: r.DeliveredAt, TitleSentTo: {}, TitleSent: {}, "x": {},
	} {
		if got := RecipientTime(title, r); !got.Equal(want) {
			t.Errorf("%s: %v", title, got)
		}
	}
}

func TestReceiptTime(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC) // Saturday
	cases := []struct {
		t    time.Time
		want string
	}{
		{time.Time{}, "—"},
		{rt(10, 2), "Today 10:02"},
		{time.Date(2026, 12, 11, 10, 2, 0, 0, time.UTC), "Yesterday 10:02"},
		{time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC), "Tuesday 23:59"},
		{time.Date(2026, 12, 6, 0, 1, 0, 0, time.UTC), "Sunday 00:01"},
		{time.Date(2026, 12, 5, 10, 2, 0, 0, time.UTC), "05/12/2026 10:02"},
		{time.Date(2025, 1, 2, 10, 2, 0, 0, time.UTC), "02/01/2025 10:02"},
		{time.Date(2026, 12, 13, 10, 2, 0, 0, time.UTC), "13/12/2026 10:02"}, // future
	}
	for _, c := range cases {
		if got := ReceiptTime(c.t, now); got != c.want {
			t.Errorf("%v: got %q want %q", c.t, got, c.want)
		}
	}
	// DST boundary (Europe/Berlin 2026-03-29): 23h-long day must not skew "yesterday".
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	n := time.Date(2026, 3, 30, 0, 30, 0, 0, loc)
	if got := ReceiptTime(time.Date(2026, 3, 29, 0, 30, 0, 0, loc), n); got != "Yesterday 00:30" {
		t.Fatalf("dst: %q", got)
	}
	if got := ReceiptTime(time.Date(2026, 3, 28, 23, 59, 0, 0, loc), n); got != "Saturday 23:59" {
		t.Fatalf("dst2: %q", got)
	}
}
