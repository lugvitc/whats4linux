package gtkui

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The delete dialog (WhatsApp Web): "Delete message?" with "Delete for
// everyone" (own messages within view.RevokeWindow, or others' in a group
// we administer), "Delete for me" and "Cancel", stacked right-aligned. It
// is drawn inside the window as a full page with a dimmed backdrop, like
// the chat info confirmations, so screenshots capture it and nothing else
// can be clicked while it is open. The timeline changes only through the
// backend's events (no optimistic removal).

// deletePageID is the full page hosting the delete dialog.
const deletePageID = "m3-delete"

// deleteTimeout bounds one Revoke / DeleteForMe call.
const deleteTimeout = 30 * time.Second

// menuExtKey keeps the open delete dialog and message info panel per Host.
const menuExtKey = "m3.menu"

// menuState is the per-Host state of the menu's dialog and panel.
type menuState struct {
	dialog *deleteDialog
	info   *msgInfoPanel
}

func menuStateOf(h *Host) *menuState {
	return hostExt(h, menuExtKey, func() *menuState { return &menuState{} })
}

// deleteChoices reports which delete buttons m offers: forMe for anything
// but a system notice or our message still being sent (an incoming
// message's status is not a send state); everyone per view.CanRevoke
// (admin: we administer the group).
func deleteChoices(m model.Message, chat model.Chat, admin bool, now time.Time) (everyone, forMe bool) {
	if m.Kind == model.KindPinNotice || (m.FromMe && m.Status == model.StatusPending) {
		return false, false
	}
	return view.CanRevoke(m, chat, admin, now), true
}

// deleteErrorText is the toast for a failed "Delete for everyone" (""
// for nil).
func deleteErrorText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, model.ErrExpired):
		return i18n.T("You can no longer delete this message for everyone")
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("You can't delete this message for everyone")
	}
	return deleteForMeErrorText(err)
}

// deleteForMeErrorText is the toast for a failed delete ("" for nil): the
// settings' offline toast when the account is not connected (an error
// wrapping model.ErrOffline, or a timeout: isOffline), else a generic one.
func deleteForMeErrorText(err error) string {
	switch {
	case err == nil:
		return ""
	case isOffline(err):
		return i18n.T(settingsErrOffline)
	}
	return i18n.T("Couldn't delete message")
}

// senderLabel names the sender of m: its name in the message, the cached
// contact name, else "+<digits>" / "~<lid digits>".
func senderLabel(h *Host, m model.Message) string {
	if m.SenderName != "" {
		return m.SenderName
	}
	label, _ := view.QuoteSender(model.Quote{SenderID: m.SenderID}, h.Name)
	return label
}

// deleteDialog is an open delete dialog. Main thread only.
type deleteDialog struct {
	h        *Host
	chat     model.Chat
	msg      model.Message
	root     *gtk.Box
	card     *gtk.Box
	title    *gtk.Label
	body     *gtk.Label
	everyone *gtk.Button
	forMe    *gtk.Button
	cancel   *gtk.Button
	layer    *gtk.Widget // the full-page layer while shown
	finished bool
}

// openDeleteDialog asks how to delete m. For others' messages in a group
// it looks up our admin status (D7) and shows "Delete for everyone" once
// that answers. It returns nil (nothing shown) without a window or a
// backend that can delete, or when m offers no delete.
func openDeleteDialog(h *Host, chat model.Chat, m model.Message) *deleteDialog {
	if h == nil || h.u == nil || messageActionsOf(h) == nil {
		return nil
	}
	everyone, forMe := deleteChoices(m, chat, false, hostNow(h))
	if !forMe {
		return nil
	}
	d := &deleteDialog{h: h, chat: chat, msg: m}
	d.build()
	d.everyone.SetVisible(everyone)
	st := menuStateOf(h)
	st.dialog = d
	h.ShowPage(FullPage{ID: deletePageID, Body: d.root, OnClose: func() {
		if d.layer != nil {
			d.layer.RemoveCSSClass("info-dialog-layer")
		}
		if st.dialog == d {
			st.dialog = nil
		}
		d.finished = true
	}})
	d.cancel.GrabFocus()
	if !m.FromMe && chat.Kind == model.ChatGroup {
		selfIsAdmin(h, chat, d.setAdmin)
	}
	return d
}

// setAdmin re-evaluates "Delete for everyone" with our admin status.
func (d *deleteDialog) setAdmin(admin bool) {
	if d.finished {
		return
	}
	everyone, _ := deleteChoices(d.msg, d.chat, admin, hostNow(d.h))
	d.everyone.SetVisible(everyone)
}

func (d *deleteDialog) build() {
	d.title = gtk.NewLabel(i18n.T("Delete message?"))
	d.title.AddCSSClass("info-dialog-title")
	d.title.SetXAlign(0)
	d.title.SetWrap(true)
	d.title.SetMaxWidthChars(40)

	d.card = gtk.NewBox(gtk.OrientationVertical, 12)
	d.card.AddCSSClass("info-dialog")
	d.card.AddCSSClass("msg-delete-dialog")
	d.card.SetHAlign(gtk.AlignCenter)
	d.card.SetVAlign(gtk.AlignCenter)
	d.card.SetVExpand(true)
	d.card.SetSizeRequest(360, -1)
	d.card.Append(d.title)

	d.body = gtk.NewLabel("")
	d.body.AddCSSClass("info-dialog-body")
	d.body.SetXAlign(0)
	d.body.SetWrap(true)
	d.body.SetMaxWidthChars(40)
	if !d.msg.FromMe {
		d.body.SetText(i18n.Tf("Delete message from %s?", senderLabel(d.h, d.msg)))
	}
	d.body.SetVisible(!d.msg.FromMe)
	d.card.Append(d.body)

	d.everyone = deleteButton(i18n.T("Delete for everyone"), func() { d.run(true) })
	d.forMe = deleteButton(i18n.T("Delete for me"), func() { d.run(false) })
	d.cancel = deleteButton(i18n.T("Cancel"), func() { d.dismiss() })
	buttons := gtk.NewBox(gtk.OrientationVertical, 8)
	buttons.AddCSSClass("msg-delete-buttons")
	buttons.SetHAlign(gtk.AlignEnd)
	buttons.Append(d.everyone)
	buttons.Append(d.forMe)
	buttons.Append(d.cancel)
	d.card.Append(buttons)

	// Clicks on the card must not reach the backdrop.
	cardClick := gtk.NewGestureClick()
	cardClick.SetPropagationPhase(gtk.PhaseTarget)
	cardClick.ConnectPressed(func(int, float64, float64) { cardClick.SetState(gtk.EventSequenceClaimed) })
	d.card.AddController(cardClick)

	d.root = gtk.NewBox(gtk.OrientationVertical, 0)
	d.root.AddCSSClass("info-dialog-backdrop")
	d.root.SetHExpand(true)
	d.root.SetVExpand(true)
	d.root.Append(d.card)
	backdrop := gtk.NewGestureClick()
	backdrop.ConnectReleased(func(int, float64, float64) { d.dismiss() })
	d.root.AddController(backdrop)
	d.root.ConnectMap(func() {
		if p := gtk.BaseWidget(d.root).Parent(); p != nil {
			d.layer = gtk.BaseWidget(p)
			d.layer.AddCSSClass("info-dialog-layer")
		}
	})
}

func deleteButton(label string, onClick func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.AddCSSClass("msg-delete-button")
	b.SetHAlign(gtk.AlignEnd)
	b.ConnectClicked(onClick)
	return b
}

// dismiss closes the dialog without deleting (Cancel, backdrop; Escape
// closes the page directly).
func (d *deleteDialog) dismiss() {
	if !d.finished {
		d.h.ClosePage(deletePageID)
	}
}

// run closes the dialog and deletes off the main thread; a failure shows
// a toast.
func (d *deleteDialog) run(everyone bool) {
	if d.finished {
		return
	}
	d.dismiss()
	ma := messageActionsOf(d.h)
	if ma == nil || d.h.c.Post == nil {
		return
	}
	h, chatID, id := d.h, d.msg.ChatID, d.msg.ID
	if chatID == "" {
		chatID = d.chat.ID
	}
	post, parent := h.c.Post, ctxOf(h.c)
	go func() {
		ctx, cancel := context.WithTimeout(parent, deleteTimeout)
		defer cancel()
		var err error
		if everyone {
			err = ma.Revoke(ctx, chatID, id)
		} else {
			err = ma.DeleteForMe(ctx, chatID, []string{id})
		}
		if err == nil {
			return
		}
		log.Printf("delete %s/%s (everyone=%v): %v", chatID, id, everyone, err)
		post(func() {
			if everyone {
				h.Toast(deleteErrorText(err))
			} else {
				h.Toast(deleteForMeErrorText(err))
			}
		})
	}()
}

// onDialogEvent keeps an open dialog in step with the timeline: it closes
// when its message is removed, and "Delete for everyone" hides once the
// message is revoked.
func onDialogEvent(h *Host, ev model.Event) {
	d := menuStateOf(h).dialog
	if d == nil || d.finished || ev.ChatID != d.chat.ID || !slices.Contains(ev.MessageIDs, d.msg.ID) {
		return
	}
	switch ev.Type {
	case model.EventMessageRemoved:
		d.dismiss()
	case model.EventMessageDeleted:
		d.msg.Deleted = true
		d.everyone.SetVisible(false)
	}
}
