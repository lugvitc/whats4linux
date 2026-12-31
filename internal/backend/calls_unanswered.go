package backend

import (
	"slices"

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
	}
	return ""
}

// maxEnded is how many calls that ended can still be corrected. Several can ring
// at the same time, so it need not be the last one.
const maxEnded = 16

// takeRow is the chat's row about a call that ends, as it was during the call. A
// call can end twice: it was written down as missed, and then we hear that
// another device of ours dealt with it.
func (h *callHistory) takeRow(id string) (model.Message, bool) {
	h.endedMu.Lock()
	defer h.endedMu.Unlock()
	if v, ok := h.active.LoadAndDelete(id); ok {
		m := v.(model.Message)
		h.ended = append(h.ended, m)
		if n := len(h.ended) - maxEnded; n > 0 {
			h.ended = slices.Delete(h.ended, 0, n)
		}
		return m, true
	}
	for _, m := range slices.Backward(h.ended) {
		if m.ID == "call-log:"+id {
			return m, true
		}
	}
	return model.Message{}, false
}
