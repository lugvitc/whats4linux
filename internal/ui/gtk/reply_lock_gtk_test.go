// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// replyLockBackend sends replies (quoteBackend) and answers GroupDetails
// for the send lock.
type replyLockBackend struct {
	*quoteBackend
	gmu    sync.Mutex
	groups map[string]model.GroupInfo
}

func (b *replyLockBackend) GroupDetails(_ context.Context, id string) (model.GroupInfo, error) {
	b.gmu.Lock()
	defer b.gmu.Unlock()
	return b.groups[id], nil
}
func (b *replyLockBackend) LeaveGroup(context.Context, string) error { return nil }

// In an admins-only group where we are not an admin the message menu has
// no Reply (nor its double-click), and a reply cannot be started, while
// reactions stay offered; becoming admin brings Reply back.
func TestReplyMenuHiddenAdminsOnly(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	registerSendLock()
	const grp, member = "grp@g.us", "amy@s.whatsapp.net"
	qb, alice := newQuoteBackend()
	newest := alice[len(alice)-1].ID
	b := &replyLockBackend{quoteBackend: qb, groups: map[string]model.GroupInfo{
		grp: {JID: grp, SelfIsMember: true, Announce: true},
	}}
	msgs := mkMsgs(grp, 3, extT0.Add(-2*time.Hour), "gr")
	for i := range msgs {
		msgs[i].SenderID = member
	}
	qb.msgs[grp] = msgs
	target := msgs[len(msgs)-1]
	actx := func(u *ui) MessageActionCtx {
		h := u.c.host()
		chat, _ := h.OpenChat()
		m, _ := h.Message(chat.ID, target.ID)
		if chat.ID != grp {
			m, _ = h.Message(chat.ID, newest)
		}
		return MessageActionCtx{Host: h, Chat: chat, Msg: m}
	}
	replyShown := func(u *ui) bool {
		for _, act := range visibleMessageActions(extensions.msgActions, actx(u)) {
			if act.ID == "reply" {
				return true
			}
		}
		return false
	}
	lockIs := func(r sendLockReason) func(u *ui) bool {
		return func(u *ui) bool { l := sendLockOf(u.c.host()); return l != nil && l.shown == r && !l.failed }
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(grp),
		uiStep{"admins only", lockIs(lockAdminsOnly)},
		uiStep{"no reply", func(u *ui) bool {
			a := actx(u)
			if a.Msg.ID != target.ID {
				return false
			}
			if replyShown(u) {
				t.Fatal("Reply offered in an admins-only group")
			}
			if _, ok := doubleClickAction(extensions.msgActions, a); ok {
				t.Fatal("double-click reply in an admins-only group")
			}
			if startReply(a.Host, a.Chat, a.Msg) {
				t.Fatal("reply started in an admins-only group")
			}
			if !canReactIn(a.Host, a.Chat, a.Msg) {
				t.Fatal("reactions hidden in an admins-only group")
			}
			if !sendLocked(a.Host, grp) || sendLocked(a.Host, quoteAlice) || sendLocked(a.Host, "") || sendLocked(nil, grp) {
				t.Fatal("sendLocked")
			}
			return true
		}},
		uiStep{"made admin", func(u *ui) bool {
			info := model.GroupInfo{JID: grp, SelfIsMember: true, Announce: true, SelfIsAdmin: true}
			b.gmu.Lock()
			b.groups[grp] = info
			b.gmu.Unlock()
			b.events <- model.Event{Type: model.EventGroupUpdate, ChatID: grp, Group: &info}
			return true
		}},
		uiStep{"unlocked", lockIs(lockNone)},
		uiStep{"reply back", func(u *ui) bool {
			a := actx(u)
			if !replyShown(u) {
				t.Fatal("Reply hidden for an admin")
			}
			if !startReply(a.Host, a.Chat, a.Msg) {
				t.Fatal("reply did not start for an admin")
			}
			return cancelReply(a.Host)
		}},
		stepOpen(quoteAlice),
		uiStep{"direct chat reply", func(u *ui) bool { return actx(u).Msg.ID == newest && replyShown(u) }},
	)...)
}
