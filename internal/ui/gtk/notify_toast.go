package gtkui

// Native toasts (internal/notify) stand in for GNotification where GLib has
// no backend for it: on Windows. They take the same path up to here: the
// backend's rules, the preferences, the logout check, the cleaned text and
// the withdrawal of stale notifications. u.toasts is nil elsewhere.

import (
	"context"
	"crypto/rand"
	"log"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
)

// toastLockTimeout bounds how long a toast (or its reply) waits for a
// group's metadata.
const toastLockTimeout = 3 * time.Second

// newToaster makes the UI's toaster, nil for GNotification (a seam: tests
// record).
var newToaster = notify.New

// installToastActions routes toast activations, which arrive on a system
// thread, to the main loop. Main thread.
func (u *ui) installToastActions() {
	if u.toasts == nil {
		return
	}
	u.toastSession = rand.Text()
	u.toasts.SetHandler(func(a notify.Action) {
		u.poster.post(func() { u.toastAction(a) })
	})
}

// toastReplyable reports whether the toast of n offers a reply: it is about
// a message, in a chat that takes ours. It may ask the server: off the main
// thread.
func (u *ui) toastReplyable(n model.Notification) bool {
	return n.MessageID != "" && toastSendLock(u.ctx, u.b, n.ChatID) == lockNone
}

// toastSendLock is the send lock (composer_lock.go) of a chat that need not
// be open. Only groups are looked up: the backend refuses blocked contacts.
// As in the composer, a failed lookup counts as unlocked and the server
// decides.
func toastSendLock(ctx context.Context, b model.Backend, chatID string) sendLockReason {
	gs, ok := b.(model.GroupService)
	if !ok || chatKindOf(chatID) != model.ChatGroup {
		return lockNone
	}
	ctx, cancel := context.WithTimeout(ctx, toastLockTimeout)
	defer cancel()
	if r, err := groupSendLock(ctx, gs, chatID); err == nil {
		return r
	}
	return lockNone
}

// sendToast is sendNotification for a toast. Main thread.
func (u *ui) sendToast(n model.Notification, avatar string, reply bool, epoch int) {
	if u.ctx.Err() != nil || epoch != u.logouts {
		return
	}
	title, body := notifyPrefText(n.Title, n.Body, false)
	u.toasts.Show(notify.Options{
		ID: notificationID(n.ChatID), Session: u.toastSession,
		Title: title, Body: body, AvatarPath: avatar,
		ChatID: n.ChatID, MessageID: n.MessageID, Reply: reply,
	})
	u.recordNotified(n.ChatID, n.MessageID)
}

// sendCallToast is callSendNotification for a toast. Main thread.
func (u *ui) sendCallToast(n callNotice) {
	title, body := notifyPrefText(n.Title, n.Body, false)
	u.toasts.Show(notify.Options{
		ID: n.ID, Session: u.toastSession, Title: title, Body: body, ChatID: n.ChatJID, CallID: n.CallID, Join: n.Join, Quiet: n.Quiet, Take: n.Ends, CallBack: notify.Kind(n.CallBack),
	})
}

// toastAction runs a toast activation. Main thread.
func (u *ui) toastAction(a notify.Action) {
	switch a.Kind {
	case notify.Open:
		u.openChatFromNotification(a.ChatID)
	case notify.Reply:
		if a.Session != u.toastSession {
			// Shown by an earlier run or for an account since logged out:
			// the user decides whether to send it now.
			u.toastReplyUnsent(a)
			return
		}
		u.sendToastReply(a)
	case notify.AcceptCall:
		callCtlOf(u.c.host()).fromNotification(callAnswer, a.CallID)
	case notify.JoinCall:
		callCtlOf(u.c.host()).joinFromNotification(a.CallID)
	case notify.DeclineCall:
		callCtlOf(u.c.host()).fromNotification(callReject, a.CallID)
	case notify.CallBack, notify.CallBackVideo:
		callCtlOf(u.c.host()).callBack(a.ChatID, a.Kind == notify.CallBackVideo)
	}
}

// sendToastReply sends the text typed into a toast. The chat need not be
// open; when it is, the backend's pending echo shows the message there. A
// sent reply marks the chat read. Main thread.
func (u *ui) sendToastReply(a notify.Action) {
	ctx, b := u.ctx, u.b
	go func() {
		var m model.Message
		err := model.ErrNotAllowed
		if toastSendLock(ctx, b, a.ChatID) == lockNone {
			m, err = b.SendText(ctx, a.ChatID, a.Text)
		}
		if err != nil {
			u.poster.post(func() { u.toastReplyFailed(a, m) })
			return
		}
		if err := b.MarkRead(ctx, a.ChatID, []string{a.MessageID}); err != nil && ctx.Err() == nil {
			log.Print("notification reply: the chat was not marked read")
		}
	}()
}

// toastReplyFailed tells the user that a reply was not sent. m is the
// message as the backend stored it (marked failed, with Retry in its chat);
// without an ID it was refused and only the text is left. Main thread.
func (u *ui) toastReplyFailed(a notify.Action, m model.Message) {
	if a.Session != u.toastSession {
		return // logged out meanwhile
	}
	log.Print("notification reply: not sent")
	if m.ID == "" {
		u.toastReplyUnsent(a)
		return
	}
	text := i18n.T("Message not sent")
	if m.Status == model.StatusUnconfirmed {
		text = i18n.T("Delivery unconfirmed")
	}
	if callWindowActive(u.c.host()) {
		u.chatToast(text)
		return
	}
	chat, _ := u.sidebar.list.chat(a.ChatID)
	u.sendToast(model.Notification{ChatID: a.ChatID, MessageID: m.ID, Title: text, Body: chat.Name}, "", false, u.logouts)
}

// toastReplyUnsent opens the chat of a reply that was not sent, with the
// text in the composer (when that is empty) so it is not lost. Main thread.
func (u *ui) toastReplyUnsent(a notify.Action) {
	u.openChatFromNotification(a.ChatID)
	if u.chatView.ChatID() == a.ChatID {
		u.chatView.restoreDraft(a.Text)
	}
	u.chatToast(i18n.T("Message not sent"))
}
