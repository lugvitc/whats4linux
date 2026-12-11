package store

import (
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestBusinessPersistenceReplyAndRevoke(t *testing.T) {
	ms := newTestMessageStore(t)
	chat := types.NewJID("12345", types.DefaultUserServer)
	info := &types.MessageInfo{ID: "business-test", Timestamp: time.Now(), MessageSource: types.MessageSource{Chat: chat, Sender: chat}}
	original := &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("Choose"), Description: proto.String("*Offer* https://example.com"), Sections: []*waE2E.ListMessage_Section{{Title: proto.String("Plans"), Rows: []*waE2E.ListMessage_Row{{RowID: proto.String("plan-42"), Title: proto.String("Annual")}}}}}}
	if err := ms.InsertMessage(info, original, ""); err != nil {
		t.Fatal(err)
	}
	got, err := ms.GetDecodedMessage(chat.String(), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Business == nil || !strings.Contains(got.Business.Body, "<b>Offer</b>") || len(got.Business.Actions) != 1 {
		t.Fatalf("bad card: %+v", got.Business)
	}
	page, err := ms.GetDecodedMessagesPaged(chat.String(), 0, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].Business == nil {
		t.Fatal("card lost during pagination")
	}
	reply, err := ms.BuildBusinessReply(chat.String(), info.ID, 0, "plan-42")
	if err != nil {
		t.Fatal(err)
	}
	if reply.GetListResponseMessage().GetSingleSelectReply().GetSelectedRowID() != "plan-42" || reply.GetListResponseMessage().GetContextInfo().GetStanzaID() != info.ID {
		t.Fatal("reply lost original option ID or context")
	}
	if _, err := ms.BuildBusinessReply("other@s.whatsapp.net", info.ID, 0, "plan-42"); err == nil {
		t.Fatal("accepted wrong chat")
	}
	if _, err := ms.BuildBusinessReply(chat.String(), info.ID, 7, "plan-42"); err == nil {
		t.Fatal("accepted missing option")
	}
	if err := ms.MarkMessageDeleted(info.ID); err != nil {
		t.Fatal(err)
	}
	got, err = ms.GetDecodedMessage(chat.String(), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Business != nil {
		t.Fatal("revoked card remains visible")
	}
	if _, err := ms.BuildBusinessReply(chat.String(), info.ID, 0, "plan-42"); err == nil {
		t.Fatal("replied to revoked card")
	}
}

func TestBusinessTemplateActions(t *testing.T) {
	m := &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{HydratedContentText: proto.String("<script>unsafe</script>"), HydratedButtons: []*waE2E.HydratedTemplateButton{
		{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: proto.String("Unsafe"), URL: proto.String("javascript:alert(1)")}}},
		{HydratedButton: &waE2E.HydratedTemplateButton_QuickReplyButton{QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{DisplayText: proto.String("Yes"), ID: proto.String("yes-id")}}, Index: proto.Uint32(2)},
	}}}}
	b := DecodeBusinessMessage(m)
	if b.Actions[0].Kind != "unsupported" || b.Actions[1].ID != "yes-id" || b.Actions[1].Index != 2 {
		t.Fatalf("bad actions: %+v", b.Actions)
	}
	if strings.Contains(b.Body, "<script>") {
		t.Fatal("unescaped HTML")
	}
	wrapped := &waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{Message: m}}
	if DecodeBusinessMessage(wrapped) == nil {
		t.Fatal("wrapped business message ignored")
	}
}

func TestBusinessMediaAndNativeReply(t *testing.T) {
	ms := newTestMessageStore(t)
	chat := types.NewJID("12345", types.DefaultUserServer)
	original := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body:               &waE2E.InteractiveMessage_Body{Text: proto.String("Choose a plan")},
		ContextInfo:        &waE2E.ContextInfo{StanzaID: proto.String("prior-quote")},
		Header:             &waE2E.InteractiveMessage_Header{Media: &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: &waE2E.ImageMessage{URL: proto.String("https://example.com/image"), Width: proto.Uint32(640), Height: proto.Uint32(480)}}},
		InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{{Name: proto.String("single_select"), ButtonParamsJSON: proto.String(`{"sections":[{"title":"Plans","rows":[{"id":"annual","title":"Annual"}]}]}`)}}}},
	}}
	original.MessageContextInfo = &waE2E.MessageContextInfo{}
	info := &types.MessageInfo{ID: "native-test", Timestamp: time.Now(), MessageSource: types.MessageSource{Chat: chat, Sender: chat}}
	if err := ms.InsertMessage(info, original, ""); err != nil {
		t.Fatal(err)
	}
	got, err := ms.GetDecodedMessage(chat.String(), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content.ImageMessage == nil || got.Content.ImageMessage.Width != 640 {
		t.Fatal("business image header lost")
	}
	reply, err := ms.BuildBusinessReply(chat.String(), info.ID, 0, "annual")
	if err != nil {
		t.Fatal(err)
	}
	flow := reply.GetInteractiveResponseMessage().GetNativeFlowResponseMessage()
	if flow.GetName() != "single_select" || !strings.Contains(flow.GetParamsJSON(), `"id":"annual"`) {
		t.Fatalf("wrong native response: %v", flow)
	}
	quote := reply.GetInteractiveResponseMessage().GetContextInfo().GetQuotedMessage()
	if quote.GetMessageContextInfo() != nil || quote.GetInteractiveMessage().GetContextInfo() != nil {
		t.Fatal("business reply leaked the original message context")
	}
	if err := ms.UpdateMessageContent(info.ID, chat.String(), chat.String(), &waE2E.Message{Conversation: proto.String("Updated")}, "<p>Updated</p>"); err != nil {
		t.Fatal(err)
	}
	got, err = ms.GetDecodedMessage(chat.String(), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Business != nil {
		t.Fatal("edit retained obsolete actions")
	}
}

func TestBusinessEditRequiresOriginalChatAndSender(t *testing.T) {
	ms := newTestMessageStore(t)
	chat := types.NewJID("12345", types.DefaultUserServer)
	sender := types.NewJID("67890", types.DefaultUserServer)
	info := &types.MessageInfo{ID: "victim-msg", Timestamp: time.Now(), MessageSource: types.MessageSource{Chat: chat, Sender: sender}}
	if err := ms.InsertMessage(info, &waE2E.Message{Conversation: proto.String("Original")}, ""); err != nil {
		t.Fatal(err)
	}
	card := &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("Confirm"), Buttons: []*waE2E.ButtonsMessage_Button{{ButtonID: proto.String("confirm"), Type: waE2E.ButtonsMessage_Button_RESPONSE.Enum(), ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String("Confirm")}}}}}
	for _, identity := range [][2]string{{"other@g.us", sender.String()}, {chat.String(), "attacker@s.whatsapp.net"}} {
		if err := ms.UpdateMessageContent(info.ID, identity[0], identity[1], card, ""); err == nil {
			t.Fatalf("edit accepted from %v", identity)
		}
	}
	if err := ms.UpdateMessageContent(info.ID, chat.String(), sender.String(), card, ""); err != nil {
		t.Fatal(err)
	}
	got, err := ms.GetDecodedMessage(chat.String(), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Business != nil {
		t.Fatal("edit attached business actions to a plain message")
	}
}
