package gtkui

// The chat header's phone button (React ChatHeader.tsx call icon): it
// places a voice call to a direct chat.

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callPlaceTimeout bounds PlaceCall (offer sent, not the call itself).
const callPlaceTimeout = 30 * time.Second

// callCtx is the UI's lifetime context (Background without one).
func callCtx(h *Host) context.Context {
	if c := h.Context(); c != nil && c.Ctx != nil {
		return c.Ctx
	}
	return context.Background()
}

// placeCall calls chat's peer with voice. It refuses while a call is in
// progress (or being placed); PlaceCall runs off the main thread and a
// failure is toasted. The call's progress then arrives as EventCall. Main
// thread.
func placeCall(h *Host, chat model.Chat) {
	placeCallKind(h, chat, false)
}

// placeVideoCall calls chat's peer with video. Same rules as placeCall.
func placeVideoCall(h *Host, chat model.Chat) {
	placeCallKind(h, chat, true)
}

func placeCallKind(h *Host, chat model.Chat, video bool) {
	cs := callService(h)
	vs := callVideoService(h)
	if cs == nil || chat.ID == "" || video && vs == nil {
		h.Toast(i18n.T("Calls aren't available"))
		return
	}
	if self := h.SelfJID(); self != "" && callSameUser(self, chat.ID) {
		h.Toast(i18n.T("You can't call yourself"))
		return
	}
	ctl := callCtlOf(h)
	if ctl.placing || callInProgress(ctl.call) {
		h.Toast(i18n.T("A call is already in progress"))
		return
	}
	ctl.placing = true
	gen := ctl.gen
	place := cs.PlaceCall
	if video {
		place = vs.PlaceVideoCall
	}
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(h), callPlaceTimeout)
		err := place(ctx, chat.ID)
		cancel()
		hostPost(h)(func() {
			if gen != ctl.gen {
				return
			}
			ctl.placing = false
			if err == nil {
				return
			}
			log.Printf("call: place: %v", err)
			h.Toast(callPlaceError(err))
		})
	}()
}

// callPlaceError is the toast after PlaceCall failed.
func callPlaceError(err error) string {
	switch {
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T("Calls aren't available")
	case isOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.T("Couldn't start the call")
}
