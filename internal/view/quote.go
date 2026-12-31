package view

import (
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

// QuoteSelfColor is the light theme accent for quotes of our own messages.
const QuoteSelfColor = "#006647"

// QuoteSnippet is the one-line description of a quoted message: its text
// (never truncated here), else a placeholder for its kind. Text-less quotes
// of unknown content read "Message". Msgids; the UI translates them.
func QuoteSnippet(q model.Quote) string {
	if q.Kind == model.KindDeleted {
		return "This message was deleted"
	}
	if strings.TrimSpace(q.Text) != "" {
		if q.Kind == model.KindPoll || q.Kind == model.KindEvent {
			return kindSnippet(q.Kind, "", q.Text)
		}
		return q.Text
	}
	return kindSnippet(q.Kind, q.FileName, "")
}

// kindSnippet is the placeholder of a text-less message of kind k; question
// is the poll question when known.
func kindSnippet(k model.MessageKind, fileName, question string) string {
	switch k {
	case model.KindImage:
		return "📷 Photo"
	case model.KindVideo:
		return "🎥 Video"
	case model.KindAudio:
		return "🎵 Audio"
	case model.KindDocument:
		if n := cleanLine(fileName); n != "" {
			return "📄 " + n
		}
		return "📄 Document"
	case model.KindSticker:
		return "Sticker"
	case model.KindPoll:
		if q := cleanLine(question); q != "" {
			return "📊 " + q
		}
		return "📊 Poll"
	case model.KindEvent:
		if q := cleanLine(question); q != "" {
			return "📅 " + q
		}
		return "📅 Event"
	case model.KindContact:
		return "👤 Contact"
	case model.KindLocation:
		return "📍 Location"
	case model.KindDeleted:
		return "This message was deleted"
	}
	return "Message"
}

// cleanLine makes s a single valid-UTF-8 line (newlines become spaces).
func cleanLine(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	return strings.TrimSpace(s)
}

// QuoteSelection maps a selection in the rendered label back to the original
// plain text. Expand endpoints inside a mention to its whole token so local
// contact names never become part of the transmitted excerpt.
func QuoteSelection(m model.Message, shown string, start, end int, name NameFunc) string {
	if start < 0 || end > len(shown) || start >= end || m.Deleted || m.Text == "" {
		return ""
	}
	selection := shown[start:end]
	if shown != m.Text && HasMention(m.Entities) {
		expanded, _, reps := expandMentions(m.Text, m.Entities, name)
		if expanded == shown {
			delta := 0
			for i, r := range reps {
				reps[i] = mentionRepl{a: r.a + delta, b: r.a + delta + r.n, n: r.b - r.a}
				delta += r.n - (r.b - r.a)
			}
			selection = m.Text[mapMentionOffset(reps, start, false):mapMentionOffset(reps, end, true)]
		}
	}
	if !QuoteOf(m).WithSelection(selection).Partial {
		return ""
	}
	return strings.Clone(selection)
}

// QuoteOf is the reply-bar quote of a loaded message.
func QuoteOf(m model.Message) model.Quote {
	m = asDisplayed(m)
	q := model.Quote{
		MessageID: m.ID,
		SenderID:  m.SenderID,
		FromMe:    m.FromMe,
		Kind:      m.Kind,
		Text:      m.Text,
		Entities:  m.Entities,
		FileName:  m.FileName,
	}
	if q.FileName == "" && m.Media != nil {
		q.FileName = m.Media.FileName
	}
	if m.Media != nil {
		q.ThumbPath = m.Media.ThumbPath
	}
	if m.Kind == model.KindPoll && m.Poll != nil && q.Text == "" {
		q.Text = m.Poll.Question
	}
	if m.Kind == model.KindEvent && m.Event != nil && q.Text == "" {
		q.Text = m.Event.Title
	}
	return q
}

// Sender resolves a single-line contact label for both headers and quotes.
// The caller supplies its own fallback when the contact is unknown.
func (name NameFunc) Sender(jid string) string {
	if name != nil && jid != "" {
		if n, ok := name(jid); ok {
			return cleanLine(n)
		}
	}
	return ""
}

// QuoteSender is the sender label of a quote: "You" for our own messages,
// else the resolved name, else "+<digits>" (phone) or "~<digits>" (LID).
// self reports FromMe so the UI can use QuoteSelfColor. An unknown sender
// reads "Unknown".
func QuoteSender(q model.Quote, name NameFunc) (label string, self bool) {
	if q.FromMe {
		return "You", true
	}
	if q.SenderID == "" {
		return "Unknown", false
	}
	if n := name.Sender(q.SenderID); n != "" {
		return n, false
	}
	user, server, _ := strings.Cut(q.SenderID, "@")
	user, _, _ = strings.Cut(user, ":")
	if user == "" {
		return "Unknown", false
	}
	if server == "lid" {
		return "~" + user, false
	}
	return "+" + user, false
}
