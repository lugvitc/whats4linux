// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setupStar isolates the registries and registers the menu, chat info and
// stars.
func setupStar(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	isolateInfoSections(t)
	registerChatInfo()
	registerMessageMenuCore()
	registerStarExtensions()
}

func TestStarIconInBubble(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	c := &Context{Ctx: context.Background(), Backend: menuActionsBackend{}, Now: func() time.Time { return menuT0 },
		Dark: func() bool { return false }, Post: func(func()) {}}
	w := newTimelineRow(c)
	win := gtk.NewWindow()
	win.SetChild(w.root)
	win.Present()
	defer win.Destroy()
	for _, tc := range []struct {
		m    model.Message
		want bool
	}{
		{model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: "a", At: menuT0}, false},
		{model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "a", At: menuT0, Starred: true}, true},
		{model.Message{ID: "3", ChatID: "c", Kind: model.KindDeleted, At: menuT0, Starred: true, Deleted: true}, false},
	} {
		w.bind(msgRow(tc.m), false)
		if w.star.Visible() != tc.want {
			t.Fatalf("%s: star visible %v", tc.m.ID, w.star.Visible())
		}
	}
}

// starredListOf is the open starred list of u (the newest; nil = none).
func starredListOf(u *ui) *starredList {
	hub := starredHubOf(u.c.Host())
	if len(hub.lists) == 0 {
		return nil
	}
	return hub.lists[len(hub.lists)-1]
}

func TestStarFlow(t *testing.T) {
	setupStar(t)
	fb := newM3(t)
	var global *starredList
	loadedWith := func(l *starredList, n int) bool { return l != nil && !l.loading && len(l.msgs) == n }
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"star", func(u *ui) bool {
			a, ok := msgCtx(u, fake.M3MsgQuoteTarget)
			if !ok {
				return false
			}
			if !starVisible(a, true) || starVisible(a, false) {
				failf("Star/Unstar visibility on an unstarred message")
			}
			setStar(a.Host, a.Chat.ID, a.Msg, true)
			// The loaded message shows the star at once.
			if m, _ := a.Host.Message(a.Chat.ID, fake.M3MsgQuoteTarget); !m.Starred {
				failf("not starred optimistically")
			}
			return true
		}},
		uiStep{"stored", func(u *ui) bool {
			list, _ := fb.StarredMessages(context.Background(), fake.M3DirectID)
			return len(list) == 1 && list[0].ID == fake.M3MsgQuoteTarget
		}},
		uiStep{"unstar visible", func(u *ui) bool {
			a, _ := msgCtx(u, fake.M3MsgQuoteTarget)
			if starVisible(a, true) || !starVisible(a, false) {
				failf("Star/Unstar visibility on a starred message")
			}
			global = openStarredPage(u.c.Host())
			return global != nil
		}},
		uiStep{"global list", func(u *ui) bool { return loadedWith(global, 1) }},
		uiStep{"global rows", func(u *ui) bool {
			if global.stack.VisibleChildName() != "list" || global.box.RowAtIndex(0) == nil {
				failf("global list state %q", global.stack.VisibleChildName())
			}
			// A star from another device reloads the list.
			go fb.SimulateStar(fake.M3GroupID, fake.M3MsgPinnedB, true)
			return true
		}},
		uiStep{"refreshed", func(u *ui) bool { return loadedWith(global, 2) && global.msgs[0].ID == fake.M3MsgPinnedB }},
		uiStep{"jump", func(u *ui) bool {
			global.activate(1) // the direct chat's message
			return true
		}},
		uiStep{"jumped", func(u *ui) bool {
			return u.chatView.ChatID() == fake.M3DirectID && global.closed // the chat replaced the page
		}},
		// Chat info: the chat's starred list.
		uiStep{"info", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			toggleChatInfo(u.c.Host(), chat)
			return true
		}},
		uiStep{"info row", func(u *ui) bool {
			p := panelOf(u)
			if p == nil {
				return false
			}
			for _, s := range p.sections {
				if ss, ok := s.(*starredInfoSection); ok {
					ss.row.Emit("clicked")
					return true
				}
			}
			failf("no starred section")
			return true
		}},
		uiStep{"chat list", func(u *ui) bool {
			l := starredListOf(u)
			return panelOf(u).nav.depth() == 1 && l != nil && l.chatID == fake.M3DirectID && loadedWith(l, 1)
		}},
		uiStep{"unstar", func(u *ui) bool {
			a, _ := msgCtx(u, fake.M3MsgQuoteTarget)
			setStar(a.Host, a.Chat.ID, a.Msg, false)
			return true
		}},
		uiStep{"chat list empty", func(u *ui) bool {
			l := starredListOf(u)
			return loadedWith(l, 0) && l.stack.VisibleChildName() == "empty" && l.empty.Text() == "No starred messages"
		}},
		uiStep{"pop", func(u *ui) bool {
			l := starredListOf(u)
			panelOf(u).nav.Pop()
			if !l.closed || starredListOf(u) != nil {
				failf("list kept after pop")
			}
			// Open it again, then close the whole panel: the list goes too.
			for _, s := range panelOf(u).sections {
				if ss, ok := s.(*starredInfoSection); ok {
					ss.row.Emit("clicked")
				}
			}
			l = starredListOf(u)
			if l == nil {
				failf("list not reopened")
				return true
			}
			chat, _ := u.c.Host().OpenChat()
			toggleChatInfo(u.c.Host(), chat)
			if !l.closed || starredListOf(u) != nil {
				failf("list kept after the panel closed")
			}
			return true
		}},
	)...)
}

// failingStarrer wraps the fake so every star fails.
type failingStarrer struct{ *fake.Backend }

func (failingStarrer) StarMessage(context.Context, string, string, bool) error {
	return errors.New("offline")
}

func TestStarFailureReverts(t *testing.T) {
	setupStar(t)
	fb := newM3(t)
	runUISteps(t, failingStarrer{fb}, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"star", func(u *ui) bool {
			a, ok := msgCtx(u, fake.M3MsgQuoteTarget)
			if !ok {
				return false
			}
			setStar(a.Host, a.Chat.ID, a.Msg, true)
			return true
		}},
		uiStep{"reverted", func(u *ui) bool {
			m, _ := u.c.Host().Message(fake.M3DirectID, fake.M3MsgQuoteTarget)
			return !m.Starred && toast(u) == "Couldn't star the message"
		}},
	)...)
}

// Real account (2026-12-13): the main menu's Starred messages page had no
// way back and Escape did nothing. Its header now has a back arrow before
// the title (WhatsApp; like the community home), Escape closes it (after
// full pages and the side panel), and a row still jumps to its message.
func TestStarredPageBack(t *testing.T) {
	setupStar(t)
	fb := newM3(t)
	var page *starredList
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"star", func(u *ui) bool {
			go func() { _ = fb.StarMessage(context.Background(), fake.M3DirectID, fake.M3MsgQuoteTarget, true) }()
			return true
		}},
		uiStep{"stored", func(u *ui) bool {
			list, _ := fb.StarredMessages(context.Background(), fake.M3DirectID)
			return len(list) == 1
		}},
		uiStep{"open", func(u *ui) bool {
			page = openStarredPage(u.c.Host())
			return page != nil && contentPage(u) == starredPageID
		}},
		uiStep{"header", func(u *ui) bool {
			if page.back == nil || page.back.TooltipText() != "Back" || !gtk.BaseWidget(page.back).IsAncestor(u.window) {
				failf("no back button in the page")
			}
			if !page.back.HasFocus() {
				failf("the back button should take the focus (Escape and Tab start in the page)")
			}
			page.back.Emit("clicked")
			if contentPage(u) != "" || !page.closed || starredHubOf(u.c.Host()).page != nil {
				failf("back did not close the page (content %q)", contentPage(u))
			}
			return true
		}},
		uiStep{"escape", func(u *ui) bool {
			page = openStarredPage(u.c.Host())
			if !pressShortcut(u.window, "Escape") || contentPage(u) != "" || !page.closed {
				failf("Escape did not close the page (content %q)", contentPage(u))
			}
			if pressShortcut(u.window, "Escape") {
				failf("Escape without the page was handled")
			}
			return true
		}},
		uiStep{"reopen", func(u *ui) bool {
			page = openStarredPage(u.c.Host())
			return page != nil
		}},
		uiStep{"loaded", func(u *ui) bool { return !page.loading && len(page.msgs) == 1 }},
		uiStep{"jump", func(u *ui) bool {
			page.activate(0)
			return true
		}},
		uiStep{"jumped", func(u *ui) bool {
			return u.chatView.ChatID() == fake.M3DirectID && page.closed && starredHubOf(u.c.Host()).page == nil
		}},
		uiStep{"escape after jump", func(u *ui) bool {
			// The page is gone: Escape is not the starred page's.
			if starredEscape(u.c.Host()) {
				failf("starredEscape handled Escape without the page")
			}
			return true
		}},
	)...)
}

// Review (2026-12-13): Escape shortcuts run in ID order (edit-cancel and
// reply-cancel before starred-escape), so with a reply or an edit active
// in the chat under the Starred page, Escape cancelled it unseen and left
// the page up. A reply or edit takes Escape only while its chat shows.
func TestStarredPageEscapeBeforeReplyAndEdit(t *testing.T) {
	setupStar(t)
	registerQuoteExtensions()
	registerEditExtensions()
	fb := newM3(t)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		stepReply(fake.M3MsgQuoteTarget),
		uiStep{"reply under the page", func(u *ui) bool {
			h := u.c.Host()
			if openStarredPage(h) == nil || contentPage(u) != starredPageID {
				failf("page did not open")
			}
			if escapeReply(h) {
				failf("escapeReply took Escape under the page")
			}
			if !pressShortcut(u.window, "Escape") || contentPage(u) != "" {
				failf("Escape did not close the page (content %q)", contentPage(u))
			}
			if rb := replyBarOf(h); !rb.active() {
				failf("the hidden reply was cancelled")
			}
			if !pressShortcut(u.window, "Escape") || replyBarOf(h).active() {
				failf("the second Escape did not cancel the shown reply")
			}
			return true
		}},
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"edit under the page", func(u *ui) bool {
			h := u.c.Host()
			if openStarredPage(h) == nil || contentPage(u) != starredPageID {
				failf("page did not open")
			}
			if escapeEdit(h) {
				failf("escapeEdit took Escape under the page")
			}
			if !pressShortcut(u.window, "Escape") || contentPage(u) != "" {
				failf("Escape did not close the page (content %q)", contentPage(u))
			}
			if !editBarOf(h).activeFor(fake.M3DirectID) {
				failf("the hidden edit was cancelled")
			}
			if !pressShortcut(u.window, "Escape") || editBarOf(h).activeFor(fake.M3DirectID) {
				failf("the second Escape did not cancel the shown edit")
			}
			return true
		}},
	)...)
}
