package gtkui

// A group call that rings on the user's phone but was only announced to this
// device, so that it cannot be answered here: a desktop notification, or a
// toast in a window the user looks at.

import "github.com/lugvitc/whats4linux/internal/model"

// notice shows n, or takes its notification back when that call is over. Main
// thread.
func (ctl *callCtl) notice(n model.CallNotice) {
	if n.Over {
		if n.CallID == ctl.noticed {
			ctl.dropNotice()
		}
		return
	}
	if ctl.down || n.CallID == "" || n.CallID == ctl.noticed || n.CallID == ctl.call.ID || soundsMuted(ctl.h) {
		return
	}
	title, body := callNoticeText(n)
	if callWindowActive(ctl.h) {
		ctl.h.Toast(title + " · " + body)
		return
	}
	app := callApp(ctl.h)
	if app == nil || !ctl.h.Prefs().CallNotifications {
		return
	}
	ctl.dropNotice()
	ctl.noticed = n.CallID
	ctl.noticeEnd = callAfter(callRingMax, ctl.dropNotice) // no phone rings longer
	callSend(ctl.h, app, callNotice{ID: callNotificationID(n.CallID), Title: title, Body: body, ChatJID: n.ChatJID})
}

// dropNotice takes the notification back, if any.
func (ctl *callCtl) dropNotice() {
	if ctl.noticed == "" {
		return
	}
	if app := callApp(ctl.h); app != nil {
		callTakeBack(ctl.h, app, callNotificationID(ctl.noticed))
	}
	ctl.noticeEnd()
	ctl.noticed, ctl.noticeEnd = "", nil
}
