// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// lockMenuBackend is replyLockBackend with edits and a fixed server clock.
type lockMenuBackend struct {
	*replyLockBackend
	now time.Time
}

func (b *lockMenuBackend) ServerNow() time.Time { return b.now }
func (b *lockMenuBackend) EditMessage(context.Context, string, string, string) (model.Message, error) {
	return model.Message{}, nil
}

// lockMenuFixture is a group whose newest message is our own recent text
// (editable) after a member's message.
func lockMenuFixture(info model.GroupInfo) (*lockMenuBackend, model.Message, model.Message) {
	qb, _ := newQuoteBackend()
	grp := info.JID
	msgs := mkMsgs(grp, 3, extT0.Add(-2*time.Hour), "lk")
	for i := range msgs {
		msgs[i].SenderID = "amy@s.whatsapp.net"
	}
	own := &msgs[len(msgs)-1]
	own.FromMe, own.SenderID, own.Status = true, "", model.StatusRead
	qb.msgs[grp] = msgs
	b := &lockMenuBackend{
		replyLockBackend: &replyLockBackend{quoteBackend: qb, groups: map[string]model.GroupInfo{grp: info}},
		now:              own.At.Add(time.Minute),
	}
	return b, msgs[len(msgs)-2], *own
}

// shownActions are the IDs of the menu actions offered on message id of
// the open chat (nil while it is not loaded).
func shownActions(u *ui, id string) []string {
	h := u.c.host()
	chat, _ := h.OpenChat()
	m, ok := h.Message(chat.ID, id)
	if !ok {
		return nil
	}
	ids := []string{}
	for _, act := range visibleMessageActions(extensions.msgActions, MessageActionCtx{Host: h, Chat: chat, Msg: m}) {
		ids = append(ids, act.ID)
	}
	return ids
}

// In an admins-only group where we are not an admin the message menu has
// no Edit, Pin or Unpin (whatsmeow refuses those protocol messages) and an
// edit cannot be started, while reactions stay; as admin they come back.
func TestEditPinMenuHiddenAdminsOnly(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	registerSendLock()
	registerEditExtensions()
	registerPinExtensions()
	registerReactions()
	const grp = "grp@g.us" // listed by newExtBackend
	b, peer, own := lockMenuFixture(model.GroupInfo{JID: grp, SelfIsMember: true, Announce: true})
	lockIs := func(r sendLockReason) func(u *ui) bool {
		return func(u *ui) bool { l := sendLockOf(u.c.host()); return l != nil && l.shown == r && !l.failed }
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(grp),
		uiStep{"admins only", lockIs(lockAdminsOnly)},
		uiStep{"no edit or pin", func(u *ui) bool {
			mine, theirs := shownActions(u, own.ID), shownActions(u, peer.ID)
			if mine == nil || theirs == nil {
				return false
			}
			for _, id := range []string{actionEdit, "pin", "unpin"} {
				if slices.Contains(mine, id) || slices.Contains(theirs, id) {
					t.Fatalf("%s offered in an admins-only group: %v / %v", id, mine, theirs)
				}
			}
			if !slices.Contains(theirs, reactActionID) {
				t.Fatalf("react hidden in an admins-only group: %v", theirs)
			}
			h := u.c.host()
			chat, _ := h.OpenChat()
			if startEdit(h, chat, own) {
				t.Fatal("edit started in an admins-only group")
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
		uiStep{"edit and pin back", func(u *ui) bool {
			mine, theirs := shownActions(u, own.ID), shownActions(u, peer.ID)
			if !slices.Contains(mine, actionEdit) || !slices.Contains(mine, "pin") || !slices.Contains(theirs, "pin") {
				t.Fatalf("edit/pin hidden for an admin: %v / %v", mine, theirs)
			}
			h := u.c.host()
			chat, _ := h.OpenChat()
			if !startEdit(h, chat, own) {
				t.Fatal("edit did not start for an admin")
			}
			return cancelEdit(h)
		}},
	)...)
}

// reactLockBackend is lockMenuBackend whose direct chats are all blocked
// (model.Blocker).
type reactLockBackend struct{ *lockMenuBackend }

func (reactLockBackend) SetBlocked(context.Context, string, bool) error { return nil }
func (reactLockBackend) IsBlocked(context.Context, string) (bool, error) {
	return true, nil
}
func (reactLockBackend) ReportChat(context.Context, string) error { return nil }

// Reactions follow the lock reason: kept in an admins-only group, hidden
// in a group we left and with a contact we blocked, back on unblock.
func TestReactMenuByLockReason(t *testing.T) {
	isolateExtensions(t)
	registerSendLock()
	registerReactions()
	const grp, bob = "grp@g.us", "bob@s.whatsapp.net"
	lb, peer, _ := lockMenuFixture(model.GroupInfo{JID: grp, SelfIsMember: true, Announce: true})
	b := reactLockBackend{lb}
	lockIs := func(r sendLockReason) func(u *ui) bool {
		return func(u *ui) bool { l := sendLockOf(u.c.host()); return l != nil && l.shown == r && !l.failed }
	}
	reactShown := func(u *ui, id string) bool { return slices.Contains(shownActions(u, id), reactActionID) }
	bobMsg := lb.msgs[bob][len(lb.msgs[bob])-1].ID
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(grp),
		uiStep{"admins only", lockIs(lockAdminsOnly)},
		uiStep{"react kept", func(u *ui) bool { return reactShown(u, peer.ID) }},
		uiStep{"left", func(u *ui) bool {
			info := model.GroupInfo{JID: grp}
			b.events <- model.Event{Type: model.EventGroupUpdate, ChatID: grp, Group: &info}
			return true
		}},
		uiStep{"left lock", lockIs(lockLeft)},
		uiStep{"no react when left", func(u *ui) bool {
			h := u.c.host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(grp, peer.ID)
			if reactShown(u, peer.ID) || canReactIn(h, chat, m) {
				t.Fatal("react offered in a group we left")
			}
			if sendLockFor(h, grp) != lockLeft || sendLockFor(h, bob) != lockNone || sendLockFor(h, "") != lockNone || sendLockFor(nil, grp) != lockNone {
				t.Fatal("sendLockFor")
			}
			return true
		}},
		stepOpen(bob),
		uiStep{"blocked lock", lockIs(lockBlocked)},
		uiStep{"no react when blocked", func(u *ui) bool {
			if ids := shownActions(u, bobMsg); ids == nil || slices.Contains(ids, reactActionID) {
				t.Fatalf("react offered to a blocked contact: %v", ids)
			}
			return true
		}},
		uiStep{"unblock", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventBlockChanged, JID: bob, Enabled: false}
			return true
		}},
		uiStep{"unlocked", lockIs(lockNone)},
		uiStep{"react back", func(u *ui) bool { return reactShown(u, bobMsg) }},
	)...)
}
