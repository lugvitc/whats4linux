package gtkui

// Joining the voice chats that others started, or that we left: with the button
// on their announcement, from the bar in the group's chat (call_voice_bar.go), or
// with the group's voice chat button, which starts no second one.

import (
	"context"
	"errors"
	"log"
	"slices"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const actionCallJoin = "call-join" // app.call-join(s callID)

// callVoiceJoin is callCtl's part of this. Main thread only.
type callVoiceJoin struct {
	open   map[string]model.CallNotice // the running voice chats that we may join, by group
	limits map[string]func()           // what ends those that we left after a while
	asking string                      // the one we ask to be let into
	toast  string                      // the one whose announcement is on screen
	bars   []*voiceChatBar
}

// callVoiceJoinService is the backend's optional way into others' voice chats.
func callVoiceJoinService(h *Host) model.VoiceChatJoinService {
	js, _ := h.Backend().(model.VoiceChatJoinService)
	return js
}

// noteVoiceChat remembers the voice chat that n is about while it runs.
func (ctl *callCtl) noteVoiceChat(n model.CallNotice) {
	if n.Over {
		ctl.forgetVoiceChat(n.CallID)
		return
	}
	if ctl.down || !n.VoiceChat || !n.Group || n.CallID == "" || callVoiceJoinService(ctl.h) == nil {
		return
	}
	if known, ok := ctl.voice.open[n.ChatJID]; ok && !n.Left && known.At.After(n.At) {
		return // late news of an earlier one
	}
	if ctl.voice.open == nil {
		ctl.voice.open, ctl.voice.limits = map[string]model.CallNotice{}, map[string]func(){}
	}
	ctl.unlimitVoiceChat(n.ChatJID)
	ctl.voice.open[n.ChatJID] = n
	if n.Left {
		// We may never hear that it is over. Joining it tells, but the bar must
		// not stand there for good.
		ctl.voice.limits[n.ChatJID] = callAfter(callVoiceChatMax, func() { ctl.forgetVoiceChat(n.CallID) })
	}
	ctl.renderVoice()
}

// unlimitVoiceChat stops the time for the voice chat of a group.
func (ctl *callCtl) unlimitVoiceChat(group string) {
	if stop := ctl.voice.limits[group]; stop != nil {
		stop()
		delete(ctl.voice.limits, group)
	}
}

// forgetVoiceChat: nobody can join the voice chat id any more.
func (ctl *callCtl) forgetVoiceChat(id string) {
	group := ctl.voiceChatGroup(id)
	ctl.unlimitVoiceChat(group)
	delete(ctl.voice.open, group)
	ctl.renderVoice()
}

// forgetVoiceChats is forgetVoiceChat for all of them (logout).
func (ctl *callCtl) forgetVoiceChats() {
	for group := range ctl.voice.limits {
		ctl.unlimitVoiceChat(group)
	}
	ctl.voice.open, ctl.voice.asking = nil, ""
}

// voiceChatGroup is the group of the running voice chat id, "" without one.
func (ctl *callCtl) voiceChatGroup(id string) string {
	for group, n := range ctl.voice.open {
		if n.CallID == id {
			return group
		}
	}
	return ""
}

// inVoiceChat reports whether we are in the voice chat id, or it rings here:
// the call card has the buttons then.
func (ctl *callCtl) inVoiceChat(id string) bool {
	return ctl.call.ID == id && callInProgress(ctl.call)
}

// renderVoice brings the bars and the announcement up to date.
func (ctl *callCtl) renderVoice() {
	for _, b := range ctl.voice.bars {
		b.render()
	}
	if id := ctl.voice.toast; id != "" && (ctl.inVoiceChat(id) || ctl.voiceChatGroup(id) == "") {
		ctl.voice.toast = ""
		ctl.h.u.toastBtn.hide()
	}
}

// joinNotice shows the announcement of the voice chat id in the window, with a
// button to join it unless the bar offers that already.
func (ctl *callCtl) joinNotice(text, id string) {
	if slices.ContainsFunc(ctl.voice.bars, func(b *voiceChatBar) bool { return b.root.Mapped() && ctl.voice.open[b.chat].CallID == id }) {
		ctl.h.Toast(text)
		return
	}
	if ctl.h.toastAction(text, i18n.T("Join"), func() { ctl.joinVoiceChat(id) }) {
		ctl.voice.toast = id
	}
}

// joinVoiceChat joins the announced voice chat id. If it rings here, that is
// answered. Main thread.
func (ctl *callCtl) joinVoiceChat(id string) {
	h, js, group := ctl.h, callVoiceJoinService(ctl.h), ctl.voiceChatGroup(id)
	switch {
	case ctl.down:
		return
	case ctl.call.ID == id && callRinging(ctl.call):
		ctl.act(callAnswer)
		return
	case js == nil:
		h.Toast(i18n.T("Calls aren't available"))
		return
	case group == "": // an old notification
		h.Toast(i18n.T("The voice chat is over"))
		return
	case ctl.placing || callInProgress(ctl.call):
		h.Toast(i18n.T("A call is already in progress"))
		return
	}
	ctl.dropNotice(id)
	ctl.placing, ctl.voice.asking = true, id
	gen := ctl.gen
	ctl.renderVoice()
	h.Toast(i18n.T("Joining the voice chat…")) // the card comes once WhatsApp lets us in
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(h), groupCallTimeout)
		err := js.JoinVoiceChat(ctx, group, id)
		cancel()
		hostPost(h)(func() {
			if gen != ctl.gen {
				return
			}
			ctl.placing, ctl.voice.asking = false, ""
			if err != nil {
				log.Printf("call: join voice chat: %v", err)
				h.Toast(voiceJoinError(err))
			}
			if errors.Is(err, model.ErrVoiceChatOver) {
				ctl.forgetVoiceChat(id)
			}
			ctl.renderVoice()
			ctl.updateRing() // it may ring here meanwhile
			ctl.updateNotification(ctl.call)
		})
	}()
}

func voiceJoinError(err error) string {
	switch {
	case errors.Is(err, model.ErrVoiceChatOver):
		return i18n.T("The voice chat is over")
	case errors.Is(err, model.ErrVoiceChatRefused):
		return voiceJoinRefused()
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("A call is already in progress")
	case isOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.T("Couldn't join the voice chat")
}

func voiceJoinRefused() string {
	return i18n.T("WhatsApp didn't let you in. Somebody in the voice chat has to invite you.")
}

// joinFromNotification is the Join button of a desktop notification. The window
// comes up, so that the call can be left.
func (ctl *callCtl) joinFromNotification(id string) {
	if ctl.h.Window() != nil {
		ctl.h.u.windowCommand(model.WindowShow)
	}
	ctl.joinVoiceChat(id)
}

// installCallJoin adds app.call-join. Main thread.
func (ctl *callCtl) installCallJoin(app *gtk.Application) {
	act := gio.NewSimpleAction(actionCallJoin, glib.NewVariantType("s"))
	act.ConnectActivate(func(p *glib.Variant) {
		if p != nil {
			ctl.joinFromNotification(p.String())
		}
	})
	app.AddAction(act)
}
