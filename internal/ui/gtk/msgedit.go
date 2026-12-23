package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Editing our own messages (wave 3; WhatsApp: "Edit" for 15 minutes after
// sending). The "edit" message action puts the composer in edit mode: the
// edit bar above the input shows the original message and the input holds
// its text as markup. Enter saves (the "edit" send interceptor sends the
// edit off the main thread); Escape, the close button, a chat switch and
// the message's deletion cancel it and put back what the composer held
// before. An unchanged text just ends the edit; a failed save keeps the
// edit open and shows a toast, except when the edit window passed (the
// edit is cancelled) or the outcome is unknown (the new text stays, so
// the edit ends). The save has a generous deadline (editSaveTimeout):
// whatsmeow's context-aware steps of a send (group and device lookups,
// waiting for the server's answer, a re-send waiting for a reconnect) can
// take minutes while the composer is held; the backend reports a save cut
// short as an unknown outcome. The deadline does not bound the wait for
// whatsmeow's send lock (messageSendLock.Lock ignores the context): a save
// queued behind another send waits for it however long it takes.

// editSaveTimeout bounds an edit save (a variable so tests can lower it).
var editSaveTimeout = 3 * time.Minute

const (
	actionEdit      = "edit"
	orderEdit       = 15
	editInterceptPr = attachInterceptPrio - 5 // before attachments: an edit never sends files
)

// iconMsgEdit is Material "edit" (a pencil).
var iconMsgEdit = iconDef{24, "M3 17.25V21h3.75L17.81 9.94l-3.75-3.75L3 17.25zM20.71 7.04c.39-.39.39-1.02 0-1.41l-2.34-2.34c-.39-.39-1.02-.39-1.41 0l-1.83 1.83 3.75 3.75 1.83-1.83z"}

func init() { registerEditExtensions() }

// registerEditExtensions registers the edit action, bar, interceptor,
// Escape shortcut and the handlers ending an edit whose message went away
// (init; tests call it after isolateExtensions).
func registerEditExtensions() {
	registerMessageAction(MessageAction{ID: actionEdit, Label: "Edit", Icon: &iconMsgEdit, Order: orderEdit,
		Visible: editVisible, Activate: func(a MessageActionCtx) { startEdit(a.Host, a.Chat, a.Msg) }})
	registerComposerAccessory(ComposerAccessorySpec{ID: "edit", Slot: ComposerAbove, Order: 5, New: newEditBar})
	registerSendInterceptor(editInterceptPr, editIntercept)
	registerShortcut(Shortcut{ID: "edit-cancel", Trigger: "Escape", Activate: escapeEdit})
	registerEventHandler(model.EventMessageRemoved, "edit-cancel", dropEditedMessage)
	registerEventHandler(model.EventMessageDeleted, "edit-cancel", dropEditedMessage)
}

// serverNowOf is the backend's server-time estimate (model.ServerClock),
// else the UI clock.
func serverNowOf(h *Host) time.Time {
	if h != nil {
		if sc, ok := h.Backend().(model.ServerClock); ok {
			return sc.ServerNow()
		}
	}
	return hostNow(h)
}

// editorOf is the backend's model.MessageEditor (nil without).
func editorOf(h *Host) model.MessageEditor {
	if h == nil {
		return nil
	}
	ed, _ := h.Backend().(model.MessageEditor)
	return ed
}

// editVisible: the backend edits and view.CanEdit allows it by the
// server-time estimate; not while the chat is send-locked.
func editVisible(a MessageActionCtx) bool {
	return editorOf(a.Host) != nil &&
		view.CanEdit(a.Msg, a.Chat, sendLocked(a.Host, a.Chat.ID), serverNowOf(a.Host))
}

// composerEditingClass marks the composer's input row while the edit bar
// sits on it: the row's top corners are square then, as under the reply
// bar (its "replying" class), so bar and row make one card.
const composerEditingClass = "editing"

// editBar is the "edit" composer accessory: the message being edited and
// a close button. It contributes no send options; the edit interceptor
// reads it.
type editBar struct {
	h     *Host
	root  *gtk.Box
	view  *quoteView
	close *gtk.Button

	chatID   string // chat of the edit; "" = not editing
	msgID    string
	original string // the markup the edit started with
	draft    string // the composer text before the edit (put back after it)
}

func newEditBar(h *Host) ComposerAccessory {
	e := &editBar{h: h, view: newQuoteView(h)}
	e.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	e.root.AddCSSClass("reply-bar")
	e.root.AddCSSClass("edit-bar")
	e.root.SetVisible(false)
	e.view.box.SetHExpand(true)
	e.root.Append(e.view.box)
	e.close = gtk.NewButton()
	e.close.AddCSSClass("reply-bar-close")
	e.close.SetChild(newIcon(iconQuoteClose, 20, ""))
	e.close.SetTooltipText(i18n.T("Cancel edit"))
	e.close.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.T("Cancel edit"))})
	// Inside the card and centred, like the reply bar's.
	e.close.SetVAlign(gtk.AlignCenter)
	e.close.ConnectClicked(func() {
		e.cancel()
		e.h.ComposerFocus()
	})
	e.view.box.Append(e.close)
	return e
}

func (e *editBar) Root() gtk.Widgetter { return e.root }

// SetChat ends an edit of another chat. The chat view saved the edit text
// as that chat's draft just before: the draft from before the edit
// replaces it.
func (e *editBar) SetChat(chat model.Chat) {
	if e.chatID == "" || chat.ID == e.chatID {
		return
	}
	if v := e.h.chat; v != nil && v.drafts != nil {
		if e.draft != "" {
			v.drafts[e.chatID] = e.draft
		} else {
			delete(v.drafts, e.chatID)
		}
	}
	e.reset()
}

// SendOptions: an edit adds no options (the interceptor handles it).
func (e *editBar) SendOptions(string) model.SendOptions { return model.SendOptions{} }

// Sent ends a saved edit of chatID; the composer (cleared by the send
// flow) gets back the text it held before the edit.
func (e *editBar) Sent(chatID string) {
	if chatID != e.chatID {
		return
	}
	draft := e.draft
	e.reset()
	if draft != "" && e.h.chat != nil && e.h.chat.ctl.chatID() == chatID && e.h.chat.input.text() == "" {
		e.h.chat.input.restore(draft)
	}
}

// activeFor reports whether chatID's message is being edited.
func (e *editBar) activeFor(chatID string) bool { return e.chatID != "" && e.chatID == chatID }

// set starts editing message m of chatID: the composer's text is kept as
// the draft to put back and replaced by markup.
func (e *editBar) set(chatID string, m model.Message, markup string) {
	in := e.h.chat.input
	if !e.activeFor(chatID) {
		e.draft = in.text()
	}
	e.chatID, e.msgID, e.original = chatID, m.ID, markup
	dark := false
	if c := e.h.Context(); c != nil && c.Dark != nil {
		dark = c.Dark()
	}
	e.view.show(view.QuoteOf(m), dark)
	e.view.name.SetText(i18n.T("Edit message"))
	e.root.SetVisible(true)
	setClass(&in.row.Widget, composerEditingClass, true)
	in.setText(markup)
}

// cancel ends the edit and puts the composer's previous text back.
func (e *editBar) cancel() {
	if e.chatID == "" {
		return
	}
	draft := e.draft
	e.reset()
	if e.h.chat != nil {
		e.h.chat.input.setText(draft)
	}
}

// reset hides the bar and forgets the edit.
func (e *editBar) reset() {
	e.chatID, e.msgID, e.original, e.draft = "", "", "", ""
	e.view.dropThumb()
	e.root.SetVisible(false)
	if e.h.chat != nil && e.h.chat.input != nil {
		setClass(&e.h.chat.input.row.Widget, composerEditingClass, false)
	}
}

// editBarOf is the edit bar of h's composer (nil without one).
func editBarOf(h *Host) *editBar {
	if h == nil || h.chat == nil || h.chat.input == nil {
		return nil
	}
	for _, a := range h.chat.input.acc.all {
		if eb, ok := a.(*editBar); ok {
			return eb
		}
	}
	return nil
}

// startEdit puts the composer in edit mode for m of chat (the open chat,
// not send-locked): an active reply is dropped and the composer focused.
// It reports whether the edit started. Main thread.
func startEdit(h *Host, chat model.Chat, m model.Message) bool {
	eb := editBarOf(h)
	if eb == nil || chat.ID == "" || m.ID == "" || (m.ChatID != "" && m.ChatID != chat.ID) {
		return false
	}
	if open, ok := h.OpenChat(); !ok || open.ID != chat.ID || sendLocked(h, chat.ID) {
		return false
	}
	if h.chat.pending[chat.ID] != nil { // a send of this chat is in flight
		return false
	}
	if rb := replyBarOf(h); rb != nil && rb.active() {
		rb.clear()
	}
	eb.set(chat.ID, m, view.EditMarkup(m))
	h.ComposerFocus()
	return true
}

// escapeEdit (Escape) is cancelEdit while the chat shows: under a page
// that covers it (Host.chatCovered) Escape is the page's.
func escapeEdit(h *Host) bool { return !h.chatCovered() && cancelEdit(h) }

// cancelEdit ends an active edit; false when there is none, so Escape
// goes on.
func cancelEdit(h *Host) bool {
	eb := editBarOf(h)
	if eb == nil || eb.chatID == "" {
		return false
	}
	eb.cancel()
	return true
}

// dropEditedMessage ends the edit when its message was deleted for us or
// for everyone.
func dropEditedMessage(h *Host, ev model.Event) {
	eb := editBarOf(h)
	if eb != nil && eb.activeFor(ev.ChatID) && slices.Contains(ev.MessageIDs, eb.msgID) {
		eb.cancel()
	}
}

// editIntercept saves an edit: when req's chat is being edited it takes
// the send. An unchanged text ends the edit without sending; otherwise
// the edit is sent off the main thread and done reports the outcome (a
// failure also shows a toast). An unknown outcome (model.ErrUnconfirmed)
// counts as saved; an expired window (model.ErrExpired) cancels the
// edit. Blank text is left to the default send, which refuses it.
func editIntercept(h *Host, req SendRequest, done func(bool)) bool {
	eb := editBarOf(h)
	if eb == nil || !eb.activeFor(req.ChatID) || strings.TrimSpace(req.Text) == "" {
		return false
	}
	if req.Text == eb.original {
		done(true)
		return true
	}
	ed := editorOf(h)
	if ed == nil {
		return false
	}
	chatID, msgID, text := req.ChatID, eb.msgID, req.Text
	parent := ctxOf(h.c)
	go func() {
		err := saveEdit(parent, ed, chatID, msgID, text)
		saved := err == nil || errors.Is(err, model.ErrUnconfirmed)
		done(saved) // posts first: the hold ends before the toast and a cancel
		if err != nil {
			h.c.Post(func() {
				if errors.Is(err, model.ErrExpired) && eb.activeFor(chatID) && eb.msgID == msgID {
					eb.cancel()
				}
				h.Toast(editErrorText(err))
			})
		}
	}()
	return true
}

// saveEdit sends an edit with editSaveTimeout as its deadline. Network
// and disk I/O; never call it on the GTK main thread.
func saveEdit(parent context.Context, ed model.MessageEditor, chatID, msgID, text string) error {
	ctx, cancel := context.WithTimeout(parent, editSaveTimeout)
	defer cancel()
	_, err := ed.EditMessage(ctx, chatID, msgID, text)
	return err
}

// editErrorText is the toast of a failed edit.
func editErrorText(err error) string {
	switch {
	case errors.Is(err, model.ErrUnconfirmed):
		return i18n.T("Your edit may not have reached everyone")
	case errors.Is(err, model.ErrExpired):
		return i18n.T("This message can no longer be edited")
	case errors.Is(err, model.ErrOffline):
		return i18n.T("Couldn't edit the message. Check your connection.")
	}
	return i18n.T("Couldn't edit the message")
}
