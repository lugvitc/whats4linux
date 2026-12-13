package backend

import (
	"encoding/json"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// Business message cards: buttons, list, template and interactive
// (native flow) messages become a message whose text is the card's title
// (bold first line) and body, whose media is the card's header image,
// video or document, and a model.BusinessCard with the footer and the
// actions (saved to business_cards next to the message). Everything is
// untrusted: actions are checked by model.SanitizeCard, text is plain text
// plus entities. Only field names are ever logged.

// templateFallback is the text of a template card this client cannot read
// (no hydrated content).
const templateFallback = "Open this business message on your phone."

// maxFlowParams bounds the native flow button parameters decoded (bytes);
// larger ones make the button unsupported.
const maxFlowParams = 64 << 10

// cardContent is a decoded business card.
type cardContent struct {
	title, body string // title: plain line (cut to model.MaxCardField); body: WhatsApp markup
	card        model.BusinessCard
	ci          *waE2E.ContextInfo
	header      headerMedia
}

// headerMedia is a card's header attachment; at most one is set.
type headerMedia struct {
	image *waE2E.ImageMessage
	video *waE2E.VideoMessage
	doc   *waE2E.DocumentMessage
}

func (h headerMedia) empty() bool { return h.image == nil && h.video == nil && h.doc == nil }

// businessCard decodes msg (unwrapped content) when it is a business card
// with something to show: a title, body, footer, header media or actions.
func businessCard(msg *waE2E.Message) (cardContent, bool) {
	var cc cardContent
	switch {
	case msg.GetButtonsMessage() != nil:
		cc = buttonsCard(msg.GetButtonsMessage())
	case msg.GetListMessage() != nil:
		cc = listCard(msg.GetListMessage())
	case msg.GetTemplateMessage() != nil:
		cc = templateCard(msg.GetTemplateMessage())
	case msg.GetInteractiveMessage() != nil:
		cc = interactiveCard(msg.GetInteractiveMessage())
	default:
		return cardContent{}, false
	}
	cc.card = model.SanitizeCard(cc.card)
	cc.title = cc.card.Title
	if cc.title == "" && strings.TrimSpace(cc.body) == "" && cc.card.Footer == "" && cc.header.empty() && len(cc.card.Actions) == 0 {
		return cardContent{}, false
	}
	return cc, true
}

func buttonsCard(bm *waE2E.ButtonsMessage) cardContent {
	cc := cardContent{body: bm.GetContentText(), ci: bm.GetContextInfo(),
		header: headerMedia{image: bm.GetImageMessage(), video: bm.GetVideoMessage(), doc: bm.GetDocumentMessage()}}
	cc.card = model.BusinessCard{Format: model.CardButtons, Title: bm.GetText(), Footer: bm.GetFooterText()}
	for _, b := range bm.GetButtons() {
		if len(cc.card.Actions) >= model.MaxCardActions {
			break
		}
		a := model.CardAction{Kind: model.ActionUnsupported, Label: b.GetButtonText().GetDisplayText()}
		switch b.GetType() {
		case waE2E.ButtonsMessage_Button_RESPONSE:
			a.Kind, a.ID = model.ActionReply, b.GetButtonID()
		case waE2E.ButtonsMessage_Button_NATIVE_FLOW:
			// Links, calls and codes work; a native flow reply has no
			// buttons response to send.
			info := b.GetNativeFlowInfo()
			fa := flowActions(info.GetName(), info.GetParamsJSON())
			label := cmpOr(a.Label, fa[0].Label)
			if len(fa) == 1 && fa[0].Kind != model.ActionReply {
				a = fa[0]
			}
			a.Label = cmpOr(a.Label, label)
		}
		cc.card.Actions = append(cc.card.Actions, a)
	}
	return cc
}

func listCard(lm *waE2E.ListMessage) cardContent {
	cc := cardContent{body: lm.GetDescription(), ci: lm.GetContextInfo()}
	cc.card = model.BusinessCard{Format: model.CardList, Title: lm.GetTitle(), Footer: lm.GetFooterText()}
	if lm.GetListType() == waE2E.ListMessage_PRODUCT_LIST {
		cc.card.Actions = []model.CardAction{{Kind: model.ActionUnsupported, Label: lm.GetButtonText()}}
		return cc
	}
	for _, s := range lm.GetSections() {
		for _, r := range s.GetRows() {
			if len(cc.card.Actions) >= model.MaxCardActions {
				return cc
			}
			cc.card.Actions = append(cc.card.Actions, model.CardAction{Kind: model.ActionReply, ID: r.GetRowID(),
				Label: r.GetTitle(), Description: r.GetDescription(), Section: s.GetTitle()})
		}
	}
	return cc
}

func templateCard(tm *waE2E.TemplateMessage) cardContent {
	if im := tm.GetInteractiveMessageTemplate(); im != nil {
		cc := interactiveCard(im)
		if cc.ci == nil {
			cc.ci = tm.GetContextInfo()
		}
		return cc
	}
	h := tm.GetHydratedTemplate()
	if h == nil {
		h = tm.GetHydratedFourRowTemplate()
	}
	cc := cardContent{body: h.GetHydratedContentText(), ci: tm.GetContextInfo(),
		header: headerMedia{image: h.GetImageMessage(), video: h.GetVideoMessage(), doc: h.GetDocumentMessage()}}
	cc.card = model.BusinessCard{Format: model.CardTemplate, Title: h.GetHydratedTitleText(), Footer: h.GetHydratedFooterText()}
	for _, b := range h.GetHydratedButtons() {
		if len(cc.card.Actions) >= model.MaxCardActions {
			break
		}
		a := model.CardAction{Kind: model.ActionUnsupported, Index: b.GetIndex()}
		switch {
		case b.GetQuickReplyButton() != nil:
			v := b.GetQuickReplyButton()
			a.Kind, a.Label, a.ID = model.ActionReply, v.GetDisplayText(), v.GetID()
		case b.GetUrlButton() != nil:
			v := b.GetUrlButton()
			a.Kind, a.Label, a.Value = model.ActionURL, v.GetDisplayText(), v.GetURL()
		case b.GetCallButton() != nil:
			v := b.GetCallButton()
			a.Kind, a.Label, a.Value = model.ActionCall, v.GetDisplayText(), v.GetPhoneNumber()
		}
		cc.card.Actions = append(cc.card.Actions, a)
	}
	if strings.TrimSpace(cc.body) == "" && cc.card.Title == "" && cc.header.empty() && len(cc.card.Actions) == 0 {
		// Nothing readable (an HSM four-row template, an empty one).
		cc.body = templateFallback
		cc.card.Actions = []model.CardAction{{Kind: model.ActionUnsupported, Label: "Business template"}}
	}
	return cc
}

func interactiveCard(im *waE2E.InteractiveMessage) cardContent {
	h := im.GetHeader()
	cc := cardContent{body: im.GetBody().GetText(), ci: im.GetContextInfo(),
		header: headerMedia{image: h.GetImageMessage(), video: h.GetVideoMessage(), doc: h.GetDocumentMessage()}}
	cc.card = model.BusinessCard{Format: model.CardInteractive, Title: h.GetTitle(), Footer: im.GetFooter().GetText()}
	flow := im.GetNativeFlowMessage()
	if flow == nil {
		// Shop, collection and carousel messages: open them on the phone.
		if strings.TrimSpace(cc.body) != "" || cc.card.Title != "" || cc.card.Footer != "" || !cc.header.empty() {
			cc.card.Actions = []model.CardAction{{Kind: model.ActionUnsupported}}
		}
		return cc
	}
	for _, b := range flow.GetButtons() {
		if len(cc.card.Actions) >= model.MaxCardActions {
			break
		}
		cc.card.Actions = append(cc.card.Actions, flowActions(b.GetName(), b.GetButtonParamsJSON())...)
	}
	return cc // SanitizeCard drops actions past model.MaxCardActions
}

// flowParams is the part of a native flow button's parameters (JSON) used
// here; unknown fields are ignored.
type flowParams struct {
	DisplayText string `json:"display_text"`
	ID          string `json:"id"`
	URL         string `json:"url"`
	Phone       string `json:"phone_number"`
	Code        string `json:"copy_code"`
	Title       string `json:"title"`
	Sections    []struct {
		Title string `json:"title"`
		Rows  []struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"rows"`
	} `json:"sections"`
}

// flowActions decodes one native flow button: one action, or one per row
// of a single_select menu (at most model.MaxCardActions). Unknown names,
// invalid or oversized JSON give one unsupported action (never an error).
func flowActions(name, params string) []model.CardAction {
	var p flowParams
	if params == "" || len(params) > maxFlowParams || json.Unmarshal([]byte(params), &p) != nil {
		return []model.CardAction{{Kind: model.ActionUnsupported}}
	}
	a := model.CardAction{Kind: model.ActionUnsupported, Label: p.DisplayText}
	switch name {
	case model.FlowQuickReply:
		a.Kind, a.ID, a.Flow = model.ActionReply, p.ID, model.FlowQuickReply
	case model.FlowSingleSelect:
		var rows []model.CardAction
		for _, s := range p.Sections {
			for _, r := range s.Rows {
				if len(rows) >= model.MaxCardActions {
					return rows
				}
				rows = append(rows, model.CardAction{Kind: model.ActionReply, ID: r.ID, Label: r.Title,
					Description: r.Description, Section: s.Title, Flow: model.FlowSingleSelect})
			}
		}
		if len(rows) > 0 {
			return rows
		}
		a.Label = cmpOr(p.Title, p.DisplayText)
	case "cta_url":
		a.Kind, a.Value = model.ActionURL, p.URL
	case "cta_call":
		a.Kind, a.Value = model.ActionCall, p.Phone
	case "cta_copy":
		a.Kind, a.Value = model.ActionCopy, p.Code
	}
	return []model.CardAction{a}
}

// cmpOr is the first non-empty string.
func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// fillCard fills c from a decoded card: text (bold title line, then the
// body), header media and kind, the card, and the reply/forward context.
func fillCard(c *converted, cc cardContent, canon func(types.JID) types.JID) {
	m := &c.msg
	switch h := cc.header; {
	case h.image != nil:
		m.Kind, c.media = model.KindImage, imageMedia(h.image)
	case h.video != nil:
		m.Kind, c.media = model.KindVideo, videoMedia(h.video)
	case h.doc != nil:
		m.Kind, m.FileName = model.KindDocument, validUTF8(h.doc.GetFileName())
		c.media = documentMedia(h.doc, m.FileName)
	}
	m.Text, m.Entities = cardText(cc.title, cc.body, cc.ci.GetMentionedJID())
	canonMentions(m.Entities, canon)
	applyContext(m, cc.ci, canon)
	card := cc.card
	c.card = &card
}

// cardText is the message text of a card: the title (markup parsed, bold
// as a whole) on the first line, then the body (markup).
func cardText(title, body string, mentions []string) (string, []model.Entity) {
	bodyText, bodyEnts := "", []model.Entity(nil)
	if strings.TrimSpace(body) != "" {
		bodyText, bodyEnts = textfmt.Parse(body, mentions)
	}
	if strings.TrimSpace(title) == "" {
		return bodyText, bodyEnts
	}
	titleText, titleEnts := textfmt.Parse(title, mentions)
	whole := model.Entity{Type: textfmt.Bold, Offset: 0, Length: len(titleText)}
	ents := []model.Entity{whole}
	for _, e := range titleEnts {
		if e != whole {
			ents = append(ents, e)
		}
	}
	text := titleText
	if bodyText != "" {
		shift := len(titleText) + 1
		text += "\n" + bodyText
		for _, e := range bodyEnts {
			e.Offset += shift
			ents = append(ents, e)
		}
	}
	return text, ents
}
