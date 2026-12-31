package gtkui

// A group call that rings on the user's phone but was only announced to this
// device, so that it cannot be answered here, or a voice chat that somebody
// started: a desktop notification, or a toast in a window the user looks at.

import "github.com/lugvitc/whats4linux/internal/model"

// notice shows n, or takes its notification back when that call is over. Main
// thread.
func (ctl *callCtl) notice(n model.CallNotice) {
	ctl.noteVoiceChat(n)
	if n.Over {
		ctl.dropNotice(n.CallID)
		return
	}
	if ctl.down || n.Late || n.Left || n.CallID == "" || ctl.notices[n.CallID] != nil || n.CallID == ctl.call.ID || soundsMuted(ctl.h) {
		return
	}
	if n.VoiceChat && callChatMuted(ctl.h, n.ChatJID) {
		return
	}
	join := ctl.voiceChatGroup(n.CallID) != ""
	title, body := callNoticeText(n, join)
	if callWindowActive(ctl.h) {
		if text := title + " · " + body; join {
			ctl.joinNotice(text, n.CallID)
		} else {
			ctl.h.Toast(text)
		}
		return
	}
	app := callApp(ctl.h)
	if app == nil || !ctl.h.Prefs().CallNotifications {
		return
	}
	stays := callRingMax // no phone rings longer
	if n.VoiceChat {
		stays = callVoiceChatMax
	}
	if ctl.notices == nil {
		ctl.notices = map[string]func(){}
	}
	ctl.notices[n.CallID] = callAfter(stays, func() { ctl.dropNotice(n.CallID) })
	out := callNotice{ID: callNotificationID(n.CallID), Title: title, Body: body, ChatJID: n.ChatJID, Quiet: n.VoiceChat}
	if join {
		out.CallID, out.Join = n.CallID, true
	}
	callSend(ctl.h, app, out)
}

// callChatMuted reports whether the user muted chat jid.
func callChatMuted(h *Host, jid string) bool {
	if h.sidebar == nil {
		return false
	}
	chat, _ := h.sidebar.list.chat(jid)
	return chat.Muted
}

// dropNotice takes the notification about that call back, if any.
func (ctl *callCtl) dropNotice(id string) {
	cancel := ctl.notices[id]
	if cancel == nil {
		return
	}
	if app := callApp(ctl.h); app != nil {
		callTakeBack(ctl.h, app, callNotificationID(id))
	}
	cancel()
	delete(ctl.notices, id)
}

func (ctl *callCtl) dropNotices() {
	for id := range ctl.notices {
		ctl.dropNotice(id)
	}
}
