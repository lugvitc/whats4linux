package gtkui

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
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

// patchController is an open, loaded chat showing msgs; its clock is *now.
func patchController(now *time.Time, msgs ...model.Message) (*chatController, *patchRecSurface) {
	s := &patchRecSurface{}
	k := newChatController(&Context{Now: func() time.Time { return *now }}, s)
	k.after = func(time.Duration, func()) func() { return func() {} }
	k.isOpen, k.chat, k.loaded, k.hasMore = true, chatA, true, true
	k.msgs = msgs
	k.publish(updReset)
	return k, s
}

func patchMessage(id string, fromMe bool, at time.Time) model.Message {
	m := model.Message{ID: id, ChatID: chatA.ID, SenderID: "alice", At: at, Text: id, Status: model.StatusDelivered}
	if fromMe {
		m.FromMe, m.SenderID, m.Status = true, "me", model.StatusSent
	}
	return m
}

func receive(k *chatController, m model.Message) {
	k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
}

// showRows is the timeline as text: separator labels and message IDs.
func showRows(rows []view.Row) string {
	var out []string
	for _, r := range rows {
		if r.Kind == view.RowSeparator {
			out = append(out, "["+r.Label+"]")
		} else {
			out = append(out, r.Msg.ID)
		}
	}
	return strings.Join(out, " ")
}

func assertShown(t *testing.T, k *chatController, s *patchRecSurface, now time.Time, want string) {
	t.Helper()
	if got := showRows(s.last(t).rows); got != want {
		t.Errorf("shown %s, want %s", got, want)
	}
	assertRowsEqual(t, s.last(t).rows, fullPipelineRows(k.msgs, k.unread, now))
}

// Reading messages redraws nothing by itself; the next change, of any kind,
// takes the unread line away or moves it to the first message still unread.
func TestUnreadLineFollowsReads(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	edit := patchMessage("a", false, now)
	edit.Text, edit.Edited = "changed", true
	event := func(ev model.Event) func(*chatController) {
		ev.ChatID = chatA.ID
		return func(k *chatController) { k.apply(ev) }
	}
	for _, tt := range []struct {
		name string
		read []string
		do   func(k *chatController)
		want string
	}{
		{"own reply", []string{"a", "b"}, func(k *chatController) { receive(k, patchMessage("c", true, now.Add(2*time.Minute))) }, "[Today] old a b c"},
		{"next incoming", []string{"a", "b"}, func(k *chatController) { receive(k, patchMessage("c", false, now.Add(2*time.Minute))) }, "[Today] old a b [1 unread message] c"},
		{"one read, next incoming", []string{"a"}, func(k *chatController) { receive(k, patchMessage("c", false, now.Add(2*time.Minute))) }, "[Today] old a [2 unread messages] b c"},
		{"none read, own reply", nil, func(k *chatController) { receive(k, patchMessage("c", true, now.Add(2*time.Minute))) }, "[Today] old [2 unread messages] a b c"},
		{"unknown message read", []string{"x"}, func(k *chatController) { receive(k, patchMessage("c", false, now.Add(2*time.Minute))) }, "[Today] old [3 unread messages] a b c"},
		{"receipt", []string{"a", "b"}, event(model.Event{Type: model.EventMessageStatus, MessageIDs: []string{"old"}, NewStatus: model.StatusRead}), "[Today] old a b"},
		{"edit", []string{"a"}, event(model.Event{Type: model.EventMessageUpdate, Message: &edit}), "[Today] old a [1 unread message] b"},
		{"revoke", []string{"a", "b"}, event(model.Event{Type: model.EventMessageDeleted, MessageIDs: []string{"b"}}), "[Today] old a b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k, s := patchController(&now, patchMessage("old", true, now.Add(-time.Hour)))
			receive(k, patchMessage("a", false, now))
			receive(k, patchMessage("b", false, now.Add(time.Minute)))
			k.markVisible(tt.read, true)
			tt.do(k)
			assertShown(t, k, s, now, tt.want)
		})
	}
}

// Messages whose receipt failed for good are unread again: the unread line
// belongs above them, not above the next message.
func TestUnreadLineAfterFailedReceipt(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	for _, fromMe := range []bool{false, true} {
		k, s := patchController(&now, patchMessage("old", true, now.Add(-time.Hour)))
		receive(k, patchMessage("a", false, now))
		k.markVisible([]string{"a"}, true)
		k.publish(updInPlace) // the line is gone
		k.readFailed([]string{"a"}, false)
		receive(k, patchMessage("b", fromMe, now.Add(time.Minute)))
		want := "[Today] old [2 unread messages] a b"
		if fromMe {
			want = "[Today] old [1 unread message] a b"
		}
		assertShown(t, k, s, now, want)
	}
}

// A message that arrives while an older window is shown counts in the label
// of the unread line there from the next change on.
func TestUnreadLineCountsWhileDetached(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	k, s := patchController(&now, patchMessage("old", true, now.Add(-time.Hour)))
	receive(k, patchMessage("a", false, now))
	k.hasNewer, k.windowEnd = true, model.CursorOf(k.msgs[len(k.msgs)-1])
	receive(k, patchMessage("b", false, now.Add(time.Minute)))
	k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"old"}, NewStatus: model.StatusRead})
	assertShown(t, k, s, now, "[Today] old [2 unread messages] a")
}

// The first change after midnight relabels the days already shown.
func TestDaySeparatorsAfterMidnight(t *testing.T) {
	event := func(ev model.Event) func(*chatController) {
		ev.ChatID = chatA.ID
		return func(k *chatController) { k.apply(ev) }
	}
	for _, tt := range []struct {
		name string
		do   func(k *chatController)
		want string
	}{
		{"message of the new day", func(k *chatController) {
			receive(k, patchMessage("early", true, time.Date(2026, 12, 12, 0, 3, 0, 0, time.UTC)))
		}, "[Thursday] older [Yesterday] late [Today] early"},
		{"message sent before midnight", func(k *chatController) {
			receive(k, patchMessage("late2", true, time.Date(2026, 12, 11, 23, 59, 0, 0, time.UTC)))
		}, "[Thursday] older [Yesterday] late late2"},
		{"receipt", event(model.Event{Type: model.EventMessageStatus, MessageIDs: []string{"late"}, NewStatus: model.StatusRead}), "[Thursday] older [Yesterday] late"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, 12, 11, 23, 58, 0, 0, time.UTC)
			k, s := patchController(&now, patchMessage("older", true, now.Add(-24*time.Hour)), patchMessage("late", true, now))
			assertShown(t, k, s, now, "[Yesterday] older [Today] late")
			now = now.Add(5 * time.Minute)
			tt.do(k)
			assertShown(t, k, s, now, tt.want)
		})
	}
}

// Random live changes, reads and passing days always show the rows of a
// full rebuild, and leave the messages of the plain list operations.
func TestIncrementalTimelineRandomChanges(t *testing.T) {
	isolateExtensions(t)
	registerSystemRow(model.KindPinNotice, noSystem)
	statuses := []model.MessageStatus{model.StatusSent, model.StatusDelivered, model.StatusRead, model.StatusFailed, model.StatusUnconfirmed}
	patched := 0
	for seed := int64(0); seed < 1500; seed++ {
		r := rand.New(rand.NewSource(seed))
		now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
		k, s := patchController(&now, patchMessage("s0", false, now.Add(-2*time.Minute)), patchMessage("s1", true, now.Add(-time.Minute)))
		k.hasMore = false // a message older than the first is shown, not left to paging
		ref := slices.Clone(k.msgs)
		pick := func() int { return r.Intn(len(ref)) }
		var steps []string
		for step := 0; step < 25; step++ {
			switch op := r.Intn(10); op {
			case 0, 1, 2, 3, 4:
				if r.Intn(20) == 0 {
					now = now.Add(20 * time.Hour)
				}
				now = now.Add(time.Duration(r.Intn(90)) * time.Second)
				m := patchMessage(fmt.Sprintf("n%d", step), r.Intn(2) == 0, now)
				if r.Intn(8) == 0 {
					m.At = now.Add(-3 * time.Minute) // out of order
				}
				if !m.FromMe && r.Intn(3) == 0 {
					m.SenderID = "carol"
				}
				if m.FromMe && r.Intn(3) == 0 {
					m.Status = model.StatusPending
				}
				switch op {
				case 3:
					m.Kind, m.Text, m.Media = model.KindImage, "", &model.Media{}
					if r.Intn(2) == 0 {
						m.Media.AlbumID = "album"
					}
				case 4:
					m.Kind = model.KindPinNotice
				}
				steps = append(steps, fmt.Sprintf("new %+v", m))
				ref = view.AppendNew(ref, m)
				receive(k, m)
			case 5, 6:
				ids, st := []string{ref[pick()].ID, ref[pick()].ID}, statuses[r.Intn(len(statuses))]
				steps = append(steps, fmt.Sprintf("status %v %v", ids, st))
				ref = view.UpdateStatus(ref, ids, st)
				k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: ids, NewStatus: st})
			case 7:
				m := ref[pick()]
				switch r.Intn(4) {
				case 0:
					m.Text, m.Edited = m.Text+"x", true
				case 1:
					m.Starred = !m.Starred
				case 2:
					m.ReplyToID = "quoted"
				case 3:
					m.Reactions = &model.ReactionSet{Items: []model.Reaction{{SenderID: "alice", Emoji: "+"}}}
				}
				steps = append(steps, "update "+m.ID)
				ref, _ = view.ReplaceMessage(ref, m)
				k.apply(model.Event{Type: model.EventMessageUpdate, Message: &m})
			case 8:
				m := ref[pick()]
				if m.Deleted {
					continue // a repeated revoke draws nothing
				}
				steps = append(steps, "delete "+m.ID)
				ref, _ = view.MarkDeleted(ref, []string{m.ID})
				k.apply(model.Event{Type: model.EventMessageDeleted, ChatID: chatA.ID, MessageIDs: []string{m.ID}})
			case 9:
				id := ref[pick()].ID
				steps = append(steps, "read "+id)
				k.markVisible([]string{id}, true)
				continue // redraws nothing by itself
			}
			want := fullPipelineRows(k.msgs, k.unread, now)
			if got := s.last(t).rows; !slices.EqualFunc(got, want, timelineRowEqual) || !slices.EqualFunc(k.rows, want, timelineRowEqual) {
				t.Fatalf("seed %d: shown\n%s\nwant\n%s\nafter\n%s", seed, showRows(got), showRows(want), strings.Join(steps, "\n"))
			}
			if !slices.EqualFunc(k.msgs, ref, timelineMsgEqual) {
				t.Fatalf("seed %d: messages differ after\n%s", seed, strings.Join(steps, "\n"))
			}
		}
		patched += len(s.diffs)
	}
	if patched == 0 {
		t.Fatal("no change took a fast path")
	}
}

// An event restored from the phone (Legacy no more) joins the sender's run.
func TestRestoredEventJoinsItsGroup(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	ev := patchMessage("ev", false, now.Add(time.Minute))
	ev.Kind, ev.Event = model.KindEvent, &model.CalendarEvent{Title: "Dinner", Legacy: true}
	k, s := patchController(&now, patchMessage("a", false, now), ev, patchMessage("b", false, now.Add(2*time.Minute)))
	if r := s.last(t).rows[2]; !r.FirstInGroup || !r.LastInGroup {
		t.Fatalf("a legacy event is its own group: %+v", r)
	}
	ev.Event = &model.CalendarEvent{Title: "Dinner"}
	k.apply(model.Event{Type: model.EventMessageUpdate, Message: &ev})
	if r := s.last(t).rows[2]; r.FirstInGroup || r.LastInGroup {
		t.Errorf("the restored event is still its own group: %+v", r)
	}
	assertShown(t, k, s, now, "[Today] a ev b")
}

// A repeated update must not rebind the row: that closes its open menu and
// drops the text selected in it.
func TestUnchangedUpdateDoesNotRebind(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	k, s := patchController(&now, patchMessage("a", false, now))
	star := patchMessage("a", false, now)
	star.Starred = true
	for i, want := range []int{1, 0} {
		k.apply(model.Event{Type: model.EventMessageUpdate, Message: &star})
		if d := s.diffs[len(s.diffs)-1]; len(d.changed) != want || d.removed != 0 || len(d.added) != 0 {
			t.Errorf("update %d: diff %+v, want %d changed rows", i+1, d, want)
		}
	}
	star.Seq = 7 // not drawn, but the row looked up by key has to know it
	k.apply(model.Event{Type: model.EventMessageUpdate, Message: &star})
	if d := s.diffs[len(s.diffs)-1]; len(d.changed) != 0 || !slices.Equal(d.changedIdx, []int{1}) {
		t.Errorf("diff of an undrawn change %+v", d)
	}
	if k.msgs[0].Seq != 7 || s.last(t).rows[1].Msg.Seq != 7 {
		t.Error("an undrawn change was lost")
	}
}

// Our own message scrolls the chat down also when its receipt came first.
func TestOwnEchoAfterItsReceiptScrollsDown(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	k, s := patchController(&now, patchMessage("a", false, now))
	k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"b"}, NewStatus: model.StatusDelivered})
	echo := patchMessage("b", true, now.Add(time.Second))
	echo.Status = model.StatusPending
	receive(k, echo)
	if got := s.last(t); got.upd != updSent || got.rows[len(got.rows)-1].Msg.Status != model.StatusDelivered {
		t.Errorf("update %d, last message %+v; want %d and delivered", got.upd, got.rows[len(got.rows)-1].Msg, updSent)
	}
}
