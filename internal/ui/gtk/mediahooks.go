package gtkui

import "github.com/lugvitc/whats4linux/internal/model"

// Hooks that let later media tasks plug into the image and sticker parts
// without editing them: the lightbox registers the viewer, the save task
// the "save to Downloads" action. Both are set from init(); a second call
// panics. Main thread only.

var (
	mediaViewer func(h *Host, chat model.Chat, msg model.Message)
	mediaSaver  func(h *Host, chat model.Chat, msg model.Message)
)

// setMediaViewer sets the full-window media viewer (lightbox).
func setMediaViewer(f func(h *Host, chat model.Chat, msg model.Message)) {
	setMediaHook(&mediaViewer, f, "viewer")
}

// setMediaSaver sets the "save to Downloads" action.
func setMediaSaver(f func(h *Host, chat model.Chat, msg model.Message)) {
	setMediaHook(&mediaSaver, f, "saver")
}

func setMediaHook(slot *func(*Host, model.Chat, model.Message), f func(*Host, model.Chat, model.Message), what string) {
	if f == nil {
		panic("gtkui: nil media " + what)
	}
	if *slot != nil {
		panic("gtkui: media " + what + " set twice")
	}
	*slot = f
}

// openMediaViewer opens msg in the viewer; false when none is set.
func openMediaViewer(h *Host, chat model.Chat, msg model.Message) bool {
	return runMediaHook(mediaViewer, "media viewer", h, chat, msg)
}

// saveMediaToDownloads saves msg's media; false when no saver is set.
func saveMediaToDownloads(h *Host, chat model.Chat, msg model.Message) bool {
	return runMediaHook(mediaSaver, "media saver", h, chat, msg)
}

func runMediaHook(f func(*Host, model.Chat, model.Message), what string, h *Host, chat model.Chat, msg model.Message) bool {
	if f == nil {
		return false
	}
	if uploadOf(h, msg.ID) != nil {
		return true // not a stored message yet
	}
	safeCall(what, func() { f(h, chat, msg) })
	return true
}
