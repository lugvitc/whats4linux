package gtkui

import "github.com/lugvitc/whats4linux/internal/i18n"

// "Go to message" (WhatsApp's media viewer): close the viewer and scroll
// the chat to the shown item. The chat info gallery opens the viewer, so
// this is how it still reaches the message.

// iconLightboxGoto is Material "chat" (a speech bubble with lines).
var iconLightboxGoto = iconDef{24, "M20 2H4c-1.1 0-1.99.9-1.99 2L2 22l4-4h14c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2zM6 9h12v2H6V9zm8 5H6v-2h8v2zm4-6H6V6h12v2z"}

// goToMessage closes the lightbox and jumps to the shown message.
func (lb *lightbox) goToMessage() {
	if lb.closed || lb.msg.ID == "" {
		return
	}
	h, chatID, id := lb.h, lb.chat.ID, lb.msg.ID
	lb.close()
	jumpToMediaMessage(h, chatID, id)
}

// jumpToMediaMessage scrolls the chat to message id; a side panel that
// covers the chat (a narrow window) is closed first so the message shows.
// A toast says when it cannot be found.
func jumpToMediaMessage(h *Host, chatID, id string) {
	if h == nil {
		return
	}
	if h.u != nil && h.u.panel.overlaid() {
		h.CloseSidePanel("")
	}
	h.JumpToMessage(chatID, id, func(found bool) {
		if !found {
			h.Toast(i18n.T("Couldn't find this message in the chat"))
		}
	})
}
