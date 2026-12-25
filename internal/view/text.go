package view

import (
	"github.com/lugvitc/whats4linux/internal/model"
)

// Placeholder is the stand-in text for non-text message kinds ("" for text).
func Placeholder(kind model.MessageKind, fileName string) string {
	switch kind {
	case model.KindImage:
		return "📷 Photo"
	case model.KindVideo:
		return "🎥 Video"
	case model.KindAudio:
		return "🎵 Audio"
	case model.KindDocument:
		if fileName != "" {
			return "📄 " + fileName
		}
		return "📄 Document"
	case model.KindSticker:
		return "Sticker"
	case model.KindPoll:
		return "📊 Poll"
	case model.KindEvent:
		return "📅 Event"
	case model.KindLocation:
		return "📍 Location"
	case model.KindContact:
		return "👤 Contact"
	case model.KindDeleted:
		return "🚫 This message was deleted"
	case model.KindUnsupported:
		return "Unsupported message"
	case model.KindPinNotice:
		return "pinned a message"
	case model.KindGroupNotice, model.KindCall:
		return ""
	}
	return ""
}

// PreviewText is the single-line chat-list preview for a chat's last message.
func PreviewText(c model.Chat) string {
	text, _ := PreviewRich(c)
	return text
}

// BubbleText is the text shown inside a message bubble.
func BubbleText(m model.Message) string {
	if m = asDisplayed(m); m.Kind == model.KindText || m.Kind == model.KindCall || m.Kind == model.KindGroupNotice {
		return m.Text
	}
	ph := Placeholder(m.Kind, m.FileName)
	if m.Text != "" {
		return ph + "\n" + m.Text
	}
	return ph
}

// asDisplayed returns m as it renders: a revoked message (Deleted, or
// KindDeleted) is KindDeleted with no text, file name or entities, so the
// two flags are one representation for the UI.
func asDisplayed(m model.Message) model.Message {
	if m.Deleted || m.Kind == model.KindDeleted {
		m.Kind, m.Deleted, m.Text, m.FileName, m.Entities = model.KindDeleted, true, "", "", nil
	}
	return m
}
