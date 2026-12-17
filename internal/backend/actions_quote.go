package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Reply snippets (M3): a reply's ContextInfo carries a copy of the quoted
// message. Its kind and plain text are stored with the reply
// (messages.reply_to_kind / reply_to_text) so the quote still shows when
// the original is not stored locally (history gap, deleted for me).

func init() { registerSaveHook(saveReplyContext) }

// saveReplyContext is the "replyctx" save hook: for a reply without a
// snippet it copies kind and plain text of ContextInfo.QuotedMessage into
// m (the store persists it with the row). It runs for live, history and
// our own sends; content without a quote (or quoting another message than
// m.ReplyToID) leaves m alone. No I/O.
func saveReplyContext(_ *Backend, _ *session, m *model.Message, content *waE2E.Message, _ *events.Message, _ bool) {
	if m.ReplyToID == "" || m.HasReplySnippet() || m.Kind.IsNotice() {
		return
	}
	ci := anyContextInfo(content)
	if ci == nil || ci.GetStanzaID() != m.ReplyToID {
		return
	}
	if selection := ci.GetPartiallySelectedContent().GetText(); len(selection) <= maxTextBytes {
		m.ReplySelection = selection
	}
	if kind, text, ok := quotedSnippet(ci.GetQuotedMessage()); ok {
		m.ReplyToKind, m.ReplyToText = kind, text
		// Preserve a valid excerpt even when it occurs past the store's
		// fallback snippet limit and the original is missing.
		if (model.Quote{Kind: kind, Text: text}).WithSelection(m.ReplySelection).Partial {
			m.ReplyToText = m.ReplySelection
		}
	}
}

// anyContextInfo is the ContextInfo of msg's content (wrappers removed):
// every content type that carries one (text, media, polls, locations,
// contacts, invites, business messages …); nil when there is none. The
// common types are looked up directly, the rest through the protobuf
// descriptors (a "contextInfo" field of type ContextInfo).
func anyContextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	msg = unwrapMessage(msg)
	if msg == nil {
		return nil
	}
	switch {
	case msg.GetExtendedTextMessage() != nil:
		return msg.GetExtendedTextMessage().GetContextInfo()
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage().GetContextInfo()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage().GetContextInfo()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage().GetContextInfo()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage().GetContextInfo()
	case msg.GetStickerMessage() != nil:
		return msg.GetStickerMessage().GetContextInfo()
	}
	var out *waE2E.ContextInfo
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
			return true
		}
		sub := v.Message()
		cf := sub.Descriptor().Fields().ByName("contextInfo")
		if cf == nil || cf.Kind() != protoreflect.MessageKind || cf.IsList() || !sub.Has(cf) {
			return true
		}
		if ci, ok := sub.Get(cf).Message().Interface().(*waE2E.ContextInfo); ok {
			out = ci
			return false
		}
		return true
	})
	return out
}

// quotedSnippet is the kind and plain text (markup parsed, entities
// dropped) of a quoted message q, as the store keeps them for a reply:
// text or caption, the poll question, a location or contact summary, or
// the file name of a document without a caption. ok is false for nil q,
// content without anything to show (protocol messages, reactions) and
// unknown types. Pure.
func quotedSnippet(q *waE2E.Message) (kind model.MessageKind, text string, ok bool) {
	q = unwrapMessage(q)
	if q == nil {
		return 0, "", false
	}
	c := convertContent(types.MessageInfo{}, q, nil)
	if c.op != opSave || c.msg.Kind == model.KindUnsupported {
		return 0, "", false
	}
	text = c.msg.Text
	if text == "" && c.msg.Kind == model.KindDocument {
		text = c.msg.FileName
	}
	if c.msg.Kind == model.KindText && text == "" {
		return 0, "", false
	}
	return c.msg.Kind, text, true
}
