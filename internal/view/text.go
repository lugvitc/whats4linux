package view

import (
	"strings"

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
	case model.KindLocation:
		return "📍 Location"
	case model.KindContact:
		return "👤 Contact"
	case model.KindDeleted:
		return "🚫 This message was deleted"
	case model.KindUnsupported:
		return "Unsupported message"
	}
	return ""
}

var newlines = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// PreviewText is the single-line chat-list preview for a chat's last message.
func PreviewText(c model.Chat) string {
	text := c.LastMessage
	if ph := Placeholder(c.LastKind, ""); ph != "" {
		text = ph
		if c.LastMessage != "" {
			text += ": " + c.LastMessage
		}
	}
	text = newlines.Replace(text)
	if c.Kind == model.ChatGroup && !c.LastFromMe && c.LastSender != "" {
		text = c.LastSender + ": " + text
	}
	return text
}

// BubbleText is the text shown inside a message bubble.
func BubbleText(m model.Message) string {
	if m.Kind == model.KindText {
		return m.Text
	}
	ph := Placeholder(m.Kind, m.FileName)
	if m.Text != "" {
		return ph + "\n" + m.Text
	}
	return ph
}
