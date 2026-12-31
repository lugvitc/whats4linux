package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

type patchRecSurface struct {
	recSurface
	diffs []timelineDiff
}

func (s *patchRecSurface) applyDiff(rows []view.Row, d timelineDiff, upd rowUpdate) {
	s.diffs = append(s.diffs, d)
	s.rows = append(s.rows, rowsCall{rows: slices.Clone(rows), upd: upd})
}

func fullPipelineRows(msgs []model.Message, unread map[string]struct{}, now time.Time) []view.Row {
	rows := view.BuildRows(msgs, now)
	rows = view.AlbumRows(rows)
	rows = insertUnreadSeparator(rows, unread)
	return breakSystemGroups(rows, extensions)
}

func assertRowsEqual(t *testing.T, got, want []view.Row) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("row count = %d, want %d\n got keys: %v\nwant keys: %v", len(got), len(want), keysOf(got), keysOf(want))
	}
	for i := range want {
		if !timelineRowEqual(got[i], want[i]) {
			t.Fatalf("row[%d] mismatch:\n got %+v (msg=%+v)\nwant %+v (msg=%+v)", i, got[i], got[i].Msg, want[i], want[i].Msg)
		}
	}
}

func TestIncrementalTimelineMatchesFullRebuild(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	day := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.UTC) }

	s := &patchRecSurface{}
	c := &Context{Now: func() time.Time { return now }}
	k := newChatController(c, s)
	k.isOpen = true
	k.chat = chatA
	k.loaded = true
	k.hasMore = true
	k.msgs = []model.Message{
		{ID: "m1", ChatID: chatA.ID, SenderID: "alice", At: day(11, 10, 0), Text: "hi", Status: model.StatusSent},
		{ID: "m2", ChatID: chatA.ID, SenderID: "bob", FromMe: true, At: day(11, 10, 1), Text: "hey", Status: model.StatusSent},
	}
	k.publish(updReset)

	check := func(name string) {
		t.Helper()
		want := fullPipelineRows(k.msgs, k.unread, now)
		assertRowsEqual(t, k.rows, want)
		assertRowsEqual(t, s.last(t).rows, want)
	}

	// 1. Same-group append (fromMe).
	m3 := model.Message{ID: "m3", ChatID: chatA.ID, SenderID: "bob", FromMe: true, At: day(11, 10, 2), Text: "how are you?", Status: model.StatusPending}
	k.apply(model.Event{Type: model.EventNewMessage, Message: &m3})
	check("append same group")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 1 || d.added[0] != "m_m3" || len(d.changed) != 1 || d.changed[0] != "m_m2" {
		t.Fatalf("same-group append diff = %+v", d)
	}

	// 2. First incoming unread message inserts unread separator.
	m4 := model.Message{ID: "m4", ChatID: chatA.ID, SenderID: "alice", At: day(11, 10, 3), Text: "good!", Status: model.StatusDelivered}
	k.apply(model.Event{Type: model.EventNewMessage, Message: &m4})
	check("append first unread")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 2 || d.added[0] != "u_m4" || d.added[1] != "m_m4" {
		t.Fatalf("first-unread append diff = %+v", d)
	}

	// 3. Second incoming unread message updates unread separator label in place.
	m5 := model.Message{ID: "m5", ChatID: chatA.ID, SenderID: "alice", At: day(11, 10, 4), Text: "and you?", Status: model.StatusDelivered}
	k.apply(model.Event{Type: model.EventNewMessage, Message: &m5})
	check("append second unread")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 1 || d.added[0] != "m_m5" || !slices.Contains(d.changed, "u_m4") || !slices.Contains(d.changed, "m_m4") {
		t.Fatalf("second-unread append diff = %+v", d)
	}

	// 4. New-day append adds a day separator.
	m6 := model.Message{ID: "m6", ChatID: chatA.ID, SenderID: "bob", FromMe: true, At: day(12, 9, 0), Text: "morning", Status: model.StatusSent}
	k.apply(model.Event{Type: model.EventNewMessage, Message: &m6})
	check("append new day")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 2 || d.added[0] != "d_2026-12-12" || d.added[1] != "m_m6" {
		t.Fatalf("new-day append diff = %+v", d)
	}

	// 5. Status update in place.
	k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"m3", "m6"}, NewStatus: model.StatusRead})
	check("status update")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 0 || len(d.changed) != 2 {
		t.Fatalf("status update diff = %+v", d)
	}

	// 6. Non-advancing status is a no-op (no extra diff pushed).
	before := len(s.diffs)
	k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"m3"}, NewStatus: model.StatusDelivered})
	if len(s.diffs) != before {
		t.Fatalf("non-advancing status emitted diff: %+v", s.diffs[len(s.diffs)-1])
	}

	// 7. In-place message edit (including formatting entities).
	edited := m2Edit(m3, "how are you doing?")
	k.apply(model.Event{Type: model.EventMessageUpdate, Message: &edited})
	check("message update")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 0 || len(d.changed) != 1 || d.changed[0] != "m_m3" {
		t.Fatalf("message update diff = %+v", d)
	}

	// 8. Delete (revoke) in place.
	k.apply(model.Event{Type: model.EventMessageDeleted, ChatID: chatA.ID, MessageIDs: []string{"m2"}})
	check("message deleted")
	if d := s.diffs[len(s.diffs)-1]; d.removed != 0 || len(d.added) != 0 || len(d.changed) != 1 || d.changed[0] != "m_m2" {
		t.Fatalf("message deleted diff = %+v", d)
	}
}

func m2Edit(orig model.Message, text string) model.Message {
	orig.Text = text
	orig.Edited = true
	orig.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 3}}
	return orig
}
