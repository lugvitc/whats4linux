package store

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/lugvitc/whats4linux/internal/markdown"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

type BusinessAction struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	ID          string `json:"id"`
	Value       string `json:"value"`
	Description string `json:"description"`
	Section     string `json:"section"`
	Index       uint32 `json:"index"`
}
type BusinessMessage struct {
	Kind    string           `json:"kind"`
	Title   string           `json:"title"`
	Body    string           `json:"body"`
	Footer  string           `json:"footer"`
	Actions []BusinessAction `json:"actions"`
}

// DecodeBusinessMessage keeps action IDs separate from their displayed labels.
func DecodeBusinessMessage(msg *waE2E.Message) *BusinessMessage {
	msg = UnwrapMessage(msg)
	if msg == nil {
		return nil
	}
	b := &BusinessMessage{Actions: []BusinessAction{}}
	switch {
	case msg.GetButtonsMessage() != nil:
		m := msg.GetButtonsMessage()
		b.Kind = "buttons"
		b.Title = m.GetText()
		b.Body = m.GetContentText()
		b.Footer = m.GetFooterText()
		for _, a := range m.GetButtons() {
			kind := "unsupported"
			if a.GetType() == waE2E.ButtonsMessage_Button_RESPONSE {
				kind = "reply"
			}
			b.Actions = append(b.Actions, BusinessAction{Kind: kind, ID: a.GetButtonID(), Label: a.GetButtonText().GetDisplayText()})
		}
	case msg.GetTemplateMessage() != nil:
		if interactive := msg.GetTemplateMessage().GetInteractiveMessageTemplate(); interactive != nil {
			return DecodeBusinessMessage(&waE2E.Message{InteractiveMessage: interactive})
		}
		m := msg.GetTemplateMessage().GetHydratedTemplate()
		if m == nil {
			m = msg.GetTemplateMessage().GetHydratedFourRowTemplate()
		}
		if m == nil {
			return &BusinessMessage{Kind: "template", Body: "Open this business message on your phone.", Actions: []BusinessAction{{Kind: "unsupported", Label: "Business template"}}}
		}
		b.Kind = "template"
		b.Title = m.GetHydratedTitleText()
		b.Body = m.GetHydratedContentText()
		b.Footer = m.GetHydratedFooterText()
		for _, a := range m.GetHydratedButtons() {
			action := BusinessAction{Index: a.GetIndex()}
			switch {
			case a.GetQuickReplyButton() != nil:
				v := a.GetQuickReplyButton()
				action.Kind = "reply"
				action.Label = v.GetDisplayText()
				action.ID = v.GetID()
			case a.GetUrlButton() != nil:
				v := a.GetUrlButton()
				action.Kind = "url"
				action.Label = v.GetDisplayText()
				action.Value = v.GetURL()
			case a.GetCallButton() != nil:
				v := a.GetCallButton()
				action.Kind = "call"
				action.Label = v.GetDisplayText()
				action.Value = v.GetPhoneNumber()
			default:
				action.Kind = "unsupported"
				action.Label = "Open on your phone"
			}
			b.Actions = append(b.Actions, action)
		}
	case msg.GetListMessage() != nil:
		m := msg.GetListMessage()
		b.Kind = "list"
		b.Title = m.GetTitle()
		b.Body = m.GetDescription()
		b.Footer = m.GetFooterText()
		for _, section := range m.GetSections() {
			for _, row := range section.GetRows() {
				b.Actions = append(b.Actions, BusinessAction{Kind: "reply", ID: row.GetRowID(), Label: row.GetTitle(), Description: row.GetDescription(), Section: section.GetTitle()})
			}
		}
	case msg.GetInteractiveMessage() != nil:
		m := msg.GetInteractiveMessage()
		b.Kind = "interactive"
		b.Title = m.GetHeader().GetTitle()
		b.Body = m.GetBody().GetText()
		b.Footer = m.GetFooter().GetText()
		for _, button := range m.GetNativeFlowMessage().GetButtons() {
			var p struct {
				DisplayText string `json:"display_text"`
				ID          string `json:"id"`
				URL         string `json:"url"`
				Phone       string `json:"phone_number"`
				Code        string `json:"copy_code"`
				Sections    []struct {
					Title string `json:"title"`
					Rows  []struct {
						ID          string `json:"id"`
						Title       string `json:"title"`
						Description string `json:"description"`
					} `json:"rows"`
				} `json:"sections"`
			}
			_ = json.Unmarshal([]byte(button.GetButtonParamsJSON()), &p)
			if button.GetName() == "single_select" && len(p.Sections) > 0 {
				for _, section := range p.Sections {
					for _, row := range section.Rows {
						b.Actions = append(b.Actions, BusinessAction{Kind: "reply", ID: row.ID, Label: row.Title, Description: row.Description, Section: section.Title, Value: "single_select"})
					}
				}
				continue
			}
			a := BusinessAction{Kind: "unsupported", Label: p.DisplayText, ID: p.ID}
			switch button.GetName() {
			case "quick_reply":
				a.Kind = "reply"
			case "cta_url":
				a.Kind = "url"
				a.Value = p.URL
			case "cta_call":
				a.Kind = "call"
				a.Value = p.Phone
			case "cta_copy":
				a.Kind = "copy"
				a.Value = p.Code
			}
			if a.Label == "" {
				a.Label = "Open on your phone"
			}
			b.Actions = append(b.Actions, a)
		}
		if m.GetNativeFlowMessage() == nil {
			b.Actions = append(b.Actions, BusinessAction{Kind: "unsupported", Label: "Open on your phone"})
		}
	default:
		return nil
	}
	for i := range b.Actions {
		a := &b.Actions[i]
		if a.Kind == "url" {
			u, err := url.Parse(a.Value)
			if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
				a.Kind = "unsupported"
			}
		}
		if a.Kind == "reply" && a.ID == "" {
			a.Kind = "unsupported"
		}
	}
	if b.Body != "" {
		b.Body = markdown.MarkdownLinesToHTML(b.Body)
	}
	return b
}

func businessResponseText(m *waE2E.Message) string {
	switch {
	case m.GetButtonsResponseMessage() != nil:
		return m.GetButtonsResponseMessage().GetSelectedDisplayText()
	case m.GetTemplateButtonReplyMessage() != nil:
		return m.GetTemplateButtonReplyMessage().GetSelectedDisplayText()
	case m.GetListResponseMessage() != nil:
		return m.GetListResponseMessage().GetTitle()
	case m.GetInteractiveResponseMessage() != nil:
		return m.GetInteractiveResponseMessage().GetBody().GetText()
	}
	return ""
}

func (ms *MessageStore) loadBusinessMessages(chat string, ids []string) (map[string]*BusinessMessage, error) {
	result := map[string]*BusinessMessage{}
	if len(ids) == 0 {
		return result, nil
	}
	marks, args := placeholders(ids)
	args = append([]any{chat}, args...)
	rows, err := ms.db.Query("SELECT b.message_id, b.payload FROM business_messages b JOIN messages m ON m.message_id=b.message_id WHERE m.chat_jid=? AND b.message_id IN ("+marks+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var m waE2E.Message
		if proto.Unmarshal(raw, &m) == nil {
			result[id] = DecodeBusinessMessage(&m)
		}
	}
	return result, rows.Err()
}

func (ms *MessageStore) BuildBusinessReply(chat, id string, actionIndex int, actionID string) (*waE2E.Message, error) {
	var raw []byte
	var sender string
	var fromMe bool
	err := ms.db.QueryRow("SELECT b.payload,m.sender_jid,m.is_from_me FROM business_messages b JOIN messages m ON m.message_id=b.message_id WHERE m.chat_jid=? AND b.message_id=?", chat, id).Scan(&raw, &sender, &fromMe)
	if err != nil {
		return nil, err
	}
	if fromMe {
		return nil, fmt.Errorf("cannot reply to your own business card")
	}
	var original waE2E.Message
	if err = proto.Unmarshal(raw, &original); err != nil {
		return nil, err
	}
	b := DecodeBusinessMessage(&original)
	if b == nil || actionIndex < 0 || actionIndex >= len(b.Actions) {
		return nil, fmt.Errorf("invalid business action")
	}
	a := b.Actions[actionIndex]
	if a.Kind != "reply" || a.ID != actionID || a.Label == "" {
		return nil, fmt.Errorf("action is not a reply")
	}
	quoted := proto.Clone(&original).(*waE2E.Message)
	quoted.MessageContextInfo = nil
	if buttons := quoted.GetButtonsMessage(); buttons != nil {
		buttons.ContextInfo = nil
	}
	if template := quoted.GetTemplateMessage(); template != nil {
		template.ContextInfo = nil
		if interactive := template.GetInteractiveMessageTemplate(); interactive != nil {
			interactive.ContextInfo = nil
		}
	}
	if list := quoted.GetListMessage(); list != nil {
		list.ContextInfo = nil
	}
	if interactive := quoted.GetInteractiveMessage(); interactive != nil {
		interactive.ContextInfo = nil
	}
	ctx := &waE2E.ContextInfo{StanzaID: proto.String(id), QuotedMessage: quoted}
	if jid, err := types.ParseJID(sender); err == nil && jid.User != "" {
		ctx.Participant = proto.String(jid.ToNonAD().String())
	}
	switch b.Kind {
	case "buttons":
		return &waE2E.Message{ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{SelectedButtonID: proto.String(a.ID), Response: &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: a.Label}, Type: waE2E.ButtonsResponseMessage_DISPLAY_TEXT.Enum(), ContextInfo: ctx}}, nil
	case "template":
		return &waE2E.Message{TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{SelectedID: proto.String(a.ID), SelectedDisplayText: proto.String(a.Label), SelectedIndex: proto.Uint32(a.Index), ContextInfo: ctx}}, nil
	case "list":
		return &waE2E.Message{ListResponseMessage: &waE2E.ListResponseMessage{Title: proto.String(a.Label), ListType: waE2E.ListResponseMessage_SINGLE_SELECT.Enum(), SingleSelectReply: &waE2E.ListResponseMessage_SingleSelectReply{SelectedRowID: proto.String(a.ID)}, Description: proto.String(a.Description), ContextInfo: ctx}}, nil
	case "interactive":
		name := "quick_reply"
		values := map[string]string{"id": a.ID, "display_text": a.Label}
		if a.Value == "single_select" {
			name = "single_select"
			values = map[string]string{"id": a.ID, "title": a.Label, "description": a.Description}
		}
		params, _ := json.Marshal(values)
		return &waE2E.Message{InteractiveResponseMessage: &waE2E.InteractiveResponseMessage{Body: &waE2E.InteractiveResponseMessage_Body{Text: proto.String(a.Label), Format: waE2E.InteractiveResponseMessage_Body_EXTENSIONS_1.Enum()}, InteractiveResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage_{NativeFlowResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage{Name: proto.String(name), ParamsJSON: proto.String(string(params)), Version: proto.Int32(3)}}, ContextInfo: ctx}}, nil
	}
	return nil, fmt.Errorf("unsupported business reply")
}

func businessHTML(b *BusinessMessage) string {
	var parts []string
	if title := strings.TrimSpace(b.Title); title != "" {
		parts = append(parts, markdown.MarkdownLinesToHTML(title))
	}
	if b.Body != "" {
		parts = append(parts, b.Body)
	}
	if footer := strings.TrimSpace(b.Footer); footer != "" {
		parts = append(parts, markdown.MarkdownLinesToHTML(footer))
	}
	return strings.Join(parts, "")
}

// businessMedia exposes media headers to the existing download/cache pipeline.
func businessMedia(msg *waE2E.Message) *waE2E.Message {
	if m := msg.GetButtonsMessage(); m != nil {
		return &waE2E.Message{ImageMessage: m.GetImageMessage(), VideoMessage: m.GetVideoMessage(), DocumentMessage: m.GetDocumentMessage()}
	}
	if t := msg.GetTemplateMessage(); t != nil {
		if interactive := t.GetInteractiveMessageTemplate(); interactive != nil {
			return businessMedia(&waE2E.Message{InteractiveMessage: interactive})
		}
		m := t.GetHydratedTemplate()
		if m == nil {
			m = t.GetHydratedFourRowTemplate()
		}
		return &waE2E.Message{ImageMessage: m.GetImageMessage(), VideoMessage: m.GetVideoMessage(), DocumentMessage: m.GetDocumentMessage()}
	}
	if m := msg.GetInteractiveMessage(); m != nil {
		h := m.GetHeader()
		return &waE2E.Message{ImageMessage: h.GetImageMessage(), VideoMessage: h.GetVideoMessage(), DocumentMessage: h.GetDocumentMessage()}
	}
	return nil
}

func businessContext(msg *waE2E.Message) *waE2E.ContextInfo {
	switch {
	case msg.GetButtonsMessage() != nil:
		return msg.GetButtonsMessage().GetContextInfo()
	case msg.GetTemplateMessage() != nil:
		return msg.GetTemplateMessage().GetContextInfo()
	case msg.GetListMessage() != nil:
		return msg.GetListMessage().GetContextInfo()
	case msg.GetInteractiveMessage() != nil:
		return msg.GetInteractiveMessage().GetContextInfo()
	case msg.GetButtonsResponseMessage() != nil:
		return msg.GetButtonsResponseMessage().GetContextInfo()
	case msg.GetTemplateButtonReplyMessage() != nil:
		return msg.GetTemplateButtonReplyMessage().GetContextInfo()
	case msg.GetListResponseMessage() != nil:
		return msg.GetListResponseMessage().GetContextInfo()
	case msg.GetInteractiveResponseMessage() != nil:
		return msg.GetInteractiveResponseMessage().GetContextInfo()
	}
	return nil
}
