package gtkui

// Incoming call notification (React had none): while an incoming call
// rings and the window is not in front of the user, a desktop
// notification offers Answer and Decline (app.call-answer /
// app.call-reject, targeted at the call's ID so a stale notification does
// nothing); its default action presents the window on the caller's chat
// (app.open-chat). It is withdrawn as soon as the call stops ringing, on
// logout and at shutdown.

import (
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	actionCallAnswer = "call-answer" // app.call-answer(s callID)
	actionCallReject = "call-reject" // app.call-reject(s callID)
	callNotifyPrefix = "call:"
	callNotifyCat    = "call.incoming" // freedesktop notification category
)

// callNotificationID is the GNotification ID of call id's notification.
func callNotificationID(id string) string { return callNotifyPrefix + id }

// callNotice is what an incoming call notification shows.
type callNotice struct {
	ID, Title, Body string
	CallID, ChatJID string
	Join            bool   // a voice chat: one joins it
	Ends            string // it waits beside the current call: the label of the button that answers it
	Quiet           bool   // nothing rings

	Missed   bool   // it is over (call_missed.go)
	CallBack string // the action that calls ChatJID back, "" for none
}

// answer is the label of the button that takes the call.
func (n callNotice) answer() string {
	switch {
	case n.Join:
		return i18n.T("Join")
	case n.Ends != "":
		return n.Ends
	}
	return i18n.T("Answer")
}

// Seams: tests record notifications instead of talking to D-Bus.
var (
	callSendNotification = func(app *gtk.Application, n callNotice) {
		title, body := notifyPrefText(n.Title, n.Body, notifyPrefMarkup()) // the caller's name is theirs
		gn := gio.NewNotification(title)
		gn.SetBody(body)
		if n.Missed {
			gn.SetCategory(callMissedCat)
		} else if !n.Quiet {
			gn.SetCategory(callNotifyCat)
			gn.SetPriority(gio.NotificationPriorityHigh)
		}
		gn.SetDefaultActionAndTarget("app."+actionOpenChat, glib.NewVariantString(n.ChatJID))
		switch {
		case n.CallID == "": // it cannot be answered here
		case n.Quiet:
			gn.AddButtonWithTarget(n.answer(), "app."+actionCallJoin, glib.NewVariantString(n.CallID))
		default:
			gn.AddButtonWithTarget(n.answer(), "app."+actionCallAnswer, glib.NewVariantString(n.CallID))
			gn.AddButtonWithTarget(i18n.T("Decline"), "app."+actionCallReject, glib.NewVariantString(n.CallID))
		}
		if n.CallBack != "" {
			gn.AddButtonWithTarget(n.callBackLabel(), "app."+n.CallBack, glib.NewVariantString(n.ChatJID))
		}
		app.SendNotification(n.ID, gn)
	}
	callWithdraw = func(app *gtk.Application, id string) { app.WithdrawNotification(id) }
)

// callApp is h's GApplication (nil outside a full UI).
func callApp(h *Host) *gtk.Application {
	if h == nil || h.u == nil {
		return nil
	}
	return h.u.app
}

// callWindowActive reports whether the window is shown and focused (a
// seam: tests choose).
var callWindowActive = func(h *Host) bool {
	w := h.Window()
	return w != nil && w.Visible() && w.IsActive()
}

// callNotify shows the incoming call notification for c; ends is the label of
// its Answer button if it waits beside another call. Main thread.
func callNotify(h *Host, c model.Call, ends string) {
	app := callApp(h)
	if app == nil || soundsMuted(h) {
		return
	}
	chat := c.ChatJID
	if chat == "" {
		chat = c.PeerJID
	}
	title, body := callIncomingTitle(c), callDisplayName(c, callChatName(h, c))
	if c.Group != nil && c.Group.JID != "" {
		body = joinNonEmpty(" · ", body, c.Group.Caller)
	}
	if c.Video && callVideoService(h) != nil {
		body = joinNonEmpty(" · ", body, cameraAsks.text()) // its Answer button does
	}
	n := callNotice{
		ID:      callNotificationID(c.ID),
		Title:   title,
		Body:    body,
		CallID:  c.ID,
		ChatJID: chat,
		Join:    callVoiceChat(c),
		Ends:    ends,
	}
	callSend(h, app, n)
}

func callSend(h *Host, app *gtk.Application, n callNotice) {
	if h.u.toasts != nil {
		h.u.sendCallToast(n)
		return
	}
	if isAppLocked() {
		return
	}
	callSendNotification(app, n)
}

func callTakeBack(h *Host, app *gtk.Application, id string) {
	if h.u.toasts != nil {
		h.u.toasts.Withdraw(id)
		return
	}
	callWithdraw(app, id)
}

// updateNotification shows the notification when c, or a call that waits beside
// it, rings and deserves one, and withdraws a shown one once its call stops
// ringing.
func (ctl *callCtl) updateNotification(c model.Call) {
	ends := ""
	if s, ok := callSecond(c); ok && !callRinging(c) {
		c, ends = s, callTakesOver(c)
	}
	want := !ctl.down && c.ID != "" && !ctl.quiet(c.ID) && !soundsMuted(ctl.h) &&
		callShouldNotify(c, ctl.h.Prefs(), callWindowActive(ctl.h))
	if ctl.notified != "" && (ctl.notified != c.ID || !want) {
		ctl.withdrawNotification() // stopped ringing, answered, prefs off, window in front
	}
	if (ctl.notified == "" || ctl.notifiedEnds != ends) && want && callApp(ctl.h) != nil {
		callNotify(ctl.h, c, ends) // replaces the one with the other label
		ctl.notified, ctl.notifiedEnds = c.ID, ends
	}
}

// withdrawNotification removes the shown notification, if any.
func (ctl *callCtl) withdrawNotification() {
	if ctl.notified == "" {
		return
	}
	if app := callApp(ctl.h); app != nil {
		callTakeBack(ctl.h, app, callNotificationID(ctl.notified))
	}
	ctl.notified = ""
}

// installCallActions adds app.call-answer and app.call-reject. Main
// thread.
func installCallActions(h *Host) {
	app := callApp(h)
	if app == nil {
		return
	}
	ctl := callCtlOf(h)
	ctl.installCallJoin(app)
	for _, a := range []struct {
		name string
		b    callButton
	}{{actionCallAnswer, callAnswer}, {actionCallReject, callReject}} {
		act := gio.NewSimpleAction(a.name, glib.NewVariantType("s"))
		b := a.b
		act.ConnectActivate(func(p *glib.Variant) {
			if p != nil {
				ctl.fromNotification(b, p.String())
			}
		})
		app.AddAction(act)
	}
}

// fromNotification runs a notification button for call id: nothing when
// that call no longer rings (the notification is withdrawn). Answering
// brings the window up so the call can be hung up.
func (ctl *callCtl) fromNotification(b callButton, id string) {
	s, waits := callSecond(ctl.call)
	if waits = waits && s.ID == id; waits {
		b = map[callButton]callButton{callAnswer: callAnswerSecond, callReject: callRejectSecond}[b]
	}
	if id == "" || !waits && (ctl.call.ID != id || !callRinging(ctl.call)) {
		if ctl.notified == id {
			ctl.withdrawNotification()
		}
		return
	}
	ctl.withdrawNotification()
	ctl.act(b) // first: presenting the window must not notify again
	if b == callAnswer || b == callAnswerSecond {
		if ctl.h.Window() != nil {
			ctl.h.u.windowCommand(model.WindowShow)
		}
	}
}
