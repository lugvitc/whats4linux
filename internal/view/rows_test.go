package view

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var z = time.FixedZone("X", 0)

func msg(id, sender string, fromMe bool, at time.Time) model.Message {
	return model.Message{ID: id, ChatID: "c", SenderID: sender, FromMe: fromMe, At: at}
}

func TestBuildRows(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, z)
	if BuildRows(nil, now) != nil || BuildRows([]model.Message{}, now) != nil {
		t.Fatal("empty must be nil")
	}
	d1 := time.Date(2026, 12, 10, 10, 0, 0, 0, z)
	d2 := time.Date(2026, 12, 11, 9, 0, 0, 0, z)
	msgs := []model.Message{
		msg("1", "a", false, d1),
		msg("2", "a", false, d1.Add(time.Minute)),
		msg("3", "a", false, d1.Add(2*time.Minute)),
		msg("4", "b", false, d1.Add(3*time.Minute)),
		msg("5", "", true, d1.Add(4*time.Minute)),
		msg("6", "", true, d1.Add(5*time.Minute)),
		msg("7", "", true, d2), // day change breaks group
		msg("8", "a", false, d2.Add(time.Minute)),
	}
	orig := append([]model.Message(nil), msgs...)
	rows := BuildRows(msgs, now)
	if !reflect.DeepEqual(msgs, orig) {
		t.Fatal("input mutated")
	}
	type exp struct {
		kind  RowKind
		key   string
		first bool
		last  bool
	}
	want := []exp{
		{RowSeparator, "d_2026-12-10", false, false},
		{RowMessage, "m_1", true, false},
		{RowMessage, "m_2", false, false},
		{RowMessage, "m_3", false, true},
		{RowMessage, "m_4", true, true},
		{RowMessage, "m_5", true, false},
		{RowMessage, "m_6", false, true},
		{RowSeparator, "d_2026-12-11", false, false},
		{RowMessage, "m_7", true, true},
		{RowMessage, "m_8", true, true},
	}
	if len(rows) != len(want) {
		t.Fatalf("len %d want %d", len(rows), len(want))
	}
	seen := map[string]bool{}
	for i, w := range want {
		r := rows[i]
		if r.Kind != w.kind || r.Key != w.key || r.FirstInGroup != w.first || r.LastInGroup != w.last {
			t.Errorf("row %d: %+v want %+v", i, r, w)
		}
		if seen[r.Key] {
			t.Errorf("dup key %s", r.Key)
		}
		seen[r.Key] = true
	}
	if rows[0].Label != "Yesterday" || rows[7].Label != "Today" || rows[0].Msg != nil {
		t.Errorf("labels: %q %q", rows[0].Label, rows[7].Label)
	}
	if rows[1].Msg == nil || rows[1].Msg.ID != "1" {
		t.Error("msg pointer")
	}
	// Pointers must not alias the caller's slice.
	rows[1].Msg.Text = "changed"
	if msgs[0].Text != "" {
		t.Error("row msg aliases input")
	}
}

func TestBuildRowsFromMeVsOther(t *testing.T) {
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, z)
	rows := BuildRows([]model.Message{msg("1", "x", true, at), msg("2", "x", false, at)}, at)
	if !rows[1].LastInGroup || !rows[2].FirstInGroup {
		t.Fatalf("FromMe must split groups: %+v", rows)
	}
}

func ids(ms []model.Message) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func TestMergeOlder(t *testing.T) {
	cur := []model.Message{{ID: "3"}, {ID: "4"}}
	older := []model.Message{{ID: "1"}, {ID: "2"}, {ID: "3", Text: "dup"}}
	cc, oo := append([]model.Message(nil), cur...), append([]model.Message(nil), older...)
	got := MergeOlder(cur, older)
	if !reflect.DeepEqual(ids(got), []string{"1", "2", "3", "4"}) {
		t.Fatalf("got %v", ids(got))
	}
	if got[2].Text != "" {
		t.Error("cur copy of dup must win")
	}
	if !reflect.DeepEqual(cur, cc) || !reflect.DeepEqual(older, oo) {
		t.Fatal("inputs mutated")
	}
	got[0].Text = "x"
	if older[0].Text != "" {
		t.Error("aliasing")
	}
	rep := MergeOlder(cur, []model.Message{{ID: "1", Text: "first"}, {ID: "2"}, {ID: "1", Text: "second"}})
	if !reflect.DeepEqual(ids(rep), []string{"1", "2", "3", "4"}) || rep[0].Text != "first" {
		t.Errorf("repeat inside older: %v", rep)
	}
	if g := MergeOlder(nil, nil); g == nil || len(g) != 0 {
		t.Errorf("nil,nil -> %v", g)
	}
	if g := MergeOlder(cur, nil); !reflect.DeepEqual(ids(g), []string{"3", "4"}) {
		t.Errorf("no older: %v", ids(g))
	}
	if g := MergeOlder(nil, older); len(g) != 3 {
		t.Errorf("no cur: %v", ids(g))
	}
}

func TestAppendNewAndUpdateStatus(t *testing.T) {
	cur := []model.Message{{ID: "1", Status: model.StatusRead}, {ID: "2", Text: "a"}}
	orig := append([]model.Message(nil), cur...)
	got := AppendNew(cur, model.Message{ID: "3"})
	if !reflect.DeepEqual(ids(got), []string{"1", "2", "3"}) {
		t.Fatal(ids(got))
	}
	got = AppendNew(cur, model.Message{ID: "2", Text: "b"})
	if len(got) != 2 || got[1].Text != "b" {
		t.Fatalf("replace: %+v", got)
	}
	if !reflect.DeepEqual(cur, orig) {
		t.Fatal("AppendNew mutated input")
	}
	// A replacement never moves the status backwards; it may move it on.
	if g := AppendNew(cur, model.Message{ID: "1", Status: model.StatusSent, Text: "new"}); g[0].Status != model.StatusRead || g[0].Text != "new" {
		t.Fatalf("status regressed: %+v", g[0])
	}
	pending := []model.Message{{ID: "p", Status: model.StatusPending}}
	if g := AppendNew(pending, model.Message{ID: "p", Status: model.StatusFailed}); g[0].Status != model.StatusFailed {
		t.Fatalf("pending → failed: %+v", g[0])
	}
	if g := AppendNew([]model.Message{{ID: "p", Status: model.StatusDelivered}}, model.Message{ID: "p", Status: model.StatusFailed}); g[0].Status != model.StatusDelivered {
		t.Fatalf("delivered → failed: %+v", g[0])
	}
	if g := AppendNew(nil, model.Message{ID: "x"}); len(g) != 1 {
		t.Fatal("nil cur")
	}

	up := UpdateStatus(cur, []string{"1", "2", "nope"}, model.StatusSent)
	if up[0].Status != model.StatusRead {
		t.Error("downgraded")
	}
	if up[1].Status != model.StatusSent {
		t.Error("not upgraded")
	}
	up = UpdateStatus(cur, []string{"2"}, model.StatusRead)
	if up[1].Status != model.StatusRead || up[0].Status != model.StatusRead {
		t.Error("upgrade to read")
	}
	if !reflect.DeepEqual(cur, orig) {
		t.Fatal("UpdateStatus mutated input")
	}
}

func TestBuildRowsBerlinDST(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, berlin)
	msgs := []model.Message{
		msg("1", "a", false, time.Date(2026, 3, 28, 23, 30, 0, 0, berlin)),
		msg("2", "a", false, time.Date(2026, 3, 29, 0, 30, 0, 0, berlin)),
		msg("3", "a", false, time.Date(2026, 3, 29, 23, 30, 0, 0, berlin)),
		msg("4", "a", false, time.Date(2026, 3, 30, 0, 10, 0, 0, berlin)),
	}
	rows := BuildRows(msgs, now)
	var keys []string
	for _, r := range rows {
		keys = append(keys, r.Key)
	}
	want := []string{"d_2026-03-28", "m_1", "d_2026-03-29", "m_2", "m_3", "d_2026-03-30", "m_4"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("got %v want %v", keys, want)
	}
	if rows[2].Label != "Yesterday" || rows[5].Label != "Today" {
		t.Errorf("labels %q %q", rows[2].Label, rows[5].Label)
	}
}

func TestUpdateStatusFailed(t *testing.T) {
	cur := []model.Message{
		{ID: "p", Status: model.StatusPending},
		{ID: "s", Status: model.StatusSent},
		{ID: "d", Status: model.StatusDelivered},
		{ID: "r", Status: model.StatusRead},
		{ID: "pl", Status: model.StatusPlayed},
		{ID: "f", Status: model.StatusFailed},
	}
	all := []string{"p", "s", "d", "r", "pl", "f"}
	got := UpdateStatus(cur, all, model.StatusFailed)
	want := []model.MessageStatus{model.StatusFailed, model.StatusSent, model.StatusDelivered,
		model.StatusRead, model.StatusPlayed, model.StatusFailed}
	for i, w := range want {
		if got[i].Status != w {
			t.Errorf("%s: Failed gave %v, want %v", cur[i].ID, got[i].Status, w)
		}
	}
	// Failed is terminal: nothing replaces it.
	for _, st := range []model.MessageStatus{model.StatusPending, model.StatusSent, model.StatusDelivered, model.StatusRead, model.StatusPlayed} {
		if g := UpdateStatus(cur, []string{"f"}, st); g[5].Status != model.StatusFailed {
			t.Errorf("Failed replaced by %v", st)
		}
	}
	// Played upgrades Read and Delivered; Read does not downgrade Played.
	if g := UpdateStatus(cur, []string{"r", "d"}, model.StatusPlayed); g[3].Status != model.StatusPlayed || g[2].Status != model.StatusPlayed {
		t.Error("played should upgrade read/delivered")
	}
	if g := UpdateStatus(cur, []string{"pl"}, model.StatusRead); g[4].Status != model.StatusPlayed {
		t.Error("read downgraded played")
	}
}

func TestStatusAdvances(t *testing.T) {
	S := []model.MessageStatus{model.StatusPending, model.StatusSent, model.StatusDelivered, model.StatusRead, model.StatusPlayed, model.StatusFailed, model.StatusUnconfirmed}
	for _, cur := range S {
		for _, next := range S {
			want := next > cur && next != model.StatusFailed
			if next == model.StatusFailed || next == model.StatusUnconfirmed {
				want = cur == model.StatusPending
			} else if cur == model.StatusUnconfirmed {
				want = next >= model.StatusSent && next <= model.StatusPlayed
			}
			if got := StatusAdvances(cur, next); got != want {
				t.Errorf("StatusAdvances(%v, %v) = %v, want %v", cur, next, got, want)
			}
		}
	}
}

func TestConsecutiveInvites(t *testing.T) {
	now := time.Now()
	a, b := msg("first", "host", false, now), msg("second", "host", false, now)
	a.Kind, b.Kind = model.KindEvent, model.KindEvent
	a.Event, b.Event = &model.CalendarEvent{Invite: true}, &model.CalendarEvent{Legacy: true}
	rows := BuildRows([]model.Message{a, b}, now)
	if len(rows) != 3 || !rows[1].LastInGroup || !rows[2].FirstInGroup {
		t.Fatalf("missing sender on consecutive invites: %+v", rows)
	}
}

func TestUpdateStatusNoopReusesSlice(t *testing.T) {
	cur := []model.Message{
		{ID: "read", Status: model.StatusRead},
		{ID: "delivered", Status: model.StatusDelivered},
	}
	// A receipt that does not advance either message must return the same
	// slice so callers can skip the model refresh (issue #179).
	if got := UpdateStatus(cur, []string{"read", "delivered"}, model.StatusDelivered); &got[0] != &cur[0] {
		t.Fatal("noop UpdateStatus copied the slice")
	}
	// Empty inputs are also no-ops.
	if got := UpdateStatus(cur, nil, model.StatusRead); &got[0] != &cur[0] {
		t.Fatal("empty ids copied the slice")
	}
	if got := UpdateStatus(nil, []string{"x"}, model.StatusRead); got != nil {
		t.Fatalf("nil cur = %v, want nil", got)
	}

	// A real advance copies and mutates only the copy.
	before := cur[0].Status
	got := UpdateStatus(cur, []string{"delivered"}, model.StatusRead)
	if &got[0] == &cur[0] {
		t.Fatal("advancing UpdateStatus reused the input slice")
	}
	if got[1].Status != model.StatusRead {
		t.Fatalf("status = %v, want Read", got[1].Status)
	}
	if cur[1].Status != model.StatusDelivered || cur[0].Status != before {
		t.Fatal("UpdateStatus mutated the input slice")
	}
}

func TestDaySeparator(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		at         time.Time
		key, label string
	}{
		{now, "d_2026-12-11", "Today"},
		{time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), "d_2026-12-11", "Today"},
		{time.Date(2026, 12, 10, 23, 59, 59, 0, time.UTC), "d_2026-12-10", "Yesterday"},
		{time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), "d_2026-12-05", "Saturday"},
		{time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC), "d_2025-01-02", Date(time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC))},
		{now.Add(24 * time.Hour), "d_2026-12-12", Date(now.Add(24 * time.Hour))}, // a clock running behind
	} {
		got := DaySeparator(tt.at, now)
		if got.Kind != RowSeparator || got.Key != tt.key || got.Label != tt.label || got.Msg != nil {
			t.Errorf("DaySeparator(%v) = %+v, want key %q label %q", tt.at, got, tt.key, tt.label)
		}
		if rows := BuildRows([]model.Message{{ID: "m", At: tt.at}}, now); rows[0].Key != got.Key || rows[0].Label != got.Label {
			t.Errorf("BuildRows separator %+v, want %+v", rows[0], got)
		}
	}
}
