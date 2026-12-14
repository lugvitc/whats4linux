package view

import (
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

// CanForward: a delivered or received message that is not revoked, a
// notice or view-once, of a kind that can be forwarded (text, image,
// video, audio, document, sticker; polls, contacts, locations and
// unsupported messages cannot be forwarded here).
func CanForward(m model.Message) bool {
	if !actionable(m) || m.ViewOnce {
		return false
	}
	switch m.Kind {
	case model.KindText:
		return strings.TrimSpace(m.Text) != ""
	case model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker:
		return true
	}
	return false
}

// ForwardedLabel is the label above a forwarded message's content: ""
// (not forwarded), "Forwarded", or "Forwarded many times" from
// model.ForwardedManyScore on.
func ForwardedLabel(m model.Message) string {
	switch {
	case isDeleted(m):
		return ""
	case m.ForwardingScore >= model.ForwardedManyScore:
		return "Forwarded many times"
	case m.Forwarded || m.ForwardingScore > 0:
		return "Forwarded"
	}
	return ""
}

// ForwardLimit is how many chats a forward of m may go to at once: one
// for a message forwarded many times, else model.MaxForwardChats.
func ForwardLimit(m model.Message) int {
	if m.ForwardingScore >= model.ForwardedManyScore {
		return 1
	}
	return model.MaxForwardChats
}
