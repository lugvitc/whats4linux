// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// runAction activates registered action id for loaded message msgID.
func runAction(u *ui, id, msgID string) bool {
	a, ok := msgCtx(u, msgID)
	if !ok {
		return false
	}
	for _, act := range visibleMessageActions(extensions.msgActions, a) {
		if act.ID == id {
			activateAction(act, a)
			return true
		}
	}
	failf("action %s not visible for %s", id, msgID)
	return true
}

func TestWave3MenuActions(t *testing.T) {
	isolateExtensions(t)
	isolateInfoSections(t)
	registerChatInfo()
	registerMessageMenuCore()
	registerQuoteExtensions()
	registerEditExtensions()
	registerForwardExtensions()
	registerStarExtensions()
	fb := newM3(t)
	var d *forwardDialog
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"edit action", func(u *ui) bool { return runAction(u, actionEdit, fake.M3MsgOwnRecent) }},
		uiStep{"edit bar", func(u *ui) bool {
			eb := editBarOf(u.c.Host())
			if !eb.activeFor(fake.M3DirectID) {
				failf("edit not started")
			}
			eb.Sent("other@s.whatsapp.net") // another chat's send: no effect
			if !eb.activeFor(fake.M3DirectID) {
				failf("foreign Sent ended the edit")
			}
			eb.close.Emit("clicked")
			if eb.activeFor(fake.M3DirectID) {
				failf("close button kept the edit")
			}
			eb.cancel() // nothing to cancel
			return true
		}},
		uiStep{"star action", func(u *ui) bool { return runAction(u, actionStar, fake.M3MsgQuoteTarget) }},
		uiStep{"starred", func(u *ui) bool {
			m, _ := u.c.Host().Message(fake.M3DirectID, fake.M3MsgQuoteTarget)
			return m.Starred
		}},
		uiStep{"unstar action", func(u *ui) bool { return runAction(u, actionUnstar, fake.M3MsgQuoteTarget) }},
		uiStep{"unstarred", func(u *ui) bool {
			m, _ := u.c.Host().Message(fake.M3DirectID, fake.M3MsgQuoteTarget)
			list, _ := fb.StarredMessages(context.Background(), fake.M3DirectID)
			return !m.Starred && len(list) == 0
		}},
		uiStep{"forward action", func(u *ui) bool { return runAction(u, actionForward, fake.M3MsgQuoteTarget) }},
		uiStep{"forward selection", func(u *ui) bool {
			s := u.chatView.selection
			if s == nil || !s.selected[fake.M3MsgQuoteTarget] || !s.forward.Sensitive() {
				failf("message was not preselected for forwarding")
			}
			s.forward.Emit("clicked")
			return true
		}},
		uiStep{"forward dialog", func(u *ui) bool {
			d = forwardStateOf(u.c.Host()).dialog
			return d != nil && d.loaded
		}},
		uiStep{"forward guards", func(u *ui) bool {
			d.submit() // nothing selected: nothing happens
			if d.sending {
				failf("sent without a selection")
			}
			d.toggle(0)
			d.sending = true
			if d.toggle(1) || d.toggle(-1) {
				failf("toggle while sending")
			}
			d.submit() // already sending
			d.sending = false
			// A failed load shows its error; a filter before the load waits.
			d.loadedChats(nil, errors.New("boom"))
			if d.stack.VisibleChildName() != "empty" || d.empty.Text() != "Failed to load chats" {
				failf("load error %q", d.empty.Text())
			}
			d.loaded = false
			d.filter()
			if d.stack.VisibleChildName() != "loading" {
				failf("not loading")
			}
			d.close()
			if u.chatView.selection == nil {
				failf("cancel discarded selection")
			}
			u.chatView.selectMessages(false)
			return true
		}},
		uiStep{"forward ready + send button", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(chat.ID, fake.M3MsgQuoteTarget)
			d = forwardOpen(h, chat, m, func(x *forwardDialog) {
				x.toggle(0)
				x.send.Emit("clicked")
			})
			return d != nil
		}},
		uiStep{"forwarded", func(u *ui) bool { return d.closed }},
		uiStep{"starred menu item", func(u *ui) bool {
			for _, it := range extensions.menuItems {
				if it.ID == starredMenuID {
					it.Activate(u.c.Host())
					return true
				}
			}
			failf("no starred menu item")
			return true
		}},
		uiStep{"starred page", func(u *ui) bool {
			l := starredListOf(u)
			if l == nil || l.loading {
				return false
			}
			l.activate(-1) // out of range: nothing
			l.loaded(l.gen, nil, nil, errors.New("boom"))
			if l.empty.Text() != "Couldn't load starred messages" {
				failf("error text %q", l.empty.Text())
			}
			l.loaded(l.gen-1, nil, nil, nil) // stale: ignored
			l.loading = true
			l.load() // queued behind the running load
			if !l.again {
				failf("reload not queued")
			}
			l.loading = false
			u.c.Host().CloseContent(starredPageID)
			if !l.closed {
				failf("page close kept the list")
			}
			l.close() // twice
			l.load()  // closed: nothing
			return true
		}},
	)...)
}

// noStarBackend hides the fake's starrer.
type noStarBackend struct{ model.Backend }

func TestStarredPageWithoutStarrer(t *testing.T) {
	isolateExtensions(t)
	isolateInfoSections(t)
	registerStarExtensions()
	fb := newM3(t)
	runUISteps(t, noStarBackend{fb}, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"page", func(u *ui) bool {
			if openStarredPage(u.c.Host()) != nil || toast(u) != "Starred messages are not available" {
				failf("page without a starrer, toast %q", toast(u))
			}
			setStar(u.c.Host(), "c", model.Message{ID: "x"}, true) // no starrer: nothing
			return true
		}},
	)...)
}
