// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// setupEdit isolates the registries and registers the menu, replies and
// edits.
func setupEdit(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerMessageMenuCore()
	registerQuoteExtensions()
	registerEditExtensions()
}

// stepStartEdit starts editing message id of the open chat.
func stepStartEdit(id string) uiStep {
	return uiStep{"edit " + id, func(u *ui) bool {
		h := u.c.Host()
		chat, _ := h.OpenChat()
		m, ok := h.Message(chat.ID, id)
		if !ok {
			return false
		}
		if !startEdit(h, chat, m) {
			failf("edit of %s did not start", id)
		}
		return true
	}}
}

// msgCtx is the action context of loaded message id in the open chat.
func msgCtx(u *ui, id string) (MessageActionCtx, bool) {
	h := u.c.Host()
	chat, _ := h.OpenChat()
	m, ok := h.Message(chat.ID, id)
	return MessageActionCtx{Host: h, Chat: chat, Msg: m}, ok
}

func TestEditFlow(t *testing.T) {
	setupEdit(t)
	fb := newM3(t)
	var eb *editBar
	submit := func(u *ui, text string) {
		u.chatView.input.buf.SetText(text)
		u.chatView.input.submit()
	}
	text := func(u *ui) string { return u.chatView.input.text() }
	stored := func(id string) model.Message {
		msgs, _ := fb.FetchMessages(context.Background(), fake.M3DirectID, 200, nil)
		for _, m := range msgs {
			if m.ID == id {
				return m
			}
		}
		return model.Message{}
	}
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"menu visibility", func(u *ui) bool {
			for id, want := range map[string]bool{fake.M3MsgOwnRecent: true, fake.M3MsgOwnOld: false, fake.M3MsgQuoteTarget: false} {
				a, ok := msgCtx(u, id)
				if !ok {
					return false
				}
				if editVisible(a) != want {
					failf("edit visible for %s = %v", id, !want)
				}
			}
			eb = editBarOf(u.c.Host())
			if eb == nil || gtk.BaseWidget(eb.Root()).Visible() {
				failf("edit bar %v", eb)
			}
			u.chatView.input.setText("my draft")
			return true
		}},
		stepReply(fake.M3MsgQuoteTarget),
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"editing", func(u *ui) bool {
			m, _ := u.c.Host().Message(fake.M3DirectID, fake.M3MsgOwnRecent)
			if !gtk.BaseWidget(eb.Root()).Visible() || eb.view.name.Text() != "Edit message" || text(u) != view.EditMarkup(m) {
				failf("bar %v name %q text %q", gtk.BaseWidget(eb.Root()).Visible(), eb.view.name.Text(), text(u))
			}
			if rb := replyBarOf(u.c.Host()); rb.active() {
				failf("reply kept while editing")
			}
			if !u.chatView.input.view.IsFocus() || eb.close.TooltipText() != "Cancel edit" {
				failf("focus / tooltip %q", eb.close.TooltipText())
			}
			if !pressShortcut(u.window, "Escape") {
				failf("escape not consumed")
			}
			if eb.activeFor(fake.M3DirectID) || text(u) != "my draft" || gtk.BaseWidget(eb.Root()).Visible() {
				failf("escape: active %v text %q", eb.activeFor(fake.M3DirectID), text(u))
			}
			if cancelEdit(u.c.Host()) {
				failf("cancel without an edit")
			}
			return true
		}},
		// Starting a reply ends the edit.
		stepStartEdit(fake.M3MsgOwnRecent),
		stepReply(fake.M3MsgQuoteTarget),
		uiStep{"reply ends edit", func(u *ui) bool {
			if eb.activeFor(fake.M3DirectID) || text(u) != "my draft" || !replyBarOf(u.c.Host()).active() {
				failf("reply during edit: active %v text %q", eb.activeFor(fake.M3DirectID), text(u))
			}
			replyBarOf(u.c.Host()).clear()
			return true
		}},
		// Save.
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"save", func(u *ui) bool { submit(u, "*Edited* text"); return true }},
		uiStep{"saved", func(u *ui) bool {
			m := stored(fake.M3MsgOwnRecent)
			return !u.chatView.input.held && m.Text == "Edited text" && m.Edited
		}},
		uiStep{"after save", func(u *ui) bool {
			if eb.activeFor(fake.M3DirectID) || text(u) != "my draft" {
				failf("after save: active %v text %q", eb.activeFor(fake.M3DirectID), text(u))
			}
			m, _ := u.c.Host().Message(fake.M3DirectID, fake.M3MsgOwnRecent)
			return m.Text == "Edited text" && m.Edited // the timeline follows the update
		}},
		// Edited before: the latest text is offered.
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"latest text", func(u *ui) bool {
			if text(u) != "*Edited* text" {
				failf("prefill %q", text(u))
			}
			// Unchanged: the edit ends without sending.
			u.chatView.input.submit()
			return true
		}},
		uiStep{"unchanged", func(u *ui) bool { return !eb.activeFor(fake.M3DirectID) && !u.chatView.input.held }},
		// Blank text is refused and the edit stays.
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"blank", func(u *ui) bool {
			submit(u, "   ")
			if !eb.activeFor(fake.M3DirectID) || u.chatView.input.held {
				failf("blank edit: active %v held %v", eb.activeFor(fake.M3DirectID), u.chatView.input.held)
			}
			fb.FailEdits(errors.New("offline"))
			submit(u, "will fail")
			return true
		}},
		uiStep{"failed", func(u *ui) bool { return !u.chatView.input.held && toast(u) != "" }},
		uiStep{"failure keeps the edit", func(u *ui) bool {
			if !eb.activeFor(fake.M3DirectID) || text(u) != "will fail" || toast(u) != "Couldn't edit the message" {
				failf("failure: active %v text %q toast %q", eb.activeFor(fake.M3DirectID), text(u), toast(u))
			}
			if m := stored(fake.M3MsgOwnRecent); m.Text != "Edited text" {
				failf("failed edit stored %q", m.Text)
			}
			// An unknown outcome keeps the new text: the edit ends.
			fb.FailEdits(fmt.Errorf("timed out: %w", model.ErrUnconfirmed))
			submit(u, "maybe sent")
			return true
		}},
		uiStep{"unconfirmed", func(u *ui) bool {
			return !u.chatView.input.held && toast(u) == "Your edit may not have reached everyone"
		}},
		uiStep{"unconfirmed ends the edit", func(u *ui) bool {
			if eb.activeFor(fake.M3DirectID) || text(u) != "my draft" || stored(fake.M3MsgOwnRecent).Text != "maybe sent" {
				failf("unconfirmed: active %v text %q stored %q", eb.activeFor(fake.M3DirectID), text(u), stored(fake.M3MsgOwnRecent).Text)
			}
			fb.FailEdits(nil)
			return true
		}},
		// The window passed while editing: the edit is cancelled.
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"expire", func(u *ui) bool {
			fb.FailEdits(fmt.Errorf("x: %w", model.ErrExpired))
			submit(u, "too late")
			return true
		}},
		uiStep{"expired", func(u *ui) bool {
			return !u.chatView.input.held && toast(u) == "This message can no longer be edited" && !eb.activeFor(fake.M3DirectID)
		}},
		uiStep{"expired cancels the edit", func(u *ui) bool {
			if text(u) != "my draft" || gtk.BaseWidget(eb.Root()).Visible() || stored(fake.M3MsgOwnRecent).Text != "maybe sent" {
				failf("expired: text %q stored %q", text(u), stored(fake.M3MsgOwnRecent).Text)
			}
			fb.FailEdits(nil)
			return true
		}},
		// A chat switch ends the edit; the draft from before it is kept.
		uiStep{"switch", func(u *ui) bool { u.sidebar.Select(fake.M3GroupID); return true }},
		uiStep{"switched", func(u *ui) bool { return u.chatView.ChatID() == fake.M3GroupID }},
		uiStep{"draft kept", func(u *ui) bool {
			if eb.chatID != "" || u.chatView.drafts[fake.M3DirectID] != "my draft" {
				failf("after switch: chat %q draft %q", eb.chatID, u.chatView.drafts[fake.M3DirectID])
			}
			return true
		}},
		stepOpen(fake.M3DirectID),
		uiStep{"draft back", func(u *ui) bool { return text(u) == "my draft" }},
		// Deleting the message ends its edit.
		stepStartEdit(fake.M3MsgOwnRecent),
		uiStep{"delete", func(u *ui) bool {
			go fb.DeleteForMe(context.Background(), fake.M3DirectID, []string{fake.M3MsgOwnRecent})
			return true
		}},
		uiStep{"deleted ends edit", func(u *ui) bool { return !eb.activeFor(fake.M3DirectID) && text(u) == "my draft" }},
	)...)
}

func TestEditStartRefused(t *testing.T) {
	setupEdit(t)
	fb := newM3(t)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		uiStep{"refused", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, ok := h.Message(chat.ID, fake.M3MsgOwnRecent)
			if !ok {
				return false
			}
			if startEdit(nil, chat, m) || startEdit(h, model.Chat{ID: fake.M3GroupID}, m) ||
				startEdit(h, chat, model.Message{}) || startEdit(h, chat, model.Message{ID: "x", ChatID: fake.M3GroupID}) {
				failf("startEdit accepted a foreign message")
			}
			// A send in flight holds the chat: no edit starts.
			h.chat.pending = map[string]*pendingSend{chat.ID: {chatID: chat.ID}}
			if startEdit(h, chat, m) {
				failf("edit started during a send")
			}
			delete(h.chat.pending, chat.ID)
			return true
		}},
	)...)
}
