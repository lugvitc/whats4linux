package fake

import (
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// Scenario "business": the default fixtures plus a chat with a business
// (BusinessChatID) holding one card of every format, our own card, a
// revoked and an edited card, and a second business chat. The cards are
// exported (BusinessFixtures) so the real backend's tests can seed the
// same rows and run the same reply table (BusinessReplyCases).
const (
	BusinessChatID      = "919800070001@s.whatsapp.net" // Acme Store: every card format
	BusinessOtherChatID = "919800070002@s.whatsapp.net" // Bistro: a second business chat

	BizMsgPlain     = "biz-plain"    // plain text from the business
	BizMsgButtons   = "biz-buttons"  // buttons: replies "yes", "no"
	BizMsgTemplate  = "biz-template" // template: URL, quick reply "confirm" (index 1), call
	BizMsgList      = "biz-list"     // list: 3 rows in 2 sections
	BizMsgNative    = "biz-native"   // interactive with a header image: quick reply, menu, URL, call, copy, unsupported
	BizMsgNoBody    = "biz-nobody"   // template this client cannot read (one unsupported action)
	BizMsgOwn       = "biz-own"      // our own card (cannot be answered)
	BizMsgRevoked   = "biz-revoked"  // a card deleted for everyone (no card left)
	BizMsgEdited    = "biz-edited"   // a card edited to plain text (no card left)
	BizMsgOtherChat = "biz-other"    // plain text in BusinessOtherChatID
	bizShopURL      = "https://acme.example/shop"
	bizBookingURL   = "https://acme.example/booking?ref=wa&lang=en"
	bizPhone        = "+1 555 0100"
)

// BusinessFixture is one message of the business scenario: Msg as first
// received (Card set for cards), then revoked (Revoke) or edited to
// EditText ("" = not edited).
type BusinessFixture struct {
	Msg      model.Message
	Revoke   bool
	EditText string
}

// BusinessFixtures returns the business scenario's messages (both chats),
// oldest first, timed before now. Texts are what the real backend stores
// for such cards: the title as a bold first line, then the body.
func BusinessFixtures(now time.Time) []BusinessFixture {
	now = now.Truncate(time.Second)
	acme := person{BusinessChatID, "Acme Store"}
	bistro := person{BusinessOtherChatID, "Bistro Verde"}
	at := func(age time.Duration) time.Time { return now.Add(-age) }
	card := func(id string, p person, chat string, age time.Duration, title, body string, c model.BusinessCard) model.Message {
		m := model.Message{ID: id, ChatID: chat, SenderID: p.jid, SenderName: p.name, FromMe: p.jid == selfJID,
			At: at(age), Kind: model.KindText, Status: model.StatusRead}
		c.Title = title
		m.Text, m.Entities = bizCardText(title, body)
		m.Card = &c
		return m
	}
	plain := func(id string, p person, chat string, age time.Duration, markup string) model.Message {
		m := model.Message{ID: id, ChatID: chat, SenderID: p.jid, SenderName: p.name, FromMe: p.jid == selfJID,
			At: at(age), Kind: model.KindText, Status: model.StatusRead}
		m.Text, m.Entities = textfmt.Parse(markup, nil)
		return m
	}
	reply := func(label, id string) model.CardAction {
		return model.CardAction{Kind: model.ActionReply, Label: label, ID: id}
	}
	native := card(BizMsgNative, acme, BusinessChatID, 3*hour, "New arrivals 👕", "Pick a size and we'll hold one for you.",
		model.BusinessCard{Format: model.CardInteractive, Footer: "Acme Store · Reply STOP to opt out", Actions: []model.CardAction{
			{Kind: model.ActionReply, Label: "Talk to an agent", ID: "talk", Flow: model.FlowQuickReply},
			{Kind: model.ActionReply, Label: "Small", ID: "size-s", Section: "Sizes", Flow: model.FlowSingleSelect},
			{Kind: model.ActionReply, Label: "Medium", ID: "size-m", Description: "Most popular", Section: "Sizes", Flow: model.FlowSingleSelect},
			{Kind: model.ActionURL, Label: "Open shop", Value: bizShopURL},
			{Kind: model.ActionCall, Label: "Call us", Value: bizPhone},
			{Kind: model.ActionCopy, Label: "Copy code", Value: "SAVE10"},
			{Kind: model.ActionUnsupported, Label: "Share location"},
		}})
	native.Kind = model.KindImage
	own := card(BizMsgOwn, me, BusinessChatID, 5*mins, "", "Do you want the newsletter?",
		model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{reply("Sure", "own-yes")}})
	own.Status = model.StatusDelivered
	return []BusinessFixture{
		{Msg: plain(BizMsgPlain, acme, BusinessChatID, 9*hour, "Hi! Thanks for contacting *Acme Store* 👋")},
		{Msg: card(BizMsgButtons, acme, BusinessChatID, 8*hour, "Order #4512", "Your order has shipped 📦\nDo you want delivery updates?",
			model.BusinessCard{Format: model.CardButtons, Footer: "Acme Store", Actions: []model.CardAction{
				reply("Yes, please", "yes"), reply("No thanks", "no"),
			}})},
		{Msg: card(BizMsgTemplate, acme, BusinessChatID, 7*hour, "Appointment", "Your fitting is on *Monday* at 10:00.",
			model.BusinessCard{Format: model.CardTemplate, Footer: "Reply to confirm", Actions: []model.CardAction{
				{Kind: model.ActionURL, Label: "Manage booking", Value: bizBookingURL},
				{Kind: model.ActionReply, Label: "Confirm", ID: "confirm", Index: 1},
				{Kind: model.ActionCall, Label: "Call the store", Value: bizPhone, Index: 2},
			}})},
		{Msg: card(BizMsgList, acme, BusinessChatID, 6*hour, "Choose a plan", "Pick the membership that suits you.",
			model.BusinessCard{Format: model.CardList, Footer: "Prices include tax", Actions: []model.CardAction{
				{Kind: model.ActionReply, Label: "Monthly", ID: "plan-monthly", Description: "Billed every month", Section: "Plans"},
				{Kind: model.ActionReply, Label: "Annual", ID: "plan-annual", Description: "Save 20%", Section: "Plans"},
				{Kind: model.ActionReply, Label: "Talk to sales", ID: "sales", Section: "Help"},
			}})},
		{Msg: card(BizMsgRevoked, acme, BusinessChatID, 5*hour, "Flash sale", "Ends tonight!",
			model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{reply("Show me", "show")}}), Revoke: true},
		{Msg: card(BizMsgEdited, acme, BusinessChatID, 4*hour, "Survey", "How did we do?",
			model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{reply("Great", "great")}}),
			EditText: "Thanks for your feedback!"},
		{Msg: native},
		{Msg: card(BizMsgNoBody, acme, BusinessChatID, 2*hour, "", bizNoBodyText,
			model.BusinessCard{Format: model.CardTemplate, Actions: []model.CardAction{{Kind: model.ActionUnsupported, Label: "Business template"}}})},
		{Msg: own},
		{Msg: plain(BizMsgOtherChat, bistro, BusinessOtherChatID, 26*hour, "Your table for two is booked 🍝")},
	}
}

// bizNoBodyText is the text the backend stores for a template it cannot
// read (backend.templateFallback).
const bizNoBodyText = "Open this business message on your phone."

// bizCardText is the stored text of a card: the title (bold) on the first
// line, then the body (markup).
func bizCardText(title, body string) (string, []model.Entity) {
	text, ents := textfmt.Parse(body, nil)
	if strings.TrimSpace(title) == "" {
		return text, ents
	}
	out := []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: len(title)}}
	for _, e := range ents {
		e.Offset += len(title) + 1
		out = append(out, e)
	}
	return title + "\n" + text, out
}

// applied is f's message after its revoke or edit, as stored.
func (f BusinessFixture) applied() model.Message {
	m := f.Msg
	switch {
	case f.Revoke:
		m.Deleted, m.Kind, m.Text, m.Entities, m.Card = true, model.KindDeleted, "", nil, nil
	case f.EditText != "":
		m.Edited, m.Card = true, nil
		m.Text, m.Entities = textfmt.Parse(f.EditText, nil)
	}
	return m
}

// The scenario registers itself (no edit of the shared tables).
func init() {
	scenarioNames = append(scenarioNames, "business")
	milestoneFixtures["business"] = addBusiness
}

func addBusiness(f *fx) {
	byChat := map[string][]model.Message{}
	for _, bf := range BusinessFixtures(f.now) {
		m := bf.applied()
		if m.ID == BizMsgNative {
			md, file := f.image("biz-native-header", 640, 480, 7, model.MediaRemote)
			f.attach(m.ChatID, &m, md, file)
		}
		byChat[m.ChatID] = append(byChat[m.ChatID], m)
	}
	f.chat(model.Chat{ID: BusinessChatID, Name: "Acme Store 🛍️", Unread: 3}, byChat[BusinessChatID])
	f.chat(model.Chat{ID: BusinessOtherChatID, Name: "Bistro Verde"}, byChat[BusinessOtherChatID])
	f.sc.x.names[BusinessChatID] = "Acme Store 🛍️"
	f.sc.x.names[BusinessOtherChatID] = "Bistro Verde"
}
