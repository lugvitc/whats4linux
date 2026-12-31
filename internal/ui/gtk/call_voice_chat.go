package gtkui

// Voice chats: the call of a group that nobody is rung for. One press on the
// button in the group's header starts one; the members are told and join when
// they like. (Ringing chosen members is call_group_dialog.go.)

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callVoiceChatMax is how long the notification about a voice chat stays:
// WhatsApp ends one that nobody joins after this time.
const callVoiceChatMax = time.Hour

// iconVoiceChat is a sound wave (Material graphic_eq).
var iconVoiceChat = iconDef{24, "M7 18h2V6H7v12zm4 4h2V2h-2v20zm-8-8h2v-4H3v4zm12 4h2V6h-2v12zm4-8v4h2v-4h-2z"}

// startVoiceChat starts the voice chat of the group chat, or joins the one that
// runs there, with the rules of placeCall. Main thread.
func startVoiceChat(h *Host, chat model.Chat) {
	gs := callGroupService(h)
	if gs == nil || !callGroupChat(chat) {
		h.Toast(i18n.T("Calls aren't available"))
		return
	}
	ctl := callCtlOf(h)
	if n, runs := ctl.voice.open[chat.ID]; runs {
		ctl.joinVoiceChat(n.CallID)
		return
	}
	if ctl.placing || callInProgress(ctl.call) {
		h.Toast(i18n.T("A call is already in progress"))
		return
	}
	ctl.placing = true
	gen := ctl.gen
	h.Toast(i18n.T("Starting the voice chat…")) // the card comes once WhatsApp has been asked
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(h), groupCallTimeout)
		err := gs.StartVoiceChat(ctx, chat.ID)
		cancel()
		hostPost(h)(func() {
			if gen != ctl.gen {
				return
			}
			ctl.placing = false
			if err == nil {
				return
			}
			log.Printf("call: voice chat: %v", err)
			if errors.Is(err, model.ErrTooFewReachable) {
				h.Toast(i18n.Tf("Fewer than %d members can be reached right now", model.MinGroupCall))
				return
			}
			h.Toast(callPlaceError(err))
		})
	}()
}

// sayEndReason tells the user once why call c did not come about.
func (ctl *callCtl) sayEndReason(c model.Call) {
	if c.EndReason == "" || c.ID == ctl.reasonFor {
		return
	}
	ctl.reasonFor = c.ID
	if s := callEndReason(c.EndReason); s != "" {
		ctl.h.Toast(s)
	}
}

func callEndReason(reason string) string {
	switch reason {
	case model.CallEndGroupTooLarge:
		return i18n.T("This group is too large to start a voice chat from here. Start it on your phone, or call some members with the camera button.")
	case model.CallEndRefused:
		return i18n.T("WhatsApp refused the call")
	case model.CallEndJoinRefused:
		return voiceJoinRefused()
	case model.CallEndNoReply:
		return i18n.T("WhatsApp didn't answer. Check your connection and try again.")
	case model.CallEndNotLetIn:
		return i18n.T("You weren't let into the call")
	case model.CallEndNoSpeaker:
		return i18n.T("Couldn't open a speaker for the call")
	case model.CallEndNoConnection:
		return i18n.T("Couldn't connect the call")
	}
	return ""
}
