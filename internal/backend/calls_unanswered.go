package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

// endedElsewhere is the second line of the chat's row about a call that another
// device of ours dealt with, worded as from the phone's call log
// (callLogNotice). It is "" for any other reason.
func endedElsewhere(reason string, voiceChat bool) string {
	switch {
	case reason == voip.EndAcceptedElsewhere && voiceChat:
		return "Joined on another device"
	case reason == voip.EndAcceptedElsewhere:
		return "Answered on another device"
	case reason == voip.EndRejectedElsewhere:
		return "Declined"
	case reason == voip.EndElsewhere:
		return "On another device"
	}
	return ""
}

// takeRow is the chat's row about a call that ends, as it was during the call.
// The last call can end twice: it was written down as missed, and then we hear
// that another device of ours dealt with it.
func (h *callHistory) takeRow(id string) (model.Message, bool) {
	if v, ok := h.active.LoadAndDelete(id); ok {
		m := v.(model.Message)
		h.last.Store(&m)
		return m, true
	}
	if m := h.last.Load(); m != nil && m.ID == "call-log:"+id {
		return *m, true
	}
	return model.Message{}, false
}
