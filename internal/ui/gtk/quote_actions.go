package gtkui

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Quoted replies (plan M3 Task 8; React QuotedMessage.tsx, ChatInput.tsx
// reply preview, ChatDetail.tsx handleQuotedClick): the "quote" bubble
// part, the "reply" composer accessory (reply bar), the "reply" message
// action (also on double-click beside a bubble), the "reply-cancel"
// Escape shortcut, the handlers that drop a reply whose message went away
// and the "m3-reply" / "m3-jump" screenshot actions.
//
// Quotes reach the UI on Message.Quote. The backend's quote enricher may
// share one *model.Quote between every reply to the same original: the
// UI only ever reads it (and copies the value it keeps).

// Fixture IDs of the --fake m3 scenario the screenshot actions use
// (fake.M3DirectID, fake.M3MsgQuoteTarget, fake.M3MsgReply; the UI does
// not import the fake).
const (
	quoteShotChatID = "919800030001@s.whatsapp.net"
	quoteShotTarget = "m3-quote-target"
	quoteShotReply  = "m3-reply"
)

// quoteSnippetMax bounds the quote snippet shown (bytes): a quote shows
// two lines, so a 64 KiB original is never laid out in full.
const quoteSnippetMax = 1024

// quoteShotWait bounds how long a screenshot action waits for its chat.
const quoteShotWait = 5 * time.Second

// Icons (Material "reply" and "close", as in the React icon set).
var (
	iconQuoteReply = iconDef{24, "M10 9V5l-7 7 7 7v-4.1c5 0 8.5 1.6 11 5.1-1-5-4-10-11-11z"}
	iconQuoteClose = iconDef{24, "M19 6.41 17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z"}
)

func init() { registerQuoteExtensions() }

// registerQuoteExtensions registers every quote extension (init; tests
// call it after isolateExtensions).
func registerQuoteExtensions() {
	registerBubblePart(BubblePartSpec{ID: "quote", Slot: SlotQuote, BubbleClass: "quoted", UsesNames: true, New: newQuotePart})
	registerComposerAccessory(ComposerAccessorySpec{ID: "reply", Slot: ComposerAbove, New: newReplyBar})
	registerMessageAction(MessageAction{
		ID: "reply", Label: "Reply", Icon: &iconQuoteReply, Order: 10, DoubleClick: true,
		Visible:  replyVisible,
		Activate: func(a MessageActionCtx) { startReplySelection(a.Host, a.Chat, a.Msg, a.Selection) },
	})
	registerShortcut(Shortcut{ID: "reply-cancel", Trigger: "Escape", Activate: escapeReply})
	registerEventHandler(model.EventMessageRemoved, "reply-cancel", dropRepliedMessage)
	registerEventHandler(model.EventMessageDeleted, "reply-cancel", dropRepliedMessage)
	registerScreenshotAction("m3-reply", quoteShotReplyBar)
	registerScreenshotAction("m3-jump", quoteShotJump)
}

// --- pure helpers ---

// quoteAccent is q's accent ("#RRGGBB"): the left border and the name
// line. Keep the accent in sync with the sender label in both themes.
func quoteAccent(q model.Quote, dark bool) string {
	if q.FromMe || strings.TrimSpace(q.SenderID) == "" {
		if dark {
			return "#71df9f"
		}
		return view.QuoteSelfColor
	}
	return view.SenderTextColor(q.SenderID, dark)
}

// replyLabel is the translated sender line of q: "You", the contact name,
// "+<digits>" / "~<digits>", or "Unknown".
func replyLabel(q model.Quote, name view.NameFunc) string {
	label, self := view.QuoteSender(q, name)
	if self {
		return i18n.T("You")
	}
	// "Unknown" is translated only when the quote names no sender at all,
	// never when it is someone's (resolved) name.
	if bare, _ := view.QuoteSender(q, nil); bare == "Unknown" {
		return i18n.T("Unknown")
	}
	return label
}

// quotePlaceholderT translates the fixed placeholder msgids of
// view.QuoteSnippet and view.SearchResultText; the composed
// "📄 <file name>" / "📊 <question>" stay as they are.
func quotePlaceholderT(s string) string {
	switch s {
	case "📷 Photo":
		return i18n.T("📷 Photo")
	case "🎥 Video":
		return i18n.T("🎥 Video")
	case "🎵 Audio":
		return i18n.T("🎵 Audio")
	case "📄 Document":
		return i18n.T("📄 Document")
	case "Sticker":
		return i18n.T("Sticker")
	case "📊 Poll":
		return i18n.T("📊 Poll")
	case "👤 Contact":
		return i18n.T("👤 Contact")
	case "📍 Location":
		return i18n.T("📍 Location")
	case "This message was deleted":
		return i18n.T("This message was deleted")
	case "Message":
		return i18n.T("Message")
	}
	return s
}

// quoteSnippetRich is the snippet of q with its text styles: the quoted
// text (entities applied, mentions shown by name) or the translated
// placeholder of its kind, at most quoteSnippetMax bytes (cut on a rune
// boundary, "…" appended).
func quoteSnippetRich(q model.Quote, name view.NameFunc) (string, []view.AttrSpan) {
	s := view.QuoteSnippet(q)
	var spans []view.AttrSpan
	if s == q.Text {
		s, spans = view.RichTextWithNames(q.Text, q.Entities, name)
	} else {
		s = quotePlaceholderT(s)
	}
	return clipRich(s, spans, quoteSnippetMax)
}

// Pango's line limit applies per paragraph. Use a line separator inside
// one paragraph so wrapping and explicit newlines share the two-line budget.
// Clip before measuring so hidden lines cannot widen the bubble. The spans
// belong to the rendered snippet, not to the original quote.
func quotePreview(text string, spans []view.AttrSpan) (string, []view.AttrSpan) {
	const breaks = "\r\n\u2028\u2029"
	first := strings.IndexAny(text, breaks)
	if first < 0 {
		return text, spans
	}
	_, size := utf8.DecodeRuneInString(text[first:])
	if strings.HasPrefix(text[first:], "\r\n") {
		size = 2
	}
	rest := first + size
	if next := strings.IndexAny(text[rest:], breaks); next >= 0 {
		text, spans = clipRich(text, spans, rest+next)
	}
	const lineBreak = "\u2028"
	// Pango attribute offsets are in UTF-8 bytes.
	for i := range spans {
		if spans[i].Start >= rest {
			spans[i].Start += len(lineBreak) - size
		}
		if spans[i].End >= rest {
			spans[i].End += len(lineBreak) - size
		}
	}
	return text[:first] + lineBreak + text[rest:], spans
}

// clipRich cuts text to at most max bytes on a rune boundary (appending
// "…" when cut) and clips spans to the kept text.
func clipRich(text string, spans []view.AttrSpan, max int) (string, []view.AttrSpan) {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
		spans = nil // offsets no longer match
	}
	if len(text) <= max {
		return text, spans
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	out := make([]view.AttrSpan, 0, len(spans))
	for _, sp := range spans {
		if sp.Start >= cut {
			continue
		}
		sp.End = min(sp.End, cut)
		out = append(out, sp)
	}
	return text[:cut] + "…", out
}

// --- reply ---

// replyVisible: replying is offered when the backend sends replies
// (model.MessageActions) and view.CanReply allows it: not while the
// chat is send-locked (an admins-only group, a group we left, a blocked
// contact), where reactions stay offered.
func replyVisible(a MessageActionCtx) bool {
	if _, ok := a.Host.Backend().(model.MessageActions); !ok {
		return false
	}
	return view.CanReply(a.Msg, a.Chat, sendLocked(a.Host, a.Chat.ID))
}

// replyBarOf is the reply bar of h's composer (nil without one).
func replyBarOf(h *Host) *replyBar {
	if h == nil || h.chat == nil || h.chat.input == nil {
		return nil
	}
	for _, a := range h.chat.input.acc.all {
		if rb, ok := a.(*replyBar); ok {
			return rb
		}
	}
	return nil
}

// startReply makes m the message the next send in chat replies to, shows
// it in the reply bar and focuses the composer. It is the only entry
// point that sets a reply; it reports whether it did (chat must be the
// open chat and m one of its messages, and the chat not send-locked).
// Main thread.
func startReply(h *Host, chat model.Chat, m model.Message) bool {
	return startReplySelection(h, chat, m, "")
}

func startReplySelection(h *Host, chat model.Chat, m model.Message, selection string) bool {
	rb := replyBarOf(h)
	if rb == nil || chat.ID == "" || m.ID == "" || (m.ChatID != "" && m.ChatID != chat.ID) {
		return false
	}
	if open, ok := h.OpenChat(); !ok || open.ID != chat.ID || sendLocked(h, chat.ID) {
		return false
	}
	q := view.QuoteOf(m).WithSelection(selection)
	if selection != "" && !q.Partial {
		return false
	}
	cancelEdit(h) // a reply is a new message: the edit (if any) ends
	rb.set(chat.ID, q)
	h.ComposerFocus()
	return true
}

// escapeReply (Escape, after open pages and panels) is cancelReply while
// the chat shows: under a page that covers it (Host.chatCovered) Escape
// is the page's.
func escapeReply(h *Host) bool { return !h.chatCovered() && cancelReply(h) }

// cancelReply drops an active reply and slides its bar away like the
// close button; false when there is none, so Escape goes on.
func cancelReply(h *Host) bool {
	rb := replyBarOf(h)
	if rb == nil || !rb.active() {
		return false
	}
	rb.dismiss()
	return true
}

// dropRepliedMessage clears the reply when its message was deleted for
// us or for everyone.
func dropRepliedMessage(h *Host, ev model.Event) {
	rb := replyBarOf(h)
	if rb != nil && rb.active() && ev.ChatID == rb.chatID && slices.Contains(ev.MessageIDs, rb.quote.MessageID) {
		rb.clear()
	}
}

// --- jump ---

// jumpToQuote scrolls to and highlights the quoted message of a reply in
// chatID (paging in older history, Host.JumpToMessage). A quote of a
// message we never stored (Missing) jumps only when that message is
// loaded now (it arrived later); otherwise, and when the jump fails, the
// toast "Message not available" shows — unless the user meanwhile left
// the chat or started another jump (jumpOrToast).
func jumpToQuote(h *Host, chatID string, q model.Quote) {
	if h == nil {
		return
	}
	notAvailable := func() { h.Toast(i18n.T("Message not available")) }
	if q.MessageID == "" || chatID == "" {
		notAvailable()
		return
	}
	if _, loaded := h.Message(chatID, q.MessageID); q.Missing && !loaded {
		notAvailable()
		return
	}
	jumpOrToast(h, chatID, q.MessageID, true)
}

// --- screenshots ---

// quoteShotReplyBar (--show m3-reply) opens the m3 direct chat and starts
// a reply to its quoted target; the timeline shows a reply and a reply to
// a message never stored.
func quoteShotReplyBar(h *Host, done func(error)) {
	quoteShotWhenLoaded(h, quoteShotTarget, done, func(chat model.Chat, m model.Message) error {
		if !startReply(h, chat, m) {
			return errors.New("the reply did not start")
		}
		return nil
	})
}

// quoteShotJump (--show m3-jump) jumps from the m3 reply to its original;
// done runs inside the highlight.
func quoteShotJump(h *Host, done func(error)) {
	quoteShotWhenLoaded(h, quoteShotReply, func(err error) {
		if err != nil {
			done(err)
		}
	}, func(chat model.Chat, m model.Message) error {
		if m.Quote == nil {
			return errors.New("the reply has no quote")
		}
		h.JumpToMessage(chat.ID, m.Quote.MessageID, func(found bool) {
			if !found {
				done(errors.New("the quoted message was not found"))
				return
			}
			done(nil)
		})
		return nil
	})
}

// quoteShotWhenLoaded opens the m3 direct chat, waits (bounded) until
// message id is loaded, then runs f; done gets f's error, or a timeout.
func quoteShotWhenLoaded(h *Host, id string, done func(error), f func(model.Chat, model.Message) error) {
	h.SelectChat(quoteShotChatID)
	deadline := time.Now().Add(quoteShotWait)
	try := func() bool {
		chat, ok := h.OpenChat()
		m, loaded := h.Message(quoteShotChatID, id)
		if ok && chat.ID == quoteShotChatID && loaded {
			done(f(chat, m))
			return true
		}
		if time.Now().After(deadline) {
			done(errors.New("the m3 chat did not load"))
			return true
		}
		return false
	}
	if try() {
		return
	}
	coreglib.TimeoutAdd(50, func() bool { return !try() })
}
