package model

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Business message cards (WhatsApp Business buttons, templates, lists and
// interactive/native-flow messages): the actions a card offers, decoded and
// sanitized by the backend. Everything in a card comes from a remote
// sender: render it as plain text (never markup) and act on it only through
// the guards below.

// CardFormat is the protocol message a card came in; it selects the
// response message a reply sends. Values are stored: append only.
type CardFormat int

const (
	CardButtons     CardFormat = iota // ButtonsMessage -> ButtonsResponseMessage
	CardTemplate                      // hydrated (four-row) TemplateMessage -> TemplateButtonReplyMessage
	CardList                          // ListMessage -> ListResponseMessage (single select)
	CardInteractive                   // InteractiveMessage (also inside a template) -> InteractiveResponseMessage
)

// Valid reports whether f is a known format.
func (f CardFormat) Valid() bool { return f >= CardButtons && f <= CardInteractive }

// CardActionKind is what a card action does. Values are stored: append only.
type CardActionKind int

const (
	// ActionUnsupported cannot be used here ("use WhatsApp on your
	// phone"): unknown buttons and actions that failed validation. Only
	// Label (possibly "") is kept.
	ActionUnsupported CardActionKind = iota
	ActionReply                      // sends a response quoting the card (ID, Label)
	ActionURL                        // opens Value, an http(s) URL with a host (CardURL)
	ActionCall                       // a phone number in Value (CardPhone); the UI copies it
	ActionCopy                       // copies the code in Value to the clipboard
)

// Valid reports whether k is a known kind.
func (k CardActionKind) Valid() bool { return k >= ActionUnsupported && k <= ActionCopy }

// Native flow names of reply actions in CardInteractive cards
// (CardAction.Flow); they name the response's NativeFlowResponseMessage.
const (
	FlowQuickReply   = "quick_reply"
	FlowSingleSelect = "single_select"
)

// Card limits (bytes) enforced by SanitizeCard.
const (
	MaxCardActions = 32
	// MaxCardField bounds Title, Footer, labels, descriptions, section
	// titles and values; text fields are cut on a rune boundary, a longer
	// URL, phone number or code makes its action unsupported.
	MaxCardField = 1024
	// MaxCardActionID bounds reply IDs: a longer ID makes the action
	// unsupported (it is echoed verbatim, so it is never cut).
	MaxCardActionID = 256
	// maxReplyChat and maxReplyMessage bound the IDs of a reply request
	// (CheckBusinessReply), like the backend's other actions.
	maxReplyChat    = 1024
	maxReplyMessage = 256
)

// CardAction is one button or list row of a card.
type CardAction struct {
	Kind  CardActionKind
	Label string // button text or row title; "" only for ActionUnsupported
	// ID is the reply ID echoed in the response (ActionReply only).
	ID string
	// Value is the URL (ActionURL), phone number (ActionCall) or code
	// (ActionCopy); "" otherwise.
	Value       string
	Description string // list row description; "" = none
	Section     string // title of the list section the row is in; "" = none
	Index       uint32 // template button index (CardTemplate replies)
	// Flow is the native flow name of a CardInteractive reply
	// (FlowQuickReply, FlowSingleSelect); "" otherwise.
	Flow string
}

// Replyable reports whether a can be sent as a reply: a reply action with
// an ID and a label.
func (a CardAction) Replyable() bool {
	return a.Kind == ActionReply && a.ID != "" && a.Label != ""
}

// BusinessCard is the business part of a message (Message.Card): its
// actions and footer. The body is the message's Text (with entities);
// header media is the message's Media (Kind image, video or document).
type BusinessCard struct {
	Format CardFormat
	// Title is the card's header text. It is also the bold first line of
	// Message.Text (so search, copy, quotes and previews see it): the UI
	// must not render it again. Kept to rebuild the quoted card of a reply.
	Title   string
	Footer  string // muted line under the body; "" = none
	Actions []CardAction
}

// Equal reports whether c and o hold the same card (nil equals only nil).
func (c *BusinessCard) Equal(o *BusinessCard) bool {
	if c == nil || o == nil {
		return c == o
	}
	return c.Format == o.Format && c.Title == o.Title && c.Footer == o.Footer && slices.Equal(c.Actions, o.Actions)
}

// ReplyAction returns the action at index when it is a reply with ID
// actionID (what the UI showed), else an error wrapping ErrInvalid. The UI
// sends only (message, index, ID): the label and the response come from
// the stored card, so a confused or compromised UI cannot make us send
// arbitrary IDs or text.
func (c *BusinessCard) ReplyAction(index int, actionID string) (CardAction, error) {
	switch {
	case c == nil:
		return CardAction{}, fmt.Errorf("%w: not a business card", ErrInvalid)
	case !c.Format.Valid():
		return CardAction{}, fmt.Errorf("%w: unknown card format %d", ErrInvalid, c.Format)
	case index < 0 || index >= len(c.Actions):
		return CardAction{}, fmt.Errorf("%w: action %d of %d", ErrInvalid, index, len(c.Actions))
	}
	a := c.Actions[index]
	if !a.Replyable() || a.ID != actionID {
		return CardAction{}, fmt.Errorf("%w: action %d is not that reply", ErrInvalid, index)
	}
	return a, nil
}

// BusinessReplyAction is the reply action a SendBusinessReply may send for
// stored message m (with its Card attached): ErrNotAllowed for our own or
// a deleted message, ErrInvalid when m has no card (an edited message
// never has one) or the action is not that reply (BusinessCard.ReplyAction).
// The backend and the fake share it, so both refuse the same requests.
func BusinessReplyAction(m Message, index int, actionID string) (CardAction, error) {
	switch {
	case m.FromMe:
		return CardAction{}, fmt.Errorf("%w: reply to our own business card", ErrNotAllowed)
	case m.Deleted || m.Kind == KindDeleted:
		return CardAction{}, fmt.Errorf("%w: reply to a deleted business card", ErrNotAllowed)
	case m.Edited:
		return CardAction{}, fmt.Errorf("%w: an edited message has no business card", ErrInvalid)
	}
	return m.Card.ReplyAction(index, actionID)
}

// ReplyText is the text of the reply message sent for action a of a card
// of format f, as the chat shows it: the label as its button shows it
// (CardDisplayText, single line), and for list rows the row description
// on a second line.
func ReplyText(f CardFormat, a CardAction) string {
	label := CardDisplayText(a.Label, false)
	if d := CardDisplayText(a.Description, false); f == CardList && d != "" {
		return label + "\n" + d
	}
	return label
}

// CheckBusinessReply validates the arguments of SendBusinessReply (sizes and
// shape only; the card decides the rest), wrapping ErrInvalid.
func CheckBusinessReply(chatID, messageID string, action int, actionID string) error {
	switch {
	case chatID == "" || len(chatID) > maxReplyChat:
		return fmt.Errorf("%w: chat ID", ErrInvalid)
	case messageID == "" || len(messageID) > maxReplyMessage:
		return fmt.Errorf("%w: message ID", ErrInvalid)
	case action < 0 || action >= MaxCardActions:
		return fmt.Errorf("%w: action index %d", ErrInvalid, action)
	case actionID == "" || len(actionID) > MaxCardActionID || !utf8.ValidString(actionID):
		return fmt.Errorf("%w: action ID", ErrInvalid)
	}
	return nil
}

// BusinessReplyChat reports whether chatID's kind of chat takes business
// card replies: direct chats (phone number or LID JIDs) and groups; never
// channels, status, broadcast lists or anything else (ErrNotAllowed). A
// community's parent group is a group JID: callers refuse it themselves
// (they know which groups are parents).
func BusinessReplyChat(chatID string) error {
	at := strings.LastIndexByte(chatID, '@')
	if at > 0 {
		switch chatID[at+1:] {
		case "s.whatsapp.net", "lid", "g.us":
			return nil
		}
	}
	return fmt.Errorf("%w: business replies in this kind of chat", ErrNotAllowed)
}

// CardURL returns link normalized when it may be opened from a card: an
// absolute http or https URL with a host, no user info, no control
// characters, at most MaxCardField bytes (the same rule as
// view.OpenableLink, which a parity test pins).
func CardURL(link string) (string, bool) {
	if link == "" || len(link) > MaxCardField || strings.ContainsFunc(link, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", false
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.String(), true
	}
	return "", false
}

// CardPhone reports whether s is a phone number a call action may carry:
// an optional leading "+", then ASCII digits, spaces, parentheses and
// hyphens, 3..32 bytes in all with at least 3 digits.
func CardPhone(s string) bool {
	if len(s) < 3 || len(s) > 32 || s[0] == ' ' {
		return false
	}
	digits := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == ' ' || c == '(' || c == ')' || c == '-':
		case c == '+' && i == 0:
		default:
			return false
		}
	}
	return digits >= 3
}

// SanitizeCard returns c made safe to store and show (a copy; c is not
// modified; idempotent): text fields valid UTF-8 and cut to MaxCardField
// (labels, descriptions and section titles also folded to one line
// without bidi or control characters: CardDisplayText), at most
// MaxCardActions actions, and every action that is unknown or
// fails its kind's rule demoted to ActionUnsupported with only its label.
// Rules: a reply needs a label and a valid UTF-8 ID of at most
// MaxCardActionID bytes (and a known Flow); a URL passes CardURL; a call
// passes CardPhone; a copy code is non-empty valid UTF-8 without control
// characters; every non-unsupported action has a label.
func SanitizeCard(c BusinessCard) BusinessCard {
	out := BusinessCard{Format: c.Format, Title: cardText(c.Title), Footer: cardText(c.Footer)}
	if len(c.Actions) == 0 {
		return out
	}
	out.Actions = make([]CardAction, 0, min(len(c.Actions), MaxCardActions))
	for _, a := range c.Actions[:min(len(c.Actions), MaxCardActions)] {
		out.Actions = append(out.Actions, sanitizeAction(a))
	}
	return out
}

func sanitizeAction(a CardAction) CardAction {
	out := CardAction{
		Kind: a.Kind, Label: CardDisplayText(a.Label, false), Description: CardDisplayText(a.Description, false),
		Section: CardDisplayText(a.Section, false), Index: a.Index,
	}
	ok := out.Label != ""
	switch a.Kind {
	case ActionReply:
		ok = ok && a.ID != "" && len(a.ID) <= MaxCardActionID && utf8.ValidString(a.ID) &&
			(a.Flow == "" || a.Flow == FlowQuickReply || a.Flow == FlowSingleSelect)
		out.ID, out.Flow = a.ID, a.Flow
	case ActionURL:
		u, safe := CardURL(a.Value)
		ok = ok && safe
		out.Value = u
	case ActionCall:
		ok = ok && CardPhone(a.Value)
		out.Value = a.Value
	case ActionCopy:
		ok = ok && a.Value != "" && len(a.Value) <= MaxCardField && utf8.ValidString(a.Value) &&
			!strings.ContainsFunc(a.Value, func(r rune) bool { return r < 0x20 || r == 0x7f })
		out.Value = a.Value
	default:
		ok = false
	}
	if !ok {
		return CardAction{Kind: ActionUnsupported, Label: out.Label, Description: out.Description,
			Section: out.Section, Index: out.Index}
	}
	return out
}

// CardDisplayText is sender text of a card as it is shown and sent: valid
// UTF-8 without bidi embedding/override/isolate marks (U+202A..U+202E,
// U+2066..U+2069), LRM, RLM, ALM or control characters (they could
// disguise what a button says), cut to MaxCardField bytes and trimmed.
// Line breaks (\n) are kept only when multiline; tabs, CR, other line
// breaks and line/paragraph separators become spaces. Joiners stay (emoji
// sequences). Idempotent. Labels, descriptions and section titles are
// stored single line (SanitizeCard), so a reply's text (ReplyText) is the
// button's text.
func CardDisplayText(s string, multiline bool) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && multiline:
			return r
		case r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == 0x85 || r == 0x2028 || r == 0x2029:
			return ' '
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069,
			r == 0x200E, r == 0x200F, r == 0x061C, unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	return strings.TrimSpace(cardText(strings.TrimSpace(s)))
}

// cardText is s as valid UTF-8, cut to MaxCardField bytes on a rune
// boundary.
func cardText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= MaxCardField {
		return s
	}
	end := MaxCardField
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// BusinessReplier sends the reply of a business card's reply action: the
// response quoting the card, built from the stored card (only the action's
// index and ID come from the UI; see BusinessCard.ReplyAction). Errors wrap
// ErrInvalid (bad arguments, no card, not that reply action), ErrNotFound
// (no such message in that chat) or ErrNotAllowed (our own or a deleted
// card, a reply already in flight). Network I/O: never call on the GTK
// main thread. Optional capability (type-assert the backend).
type BusinessReplier interface {
	SendBusinessReply(ctx context.Context, chatID, messageID string, action int, actionID string) (Message, error)
}
