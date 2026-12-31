package gtkui

// Missed calls: when a call that rang here was not taken by anybody, a desktop
// notification says so, one per chat with the number of calls. It stays until
// the chat is opened, the calls tab is looked at or we are in a call with that
// chat, and offers to call back whoever called alone.

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
)

const (
	actionCallBack      = string(notify.CallBack)      // app.call-back(s chatID)
	actionCallBackVideo = string(notify.CallBackVideo) // app.call-back-video(s chatID)
	callMissedPrefix    = "call-missed:"
	callMissedCat       = "call.unanswered" // freedesktop notification category
)

// callMissedNote is the shown notification about the missed calls of a chat.
type callMissedNote struct {
	calls  int
	caller string // who called in the group, "" when there were several
}

func registerMissedCalls() {
	registerEventHandler(model.EventCall, "call-missed", func(h *Host, ev model.Event) {
		if ctl := callCtls[h]; ctl != nil && ev.Call != nil {
			ctl.followMissed(*ev.Call)
		}
	})
}

// callChatOf is the chat that c belongs to.
func callChatOf(c model.Call) string {
	if c.ChatJID != "" {
		return c.ChatJID
	}
	return c.PeerJID
}

// followMissed notifies of c if it was missed, and forgets the missed calls of
// a chat that we are in a call with.
func (ctl *callCtl) followMissed(c model.Call) {
	switch {
	case c.State == model.CallStateEnded && c.EndReason == model.CallEndMissed:
		if ctl.missedID != c.ID { // its end is told more than once
			ctl.missedID = c.ID
			ctl.noteMissed(c)
		}
	case callRinging(c):
		ctl.missedID = "" // a voice chat can ring again under the same ID
	case callInProgress(c):
		ctl.dropMissed(callChatOf(c))
	}
}

func (ctl *callCtl) noteMissed(c model.Call) {
	app, chat := callApp(ctl.h), callChatOf(c)
	if ctl.down || app == nil || chat == "" || soundsMuted(ctl.h) || !ctl.h.Prefs().CallNotifications || ctl.missedSeen(chat) {
		return
	}
	n := callNotice{ID: callMissedPrefix + chat, ChatJID: chat, Missed: true}
	now := callMissedNote{calls: 1}
	if c.Group != nil && c.Group.JID != "" {
		now.caller = c.Group.Caller
	} else if c.Group == nil && callService(ctl.h) != nil {
		n.CallBack = actionCallBack
		if c.Video && callVideoService(ctl.h) != nil {
			n.CallBack = actionCallBackVideo
		}
	}
	if was, ok := ctl.missed[chat]; ok {
		now.calls += was.calls
		if was.caller != now.caller {
			now.caller = ""
		}
	}
	if ctl.missed == nil {
		ctl.missed = map[string]callMissedNote{}
	}
	ctl.missed[chat] = now
	n.Title = callMissedTitle(c, now.calls)
	n.Body = joinNonEmpty(" · ", callDisplayName(c, callChatName(ctl.h, c)), now.caller)
	callSend(ctl.h, app, n)
}

// callMissedTitle says what was missed: the last of so many calls is c.
func callMissedTitle(c model.Call, calls int) string {
	group, video := c.Group != nil, c.Video
	switch {
	case calls > 1:
		return fmt.Sprintf(i18n.N("%d missed call", "%d missed calls", calls), calls)
	case callVoiceChat(c):
		return i18n.T("Missed voice chat invitation")
	case group && video:
		return i18n.T("Missed group video call")
	case group:
		return i18n.T("Missed group call")
	case video:
		return i18n.T("Missed video call")
	}
	return i18n.T("Missed voice call")
}

// callBackLabel is the button that calls back.
func (n callNotice) callBackLabel() string {
	if n.CallBack == actionCallBackVideo {
		return i18n.T("Call back with video") // turns the camera on
	}
	return i18n.T("Call back")
}

// missedSeen reports whether the user looks at the missed calls of chat: in it,
// or in the calls tab.
func (ctl *callCtl) missedSeen(chat string) bool {
	if !callWindowActive(ctl.h) {
		return false
	}
	open, ok := ctl.h.OpenChat()
	return visibleCalls(ctl.h) != nil || ok && open.ID == chat && !ctl.h.chatCovered()
}

// dropMissed takes the notification about the missed calls of chat back, if
// any.
func (ctl *callCtl) dropMissed(chat string) {
	if _, ok := ctl.missed[chat]; !ok {
		return
	}
	delete(ctl.missed, chat)
	if app := callApp(ctl.h); app != nil {
		callTakeBack(ctl.h, app, callMissedPrefix+chat)
	}
}

// dropMissedIf is dropMissed for the chats that gone holds of.
func (ctl *callCtl) dropMissedIf(gone func(chat string) bool) {
	for chat := range ctl.missed {
		if gone(chat) {
			ctl.dropMissed(chat)
		}
	}
}

// reconsiderMissed takes back what the user sees now, or wants no more
// notifications of.
func (ctl *callCtl) reconsiderMissed() {
	off := !ctl.h.Prefs().CallNotifications
	ctl.dropMissedIf(func(chat string) bool { return off || ctl.missedSeen(chat) })
}

func (ctl *callCtl) resetMissed() {
	ctl.dropMissedIf(func(string) bool { return true })
	ctl.missedID = ""
}

// callsSeen: the user opened chat, or with "" the calls tab.
func callsSeen(h *Host, chat string) {
	if ctl := callCtls[h]; ctl != nil {
		ctl.dropMissedIf(func(c string) bool { return chat == "" || c == chat })
	}
}

// installMissedActions adds app.call-back and app.call-back-video. Main thread.
func installMissedActions(h *Host) {
	app := callApp(h)
	if app == nil {
		return
	}
	ctl := callCtlOf(h)
	for _, name := range []string{actionCallBack, actionCallBackVideo} {
		act := gio.NewSimpleAction(name, glib.NewVariantType("s"))
		act.ConnectActivate(func(p *glib.Variant) {
			if p != nil {
				ctl.callBack(p.String(), name == actionCallBackVideo)
			}
		})
		app.AddAction(act)
	}
}

// callBack calls chat from its notification. One that was taken back, or of
// another account, only opens the chat.
func (ctl *callCtl) callBack(chat string, video bool) {
	if ctl.down {
		return
	}
	_, current := ctl.missed[chat]
	ctl.h.u.openChatFromNotification(chat)
	if current {
		placeCallKind(ctl.h, model.Chat{ID: chat, Kind: model.ChatDirect}, video)
	}
}
