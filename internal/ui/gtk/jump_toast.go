package gtkui

import "github.com/lugvitc/whats4linux/internal/i18n"

// jumpOrToast jumps to message id of chatID (Host.JumpToMessage) and
// toasts "Message not available" when it cannot be found — but not when
// the jump was superseded: a newer jump from any caller (quote, pin
// banner, pin notice …) or a chat switch ends it with false too. The
// decision waits for the main loop to be idle again, because a chat switch
// ends the jump before the new chat is open.
func jumpOrToast(h *Host, chatID, id string, animate ...bool) {
	if h == nil {
		return
	}
	if h.chat == nil { // no chat view to jump in
		h.Toast(i18n.T("Message not available"))
		return
	}
	seq := h.jumps + 1 // JumpToMessage counts this jump first
	h.jumpToMessage(chatID, id, func(found bool) {
		if found {
			return
		}
		hostPost(h)(func() {
			if h.jumps != seq {
				return // a newer jump superseded this one
			}
			if open, ok := h.OpenChat(); ok && open.ID == chatID {
				h.Toast(i18n.T("Message not available"))
			}
		})
	}, len(animate) > 0 && animate[0])
}
