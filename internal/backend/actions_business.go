package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Interactive replies to business cards (model.BusinessReplier). The UI
// names only the card message, the action's index and its reply ID; the
// stored card decides everything sent (model.BusinessReplyAction), and
// the reply quotes a card rebuilt from the stored fields, so no context of
// the original (its own quote chain, message secret, mentions, forwarding
// info) is ever echoed back. Logs and errors carry IDs and indexes only.
//
// A template wrapping an interactive message is stored as CardInteractive
// (convert_business.go): its reply is an InteractiveResponseMessage (what
// the business asked for: native flow buttons) and its quote an
// InteractiveMessage, not a TemplateMessage. The quote is only context for
// the business (StanzaID routes the reply), so the format change is safe.

var _ model.BusinessReplier = (*Backend)(nil)

// flowResponseVersion is the NativeFlowResponseMessage version WhatsApp
// clients send for quick_reply and single_select answers.
const flowResponseVersion = 3

// bizInflightKey keys the per-session set of business replies in flight.
type bizInflightKey struct{}

// bizInflight is the set of cards ("chat\x00id") with a reply being sent.
type bizInflight struct {
	mu sync.Mutex
	m  map[string]bool
}

// claimBusinessReply marks a reply to card (chat, id) in flight: false
// when one already is (double clicks, repeated AT activations); release
// ends the claim.
func (b *Backend) claimBusinessReply(chat, id string) (release func(), ok bool) {
	set := sessionValue(b.cur(), bizInflightKey{}, func() *bizInflight { return &bizInflight{m: map[string]bool{}} })
	key := chat + "\x00" + id
	set.mu.Lock()
	defer set.mu.Unlock()
	if set.m[key] {
		return nil, false
	}
	set.m[key] = true
	return func() {
		set.mu.Lock()
		delete(set.m, key)
		set.mu.Unlock()
	}, true
}

// SendBusinessReply sends the reply of reply action `action` (whose reply
// ID must be actionID) of the business card messageID in chatID, quoting
// the card. Errors wrap model.ErrInvalid (bad arguments, no card, not that
// reply action), model.ErrNotFound (no such message in that chat) or
// model.ErrNotAllowed (our own or a deleted card, a reply to the card
// already in flight; a channel, status, broadcast list or community
// parent; a contact we blocked or a group we left). The reply goes through
// Send's pipeline (pending echo, status, server time); the result carries
// ReplyToID, ReplyToSender and Quote.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendBusinessReply(ctx context.Context, chatID, messageID string, action int, actionID string) (model.Message, error) {
	if err := model.CheckBusinessReply(chatID, messageID, action, actionID); err != nil {
		return model.Message{}, err
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Message{}, err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return model.Message{}, err
	}
	id := chat.String()
	if err := b.businessReplyChat(ctx, client, chat); err != nil {
		return model.Message{}, err
	}
	card, media, err := b.storedCard(id, messageID)
	if err != nil {
		return model.Message{}, err
	}
	a, err := model.BusinessReplyAction(card, action, actionID)
	if err != nil {
		return model.Message{}, err
	}
	release, ok := b.claimBusinessReply(id, messageID)
	if !ok {
		return model.Message{}, fmt.Errorf("%w: a reply to %s/%s is in flight", model.ErrNotAllowed, id, messageID)
	}
	defer release()
	ci := &waE2E.ContextInfo{StanzaID: proto.String(messageID), QuotedMessage: quotedCard(card, media)}
	if card.SenderID != "" {
		ci.Participant = proto.String(b.targetParticipant(ctx, chat, card.SenderID))
	}
	msg, err := businessResponse(card.Card.Format, a, ci)
	if err != nil {
		return model.Message{}, err
	}
	m, err := b.sendAndStore(ctx, client, chat, msg, sentFile{})
	if m.ID != "" && m.Quote == nil {
		m.Quote = quoteOf(card)
	}
	return m, err
}

// businessReplyChat refuses (model.ErrNotAllowed) a business reply in
// chat unless it is a direct chat or a group (model.BusinessReplyChat)
// that is not a community's parent group and that we may write to
// (writeRefused: not blocked, not left).
func (b *Backend) businessReplyChat(ctx context.Context, client waClient, chat types.JID) error {
	id := chat.String()
	if err := model.BusinessReplyChat(id); err != nil {
		return err
	}
	if chat.Server == types.GroupServer {
		if c, err := b.st().Chat(id); err == nil && (c.IsParent || c.Kind == model.ChatCommunity) {
			return fmt.Errorf("%w: business reply in a community's parent group", model.ErrNotAllowed)
		}
	}
	return b.writeRefused(ctx, client, chat)
}

// storedCard reads message id of chat with its media and its business
// card attached (Card nil when it has none): model.ErrNotFound when the
// chat has no such message.
func (b *Backend) storedCard(chat, id string) (model.Message, *store.Media, error) {
	m, media, err := b.st().MessageWithMedia(chat, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.Message{}, nil, fmt.Errorf("%w: message %s/%s", model.ErrNotFound, chat, id)
	}
	if err != nil {
		return model.Message{}, nil, err
	}
	cards, err := cardsForSeam(b.st(), chat, []string{id})
	if err != nil {
		return model.Message{}, nil, err
	}
	if c, ok := cards[id]; ok {
		m.Card = &c
	}
	return m, media, nil
}

// flowReplyParams is the ParamsJSON of a quick_reply answer.
type flowReplyParams struct {
	ID          string `json:"id"`
	DisplayText string `json:"display_text"`
}

// flowSelectParams is the ParamsJSON of a single_select answer.
type flowSelectParams struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// businessResponse is the response message of reply action a of a card of
// format f, carrying ci: ButtonsResponse, TemplateButtonReply, ListResponse
// (single select) or InteractiveResponse (native flow quick_reply or
// single_select). Its text is model.ReplyText's (what the chat shows).
func businessResponse(f model.CardFormat, a model.CardAction, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	label := model.CardDisplayText(a.Label, false)
	switch f {
	case model.CardButtons:
		return &waE2E.Message{ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{
			SelectedButtonID: proto.String(a.ID),
			Response:         &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: label},
			Type:             waE2E.ButtonsResponseMessage_DISPLAY_TEXT.Enum(),
			ContextInfo:      ci,
		}}, nil
	case model.CardTemplate:
		return &waE2E.Message{TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{
			SelectedID: proto.String(a.ID), SelectedDisplayText: proto.String(label),
			SelectedIndex: proto.Uint32(a.Index), ContextInfo: ci,
		}}, nil
	case model.CardList:
		lr := &waE2E.ListResponseMessage{
			Title: proto.String(label), ListType: waE2E.ListResponseMessage_SINGLE_SELECT.Enum(),
			SingleSelectReply: &waE2E.ListResponseMessage_SingleSelectReply{SelectedRowID: proto.String(a.ID)},
			ContextInfo:       ci,
		}
		if d := model.CardDisplayText(a.Description, false); d != "" {
			lr.Description = proto.String(d)
		}
		return &waE2E.Message{ListResponseMessage: lr}, nil
	case model.CardInteractive:
		var params any
		switch a.Flow {
		case model.FlowQuickReply:
			params = flowReplyParams{ID: a.ID, DisplayText: label}
		case model.FlowSingleSelect:
			params = flowSelectParams{ID: a.ID, Title: label, Description: model.CardDisplayText(a.Description, false)}
		default:
			return nil, fmt.Errorf("%w: interactive reply without a native flow", model.ErrInvalid)
		}
		js, _ := json.Marshal(params) // plain strings: cannot fail
		return &waE2E.Message{InteractiveResponseMessage: &waE2E.InteractiveResponseMessage{
			Body: &waE2E.InteractiveResponseMessage_Body{Text: proto.String(label),
				Format: waE2E.InteractiveResponseMessage_Body_DEFAULT.Enum()},
			InteractiveResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage_{
				NativeFlowResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage{
					Name: proto.String(a.Flow), ParamsJSON: proto.String(string(js)), Version: proto.Int32(flowResponseVersion),
				}},
			ContextInfo: ci,
		}}, nil
	}
	return nil, fmt.Errorf("%w: unknown card format %d", model.ErrInvalid, f)
}

// cardBody is the body of stored card message m as WhatsApp markup: its
// text without the title (convert's cardText put the title, bold, first),
// entities shifted (any crossing the cut is dropped) and formatted back to
// markup so the quote keeps the formatting. The title is matched as
// stored (plain text, possibly several lines), then as markup parsed the
// way older rows stored it; failing both, the first line is cut.
func cardBody(m model.Message) string {
	text, cut := m.Text, 0
	if t := m.Card.Title; strings.TrimSpace(t) != "" {
		parsed, _ := textfmt.Parse(t, nil)
		cut = titleCut(text, t, parsed)
	}
	var ents []model.Entity
	for _, e := range m.Entities {
		if e.Offset >= cut {
			e.Offset -= cut
			ents = append(ents, e)
		}
	}
	return textfmt.Format(text[cut:], ents)
}

// titleCut is where the body of card text starts: after the first of
// titles that text starts with as a whole line (or that is all of it),
// else after the first line.
func titleCut(text string, titles ...string) int {
	for _, title := range titles {
		switch {
		case title == "":
		case strings.HasPrefix(text, title+"\n"):
			return len(title) + 1
		case text == title:
			return len(title)
		}
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return i + 1
	}
	return len(text)
}

// headerOf is the header media of a stored card as a protobuf media
// message (reference only, no caption, no context); nil when the card has
// no image, video or document header.
func headerOf(media *store.Media) *waE2E.Message {
	if media == nil {
		return nil
	}
	h := quotedMessage(model.Message{}, media)
	switch {
	case h.GetImageMessage() != nil:
		h.ImageMessage.Caption = nil
	case h.GetVideoMessage() != nil:
		h.VideoMessage.Caption = nil
	case h.GetDocumentMessage() != nil:
		h.DocumentMessage.Caption = nil
	default:
		return nil
	}
	return h
}

// quotedCard rebuilds stored card message m (Card set) in its format for
// a reply's QuotedMessage: title, body, footer, header media reference and
// the usable actions. Nothing of the original protobuf is kept, so it
// carries no ContextInfo and no MessageContextInfo by construction.
func quotedCard(m model.Message, media *store.Media) *waE2E.Message {
	c := m.Card
	body, header := cardBody(m), headerOf(media)
	title, footer := strings.TrimSpace(c.Title), strings.TrimSpace(c.Footer)
	switch c.Format {
	case model.CardButtons:
		return &waE2E.Message{ButtonsMessage: quotedButtons(c, title, body, footer, header)}
	case model.CardTemplate:
		h := quotedTemplate(c, title, body, footer, header)
		return &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: h,
			Format: &waE2E.TemplateMessage_HydratedFourRowTemplate_{HydratedFourRowTemplate: h}}}
	case model.CardList:
		return &waE2E.Message{ListMessage: quotedList(c, title, body, footer)}
	default:
		return &waE2E.Message{InteractiveMessage: quotedInteractive(c, title, body, footer, header)}
	}
}

func quotedButtons(c *model.BusinessCard, title, body, footer string, header *waE2E.Message) *waE2E.ButtonsMessage {
	bm := &waE2E.ButtonsMessage{HeaderType: waE2E.ButtonsMessage_EMPTY.Enum()}
	switch {
	case header.GetImageMessage() != nil:
		bm.Header, bm.HeaderType = &waE2E.ButtonsMessage_ImageMessage{ImageMessage: header.GetImageMessage()}, waE2E.ButtonsMessage_IMAGE.Enum()
	case header.GetVideoMessage() != nil:
		bm.Header, bm.HeaderType = &waE2E.ButtonsMessage_VideoMessage{VideoMessage: header.GetVideoMessage()}, waE2E.ButtonsMessage_VIDEO.Enum()
	case header.GetDocumentMessage() != nil:
		bm.Header, bm.HeaderType = &waE2E.ButtonsMessage_DocumentMessage{DocumentMessage: header.GetDocumentMessage()}, waE2E.ButtonsMessage_DOCUMENT.Enum()
	case title != "":
		bm.Header, bm.HeaderType = &waE2E.ButtonsMessage_Text{Text: title}, waE2E.ButtonsMessage_TEXT.Enum()
	}
	bm.ContentText, bm.FooterText = optString(body), optString(footer)
	for _, a := range c.Actions {
		if a.Replyable() {
			bm.Buttons = append(bm.Buttons, &waE2E.ButtonsMessage_Button{ButtonID: proto.String(a.ID),
				ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String(a.Label)},
				Type:       waE2E.ButtonsMessage_Button_RESPONSE.Enum()})
		}
	}
	return bm
}

func quotedTemplate(c *model.BusinessCard, title, body, footer string, header *waE2E.Message) *waE2E.TemplateMessage_HydratedFourRowTemplate {
	h := &waE2E.TemplateMessage_HydratedFourRowTemplate{HydratedContentText: optString(body), HydratedFooterText: optString(footer)}
	switch {
	case header.GetImageMessage() != nil:
		h.Title = &waE2E.TemplateMessage_HydratedFourRowTemplate_ImageMessage{ImageMessage: header.GetImageMessage()}
	case header.GetVideoMessage() != nil:
		h.Title = &waE2E.TemplateMessage_HydratedFourRowTemplate_VideoMessage{VideoMessage: header.GetVideoMessage()}
	case header.GetDocumentMessage() != nil:
		h.Title = &waE2E.TemplateMessage_HydratedFourRowTemplate_DocumentMessage{DocumentMessage: header.GetDocumentMessage()}
	case title != "":
		h.Title = &waE2E.TemplateMessage_HydratedFourRowTemplate_HydratedTitleText{HydratedTitleText: title}
	}
	for _, a := range c.Actions {
		btn := &waE2E.HydratedTemplateButton{Index: proto.Uint32(a.Index)}
		switch a.Kind {
		case model.ActionReply:
			btn.HydratedButton = &waE2E.HydratedTemplateButton_QuickReplyButton{QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{
				DisplayText: proto.String(a.Label), ID: proto.String(a.ID)}}
		case model.ActionURL:
			btn.HydratedButton = &waE2E.HydratedTemplateButton_UrlButton{UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{
				DisplayText: proto.String(a.Label), URL: proto.String(a.Value)}}
		case model.ActionCall:
			btn.HydratedButton = &waE2E.HydratedTemplateButton_CallButton{CallButton: &waE2E.HydratedTemplateButton_HydratedCallButton{
				DisplayText: proto.String(a.Label), PhoneNumber: proto.String(a.Value)}}
		default:
			continue
		}
		h.HydratedButtons = append(h.HydratedButtons, btn)
	}
	return h
}

func quotedList(c *model.BusinessCard, title, body, footer string) *waE2E.ListMessage {
	lm := &waE2E.ListMessage{Title: optString(title), Description: optString(body), FooterText: optString(footer),
		ListType: waE2E.ListMessage_SINGLE_SELECT.Enum()}
	var cur *waE2E.ListMessage_Section
	for _, a := range c.Actions {
		if !a.Replyable() {
			continue
		}
		if cur == nil || cur.GetTitle() != a.Section {
			cur = &waE2E.ListMessage_Section{Title: optString(a.Section)}
			lm.Sections = append(lm.Sections, cur)
		}
		cur.Rows = append(cur.Rows, &waE2E.ListMessage_Row{RowID: proto.String(a.ID), Title: proto.String(a.Label),
			Description: optString(a.Description)})
	}
	return lm
}

// flowButtonParams is the ParamsJSON of a rebuilt native flow button.
type flowButtonParams struct {
	DisplayText string              `json:"display_text,omitempty"`
	ID          string              `json:"id,omitempty"`
	URL         string              `json:"url,omitempty"`
	Phone       string              `json:"phone_number,omitempty"`
	Code        string              `json:"copy_code,omitempty"`
	Sections    []flowSectionParams `json:"sections,omitempty"`
}

type flowSectionParams struct {
	Title string          `json:"title"`
	Rows  []flowRowParams `json:"rows"`
}

type flowRowParams struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

func quotedInteractive(c *model.BusinessCard, title, body, footer string, header *waE2E.Message) *waE2E.InteractiveMessage {
	h := &waE2E.InteractiveMessage_Header{Title: optString(title)}
	switch {
	case header.GetImageMessage() != nil:
		h.Media = &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: header.GetImageMessage()}
	case header.GetVideoMessage() != nil:
		h.Media = &waE2E.InteractiveMessage_Header_VideoMessage{VideoMessage: header.GetVideoMessage()}
	case header.GetDocumentMessage() != nil:
		h.Media = &waE2E.InteractiveMessage_Header_DocumentMessage{DocumentMessage: header.GetDocumentMessage()}
	}
	h.HasMediaAttachment = proto.Bool(h.Media != nil)
	im := &waE2E.InteractiveMessage{Header: h}
	if body != "" {
		im.Body = &waE2E.InteractiveMessage_Body{Text: proto.String(body)}
	}
	if footer != "" {
		im.Footer = &waE2E.InteractiveMessage_Footer{Text: proto.String(footer)}
	}
	flow := &waE2E.InteractiveMessage_NativeFlowMessage{MessageVersion: proto.Int32(1)}
	var menu *flowButtonParams // the single_select button the rows go to
	add := func(name string, p flowButtonParams) {
		js, _ := json.Marshal(p) // plain strings and slices: cannot fail
		flow.Buttons = append(flow.Buttons, &waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
			Name: proto.String(name), ButtonParamsJSON: proto.String(string(js))})
	}
	for _, a := range c.Actions {
		switch {
		case a.Kind == model.ActionReply && a.Flow == model.FlowSingleSelect:
			if menu == nil {
				menu = &flowButtonParams{}
			}
			n := len(menu.Sections)
			if n == 0 || menu.Sections[n-1].Title != a.Section {
				menu.Sections = append(menu.Sections, flowSectionParams{Title: a.Section, Rows: []flowRowParams{}})
				n++
			}
			menu.Sections[n-1].Rows = append(menu.Sections[n-1].Rows, flowRowParams{ID: a.ID, Title: a.Label, Description: a.Description})
		case a.Kind == model.ActionReply:
			add(model.FlowQuickReply, flowButtonParams{DisplayText: a.Label, ID: a.ID})
		case a.Kind == model.ActionURL:
			add("cta_url", flowButtonParams{DisplayText: a.Label, URL: a.Value})
		case a.Kind == model.ActionCall:
			add("cta_call", flowButtonParams{DisplayText: a.Label, Phone: a.Value})
		case a.Kind == model.ActionCopy:
			add("cta_copy", flowButtonParams{DisplayText: a.Label, Code: a.Value})
		}
	}
	if menu != nil {
		add(model.FlowSingleSelect, *menu)
	}
	im.InteractiveMessage = &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: flow}
	return im
}

// optString is s as an optional protobuf string: nil when empty.
func optString(s string) *string {
	if s == "" {
		return nil
	}
	return proto.String(s)
}
