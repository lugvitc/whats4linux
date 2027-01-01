// GTK display test: live changes patched into the real chat view (see
// sidebar_gtk_test.go for why it skips -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// In a conversation read as it goes, the unread line is only ever above the
// newest message, and the rows, their lookup and the list stay in step.
func TestChatViewPatchesConversation(t *testing.T) {
	v, _, _, _, _ := coverSetup(t)
	last := v.ctl.msgs[len(v.ctl.msgs)-1]
	at := last.At
	// The rows below the last message of the opened chat; an older page may
	// load above meanwhile.
	added := func() []view.Row {
		i := slices.IndexFunc(v.rows, func(r view.Row) bool { return r.Key == "m_"+last.ID })
		if i < 0 {
			t.Fatal("the last message of the opened chat is gone")
		}
		return v.rows[i+1:]
	}
	check := func(step, want string) {
		t.Helper()
		if got := showRows(added()); got != want {
			t.Errorf("%s: shown %s, want %s", step, got, want)
		}
		if len(v.byKey) != len(v.rows) || int(v.keys.NItems()) != len(v.rows) {
			t.Fatalf("%s: %d rows, %d by key, %d in the list", step, len(v.rows), len(v.byKey), v.keys.NItems())
		}
		for i, r := range v.rows {
			if v.keys.String(uint(i)) != r.Key || !timelineRowEqual(v.byKey[r.Key], r) {
				t.Fatalf("%s: row %d (%s) is out of step", step, i, r.Key)
			}
		}
	}
	apply := func(ev model.Event) {
		ev.ChatID = v.ChatID()
		v.Apply(ev)
		pumpFor(50 * time.Millisecond)
	}
	say := func(id string, fromMe bool) {
		at = at.Add(20 * time.Second)
		m := patchMessage(id, fromMe, at)
		m.ChatID = v.ChatID()
		apply(model.Event{Type: model.EventNewMessage, Message: &m})
	}
	read := func(ids ...string) { v.ctl.markVisible(ids, true) }

	say("a", false)
	check("incoming", "[1 unread message] a")
	read("a")
	say("b", true)
	check("reply", "a b")
	say("c", false)
	check("next incoming", "a b [1 unread message] c")
	say("d", false)
	check("second incoming", "a b [2 unread messages] c d")
	read("c")
	say("e", false)
	check("one read", "a b c [2 unread messages] d e")
	read("d", "e")
	apply(model.Event{Type: model.EventMessageStatus, MessageIDs: []string{"b"}, NewStatus: model.StatusRead})
	check("receipt", "a b c d e")
	if got := v.byKey["m_b"].Msg.Status; got != model.StatusRead {
		t.Errorf("status of b is %v", got)
	}
	apply(model.Event{Type: model.EventMessageDeleted, MessageIDs: []string{"c"}})
	check("revoke", "a b c d e")
	if w := v.bound["m_c"]; w == nil || w.placeholder == nil || !w.placeholder.Visible() {
		t.Error("the revoked message is not drawn as deleted")
	}
}

// A refresh may change what is not drawn, like the stored order of a message
// that arrived live. Rows bound later must get it too.
func TestRefreshUpdatesTheRowLookup(t *testing.T) {
	v, _, be, _, _ := coverSetup(t)
	last := v.ctl.msgs[len(v.ctl.msgs)-1]
	m := patchMessage("live", false, last.At.Add(time.Minute))
	m.ChatID = v.ChatID()
	v.Apply(model.Event{Type: model.EventNewMessage, ChatID: m.ChatID, Message: &m})
	if got := v.byKey["m_live"].Msg; got == nil || got.Seq != 0 {
		t.Fatalf("live message is %+v", got)
	}
	stored := m
	stored.Seq = last.Seq + 1000
	be.mu.Lock()
	be.msgs[m.ChatID] = append(slices.Clone(be.msgs[m.ChatID]), stored)
	be.mu.Unlock()
	v.Refresh()
	pumpUntil(t, "refreshed", func() bool { return v.ctl.msgs[len(v.ctl.msgs)-1].Seq == stored.Seq })
	if got := v.byKey["m_live"].Msg.Seq; got != stored.Seq {
		t.Errorf("order of the row's message is %d, want %d", got, stored.Seq)
	}
}
