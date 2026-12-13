// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestForwardedLabelInBubble(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	c := &Context{Ctx: context.Background(), Backend: menuActionsBackend{}, Now: func() time.Time { return menuT0 },
		Dark: func() bool { return false }, Post: func(func()) {}}
	w := newTimelineRow(c)
	win := gtk.NewWindow()
	win.SetChild(w.root)
	win.Present()
	defer win.Destroy()
	cases := []struct {
		m       model.Message
		visible bool
		text    string
	}{
		{model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: "a", At: menuT0}, false, ""},
		{model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "a", At: menuT0, Forwarded: true, ForwardingScore: 1}, true, "Forwarded"},
		{model.Message{ID: "3", ChatID: "c", Kind: model.KindText, Text: "a", At: menuT0, Forwarded: true, ForwardingScore: 5}, true, "Forwarded many times"},
		{model.Message{ID: "4", ChatID: "c", Kind: model.KindText, Text: "a", At: menuT0, Forwarded: true}, true, "Forwarded"},
		{model.Message{ID: "5", ChatID: "c", Kind: model.KindDeleted, At: menuT0, Forwarded: true, Deleted: true}, false, ""},
	}
	for _, tc := range cases {
		w.bind(msgRow(tc.m), false)
		if w.forwarded.Visible() != tc.visible || (tc.visible && w.fwdLabel.Text() != tc.text) {
			t.Fatalf("%s: visible %v text %q", tc.m.ID, w.forwarded.Visible(), w.fwdLabel.Text())
		}
	}
}

// setupForward isolates the registries and registers the menu and
// forwarding.
func setupForward(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerMessageMenuCore()
	registerForwardExtensions()
}

// forwardIndex is the shown index of chat id (-1 = not shown).
func forwardIndex(d *forwardDialog, id string) int {
	return slices.IndexFunc(d.shown, func(c model.Chat) bool { return c.ID == id })
}

func TestForwardDialogFlow(t *testing.T) {
	setupForward(t)
	fb := newM3(t)
	var d *forwardDialog
	var targets []string
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"menu visibility", func(u *ui) bool {
			for id, want := range map[string]bool{fake.M3MsgQuoteTarget: true, fake.M3MsgOwnRecent: true} {
				a, ok := msgCtx(u, id)
				if !ok {
					return false
				}
				if forwardVisible(a) != want {
					failf("forward visible for %s = %v", id, !want)
				}
			}
			return true
		}},
		uiStep{"open", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(chat.ID, fake.M3MsgQuoteTarget)
			d = forwardOpen(h, chat, m, nil)
			if d == nil {
				failf("no forward dialog")
				return true
			}
			if forwardOpen(h, chat, m, nil) != nil {
				failf("second dialog opened")
			}
			if d.send.Sensitive() {
				failf("send enabled with nothing selected")
			}
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return d.loaded && len(d.shown) >= 6 }},
		uiStep{"select up to five", func(u *ui) bool {
			if d.loadErr || d.stack.VisibleChildName() != "list" {
				failf("list state %q", d.stack.VisibleChildName())
			}
			for _, c := range d.shown {
				if c.Kind != model.ChatDirect && c.Kind != model.ChatGroup {
					failf("non-forwardable chat listed: %+v", c)
				}
			}
			for i := 0; i < 5; i++ {
				if !d.toggle(i) {
					failf("toggle %d refused", i)
				}
				targets = append(targets, d.shown[i].ID)
			}
			if d.toggle(5) || len(d.selected) != 5 {
				failf("sixth chat selected (%d)", len(d.selected))
			}
			if !d.hint.Visible() || d.hint.Text() != "You can share with up to 5 chats" || !d.send.Sensitive() {
				failf("hint %q visible %v send %v", d.hint.Text(), d.hint.Visible(), d.send.Sensitive())
			}
			// Deselect and reselect.
			if !d.toggle(4) || len(d.selected) != 4 || d.hint.Visible() {
				failf("deselect: %d", len(d.selected))
			}
			d.toggle(4)
			// A search keeps the selection; selected names are summarised.
			d.search.SetText("zzz-no-such-chat")
			if d.stack.VisibleChildName() != "empty" || len(d.selected) != 5 {
				failf("search: %q %d", d.stack.VisibleChildName(), len(d.selected))
			}
			d.search.SetText("")
			if d.summary.Text() == "" {
				failf("no summary")
			}
			d.submit()
			if !d.sending || d.send.Sensitive() {
				failf("not sending")
			}
			return true
		}},
		uiStep{"sent", func(u *ui) bool { return d.closed && forwardStateOf(u.c.Host()).dialog == nil }},
		uiStep{"copies stored", func(u *ui) bool {
			for _, id := range targets {
				msgs, err := fb.FetchMessages(context.Background(), id, 5, nil)
				if err != nil || len(msgs) == 0 {
					failf("chat %s: %v", id, err)
					return true
				}
				last := msgs[len(msgs)-1]
				if !last.FromMe || !last.Forwarded {
					failf("chat %s last %+v", id, last)
				}
			}
			return true
		}},
		// Errors: a failure that stored nothing keeps the dialog with the
		// error; one that stored copies closes it with a toast (sending
		// again would duplicate them).
		uiStep{"errors", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(chat.ID, fake.M3MsgQuoteTarget)
			d = forwardOpen(h, chat, m, nil)
			d.sending = true
			d.done(nil, errors.New("boom"))
			if d.closed || !d.errLabel.Visible() || d.errLabel.Text() != "Couldn't forward the message" || d.sending {
				failf("nothing stored: closed %v err %q", d.closed, d.errLabel.Text())
			}
			d.done(nil, fmt.Errorf("x: %w", model.ErrExpired))
			if d.closed || d.errLabel.Text() != "Media expired" {
				failf("expired: closed %v err %q", d.closed, d.errLabel.Text())
			}
			sent := model.Message{ID: "a", Status: model.StatusSent}
			failed := model.Message{ID: "b", Status: model.StatusFailed}
			d.done([]model.Message{sent, failed}, errors.New("boom"))
			if !d.closed || toast(u) != "Couldn't forward the message to every chat" {
				failf("partial failure: closed %v toast %q", d.closed, toast(u))
			}
			// Every copy stored but none sent: closed, with the error.
			d = forwardOpen(h, chat, m, nil)
			d.sending = true
			d.done([]model.Message{failed}, fmt.Errorf("x: %w", model.ErrOffline))
			if !d.closed || toast(u) != "Couldn't forward the message. Check your connection." {
				failf("complete failure: closed %v toast %q", d.closed, toast(u))
			}
			// A dialog closed meanwhile shows a toast instead.
			d = forwardOpen(h, chat, m, nil)
			d.close()
			d.done(nil, errors.New("late"))
			if toast(u) != "Couldn't forward the message" {
				failf("closed dialog: toast %q", toast(u))
			}
			return true
		}},
	)...)
}

func TestForwardDialogManyTimes(t *testing.T) {
	setupForward(t)
	fb := newM3(t)
	var d *forwardDialog
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"open", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, ok := h.Message(chat.ID, fake.M3MsgQuoteTarget)
			if !ok {
				return false
			}
			m.Forwarded, m.ForwardingScore = true, model.ForwardedManyScore
			d = forwardOpen(h, chat, m, nil)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return d.loaded }},
		uiStep{"one chat", func(u *ui) bool {
			if !d.toggle(0) || d.toggle(1) || len(d.selected) != 1 {
				failf("limit 1: %d", len(d.selected))
			}
			if d.hint.Text() != "Messages forwarded many times can be shared with one chat at a time" {
				failf("hint %q", d.hint.Text())
			}
			if i := forwardIndex(d, fake.M3GroupID); i < 0 {
				failf("group not listed")
			}
			d.close()
			return true
		}},
		uiStep{"closed", func(u *ui) bool { return d.closed }},
	)...)
}
