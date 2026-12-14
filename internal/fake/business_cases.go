package fake

import (
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

// BusinessReplyCase is one row of the business reply parity table: a
// SendBusinessReply request against the BusinessFixtures messages and its
// outcome. The fake (business_test.go) and the real backend run the same
// rows, so both accept and refuse exactly the same requests.
type BusinessReplyCase struct {
	Name      string
	ChatID    string
	MessageID string
	Action    int
	ActionID  string
	// Err is the sentinel the error must match (errors.Is); nil = success.
	Err error
	// Text is the reply's message text as markup (success only): the
	// reply is a text message from us quoting MessageID (ReplyToID, and
	// ReplyToSender = the card's sender), with this text parsed.
	Text string
}

// BusinessReplyCases returns the parity table (a fresh copy).
func BusinessReplyCases() []BusinessReplyCase {
	c := BusinessChatID
	long := strings.Repeat("x", model.MaxCardActionID+1)
	return []BusinessReplyCase{
		// Successes, one per format and native flow.
		{Name: "buttons", ChatID: c, MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Text: "Yes, please"},
		{Name: "template quick reply", ChatID: c, MessageID: BizMsgTemplate, Action: 1, ActionID: "confirm", Text: "Confirm"},
		{Name: "list row with description", ChatID: c, MessageID: BizMsgList, Action: 1, ActionID: "plan-annual", Text: "Annual\nSave 20%"},
		{Name: "list row without description", ChatID: c, MessageID: BizMsgList, Action: 2, ActionID: "sales", Text: "Talk to sales"},
		{Name: "native quick reply", ChatID: c, MessageID: BizMsgNative, Action: 0, ActionID: "talk", Text: "Talk to an agent"},
		{Name: "native single select", ChatID: c, MessageID: BizMsgNative, Action: 2, ActionID: "size-m", Text: "Medium"},
		// The card decides: the UI sends only (message, index, ID).
		{Name: "wrong chat", ChatID: BusinessOtherChatID, MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Err: model.ErrNotFound},
		{Name: "unknown chat", ChatID: "919800079999@s.whatsapp.net", MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Err: model.ErrNotFound},
		{Name: "unknown message", ChatID: c, MessageID: "biz-nope", Action: 0, ActionID: "yes", Err: model.ErrNotFound},
		{Name: "index out of range", ChatID: c, MessageID: BizMsgList, Action: 7, ActionID: "plan-annual", Err: model.ErrInvalid},
		{Name: "negative index", ChatID: c, MessageID: BizMsgList, Action: -1, ActionID: "plan-annual", Err: model.ErrInvalid},
		{Name: "index past the card limit", ChatID: c, MessageID: BizMsgList, Action: model.MaxCardActions, ActionID: "plan-annual", Err: model.ErrInvalid},
		{Name: "ID of another action", ChatID: c, MessageID: BizMsgButtons, Action: 0, ActionID: "no", Err: model.ErrInvalid},
		{Name: "URL action", ChatID: c, MessageID: BizMsgNative, Action: 3, ActionID: "x", Err: model.ErrInvalid},
		{Name: "copy action", ChatID: c, MessageID: BizMsgNative, Action: 5, ActionID: "SAVE10", Err: model.ErrInvalid},
		{Name: "unsupported action", ChatID: c, MessageID: BizMsgNoBody, Action: 0, ActionID: "x", Err: model.ErrInvalid},
		{Name: "our own card", ChatID: c, MessageID: BizMsgOwn, Action: 0, ActionID: "own-yes", Err: model.ErrNotAllowed},
		{Name: "revoked card", ChatID: c, MessageID: BizMsgRevoked, Action: 0, ActionID: "show", Err: model.ErrNotAllowed},
		{Name: "card edited to plain text", ChatID: c, MessageID: BizMsgEdited, Action: 0, ActionID: "great", Err: model.ErrInvalid},
		{Name: "plain message", ChatID: c, MessageID: BizMsgPlain, Action: 0, ActionID: "yes", Err: model.ErrInvalid},
		{Name: "oversized action ID", ChatID: c, MessageID: BizMsgButtons, Action: 0, ActionID: long, Err: model.ErrInvalid},
		{Name: "empty action ID", ChatID: c, MessageID: BizMsgButtons, Action: 0, ActionID: "", Err: model.ErrInvalid},
		{Name: "empty message ID", ChatID: c, MessageID: "", Action: 0, ActionID: "yes", Err: model.ErrInvalid},
		{Name: "empty chat", ChatID: "", MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Err: model.ErrInvalid},
		// Only direct chats and groups take replies (M2).
		{Name: "channel", ChatID: "120363000000000500@newsletter", MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Err: model.ErrNotAllowed},
		{Name: "status", ChatID: "status@broadcast", MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Err: model.ErrNotAllowed},
		{Name: "broadcast list", ChatID: "1700000000@broadcast", MessageID: BizMsgButtons, Action: 0, ActionID: "yes", Err: model.ErrNotAllowed},
		{Name: "oversized message ID", ChatID: c, MessageID: strings.Repeat("m", 257), Action: 0, ActionID: "yes", Err: model.ErrInvalid},
	}
}
