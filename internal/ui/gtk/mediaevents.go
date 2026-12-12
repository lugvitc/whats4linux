package gtkui

import "github.com/lugvitc/whats4linux/internal/model"

// Media download progress (EventMediaProgress) reaches the bubbles through
// Host.UpdateMessage: the message's Media pointer is replaced, so its row
// rebinds; a logout cancels the session's downloads.

func init() { registerMediaEvents() }

// registerMediaEvents registers the media event handlers (init; tests
// call it after isolateExtensions).
func registerMediaEvents() {
	registerEventHandler(model.EventMediaProgress, "media.progress", onMediaProgress)
	registerEventHandler(model.EventLoggedOut, "media.logout", onMediaLogout)
}

// onMediaProgress applies the new download state to the loaded message.
// Events without Media or a message ID are ignored.
func onMediaProgress(h *Host, ev model.Event) { applyMediaProgress(ev, h.UpdateMessage) }

// applyMediaProgress is onMediaProgress with the update function passed in.
func applyMediaProgress(ev model.Event, update func(chatID, id string, f func(model.Message) model.Message) bool) {
	if ev.Media == nil || len(ev.MessageIDs) == 0 || ev.MessageIDs[0] == "" || ev.ChatID == "" {
		return
	}
	md := ev.Media
	update(ev.ChatID, ev.MessageIDs[0], func(m model.Message) model.Message {
		m.Media = md
		return m
	})
}

// onMediaLogout cancels the downloads of the session that ended (its
// extension state is dropped right after the handlers run).
func onMediaLogout(h *Host, _ model.Event) {
	if d, ok := h.Ext("m4.media.downloads", nil).(*mediaDownloads); ok {
		d.CancelAll()
	}
}
