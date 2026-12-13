package backend

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// convertCard converts msg from dm and fails unless it is a saved card.
func convertCard(t *testing.T, msg *waE2E.Message) converted {
	t.Helper()
	c := convert(info(dm, dm, false), msg, testCanon)
	if c.op != opSave || c.card == nil {
		t.Fatalf("op %d card %v (kind %d text %q)", c.op, c.card, c.msg.Kind, c.msg.Text)
	}
	checkEntities(t, c.msg)
	return c
}

// checkEntities asserts every entity lies inside the text on rune bounds.
func checkEntities(t *testing.T, m model.Message) {
	t.Helper()
	for _, e := range m.Entities {
		if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(m.Text) ||
			!utf8.RuneStart(m.Text[e.Offset]) || (e.Offset+e.Length < len(m.Text) && !utf8.RuneStart(m.Text[e.Offset+e.Length])) {
			t.Fatalf("entity %+v outside %q", e, m.Text)
		}
	}
}

func kinds(c *model.BusinessCard) []model.CardActionKind {
	out := make([]model.CardActionKind, len(c.Actions))
	for i, a := range c.Actions {
		out[i] = a.Kind
	}
	return out
}

func replyButton(id, label string) *waE2E.ButtonsMessage_Button {
	return &waE2E.ButtonsMessage_Button{ButtonID: proto.String(id), Type: waE2E.ButtonsMessage_Button_RESPONSE.Enum(),
		ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String(label)}}
}

func flowButton(name, params string) *waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton {
	return &waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{Name: proto.String(name), ButtonParamsJSON: proto.String(params)}
}

func nativeFlow(buttons ...*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton) *waE2E.InteractiveMessage_NativeFlowMessage_ {
	return &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{Buttons: buttons}}
}

func TestConvertButtonsCard(t *testing.T) {
	c := convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
		Header:      &waE2E.ButtonsMessage_Text{Text: "Order _#42_"},
		ContentText: proto.String("Your *order* shipped <script>x</script> https://example.com/t?a=1&b=2"),
		FooterText:  proto.String("Acme Ltd"),
		Buttons: []*waE2E.ButtonsMessage_Button{
			replyButton("track", "Track"),
			{ButtonID: proto.String("x"), ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String("Odd")}}, // type unknown
			{Type: waE2E.ButtonsMessage_Button_NATIVE_FLOW.Enum(), NativeFlowInfo: &waE2E.ButtonsMessage_Button_NativeFlowInfo{
				Name: proto.String("cta_url"), ParamsJSON: proto.String(`{"display_text":"Site","url":"https://acme.example"}`)}},
			{Type: waE2E.ButtonsMessage_Button_NATIVE_FLOW.Enum(), NativeFlowInfo: &waE2E.ButtonsMessage_Button_NativeFlowInfo{
				Name: proto.String("quick_reply"), ParamsJSON: proto.String(`{"display_text":"Quick","id":"q"}`)}},
			replyButton("", "No ID"),
			{Type: waE2E.ButtonsMessage_Button_NATIVE_FLOW.Enum(), ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String("Shop")},
				NativeFlowInfo: &waE2E.ButtonsMessage_Button_NativeFlowInfo{Name: proto.String("cta_url"), ParamsJSON: proto.String(`{bad`)}},
		},
	}})
	m := c.msg
	title := "Order _#42_" // plain text: markers kept
	wantText := title + "\nYour order shipped <script>x</script> https://example.com/t?a=1&b=2"
	if m.Kind != model.KindText || m.Text != wantText {
		t.Fatalf("kind %d text %q", m.Kind, m.Text)
	}
	if m.Entities[0] != ent(textfmt.Bold, 0, len(title), "") {
		t.Fatalf("title is not bold first: %+v", m.Entities)
	}
	var italic, bold, url bool
	for _, e := range m.Entities[1:] {
		switch {
		case e.Type == textfmt.Italic:
			italic = true
		case e.Type == textfmt.Bold && m.Text[e.Offset:e.Offset+e.Length] == "order":
			bold = true
		case e.Type == textfmt.URL && e.Data == "https://example.com/t?a=1&b=2":
			url = true
		}
	}
	if italic || !bold || !url {
		t.Fatalf("body markup lost or title parsed (italic %v bold %v url %v): %+v", italic, bold, url, m.Entities)
	}
	card := c.card
	if card.Format != model.CardButtons || card.Footer != "Acme Ltd" || card.Title != "Order _#42_" {
		t.Fatalf("card %+v", card)
	}
	want := []model.CardActionKind{model.ActionReply, model.ActionUnsupported, model.ActionURL, model.ActionUnsupported, model.ActionUnsupported,
		model.ActionUnsupported}
	if !reflect.DeepEqual(kinds(card), want) {
		t.Fatalf("kinds %v", kinds(card))
	}
	if card.Actions[5].Label != "Shop" {
		t.Fatalf("bad native flow JSON lost the button text: %+v", card.Actions[5])
	}
	if a := card.Actions[0]; a.ID != "track" || a.Label != "Track" || a.Flow != "" {
		t.Fatalf("reply %+v", a)
	}
	if card.Actions[2].Value != "https://acme.example" || card.Actions[3].Label != "Quick" || card.Actions[1].Label != "Odd" {
		t.Fatalf("actions %+v", card.Actions)
	}
	if c.media != nil || c.preview != nil {
		t.Fatal("no header media expected")
	}
}

// A card body only (no title) has no bold line; a footer-only card is a
// card with empty text.
func TestConvertCardTitleOptional(t *testing.T) {
	c := convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("*Hi*")}})
	if c.msg.Text != "Hi" || !reflect.DeepEqual(c.msg.Entities, []model.Entity{ent(textfmt.Bold, 0, 2, "")}) {
		t.Fatalf("%q %+v", c.msg.Text, c.msg.Entities)
	}
	c = convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{Header: &waE2E.ButtonsMessage_Text{Text: "*Menu*"}}})
	if c.msg.Text != "*Menu*" || len(c.msg.Entities) != 1 || c.msg.Entities[0] != ent(textfmt.Bold, 0, 6, "") {
		t.Fatalf("title markup parsed: %q %+v", c.msg.Text, c.msg.Entities)
	}
	c = convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{FooterText: proto.String("only foot")}})
	if c.msg.Text != "" || c.card.Footer != "only foot" || c.msg.Kind != model.KindText {
		t.Fatalf("%+v %+v", c.msg, c.card)
	}
	// Nothing to show at all stays unsupported.
	for _, m := range []*waE2E.Message{
		{ButtonsMessage: &waE2E.ButtonsMessage{}},
		{ListMessage: &waE2E.ListMessage{}},
		{InteractiveMessage: &waE2E.InteractiveMessage{}},
		{InteractiveMessage: &waE2E.InteractiveMessage{InteractiveMessage: nativeFlow()}},
	} {
		if c := convert(info(dm, dm, false), m, testCanon); c.msg.Kind != model.KindUnsupported || c.card != nil {
			t.Errorf("%v: kind %d card %v", m, c.msg.Kind, c.card)
		}
	}
}

func TestConvertTemplateFourRowAndInteractiveTemplate(t *testing.T) {
	ci := &waE2E.ContextInfo{StanzaID: proto.String("Q1"), Participant: proto.String("111@lid"), IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(3)}
	tpl := func(field string) *waE2E.TemplateMessage_HydratedFourRowTemplate {
		return &waE2E.TemplateMessage_HydratedFourRowTemplate{
			Title:               &waE2E.TemplateMessage_HydratedFourRowTemplate_HydratedTitleText{HydratedTitleText: "Hello " + field},
			HydratedContentText: proto.String("Body " + field),
			HydratedFooterText:  proto.String("Foot"),
			HydratedButtons: []*waE2E.HydratedTemplateButton{
				{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: proto.String("Unsafe"), URL: proto.String("javascript:alert(1)")}}},
				{HydratedButton: &waE2E.HydratedTemplateButton_QuickReplyButton{QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{DisplayText: proto.String("Yes"), ID: proto.String("yes-id")}}, Index: proto.Uint32(2)},
				{HydratedButton: &waE2E.HydratedTemplateButton_CallButton{CallButton: &waE2E.HydratedTemplateButton_HydratedCallButton{DisplayText: proto.String("Call us"), PhoneNumber: proto.String("+1 555 0100")}}, Index: proto.Uint32(3)},
				{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: proto.String("Site"), URL: proto.String("https://acme.example/x")}}},
				{Index: proto.Uint32(9)}, // unknown button
			},
		}
	}
	check := func(name string, c converted, field string) {
		t.Helper()
		if c.card.Format != model.CardTemplate || c.msg.Text != "Hello "+field+"\nBody "+field || c.card.Footer != "Foot" {
			t.Fatalf("%s: %q %+v", name, c.msg.Text, c.card)
		}
		want := []model.CardActionKind{model.ActionUnsupported, model.ActionReply, model.ActionCall, model.ActionURL, model.ActionUnsupported}
		if !reflect.DeepEqual(kinds(c.card), want) {
			t.Fatalf("%s: kinds %v", name, kinds(c.card))
		}
		if a := c.card.Actions[1]; a.ID != "yes-id" || a.Index != 2 || a.Label != "Yes" {
			t.Fatalf("%s: reply %+v", name, a)
		}
		if a := c.card.Actions[2]; a.Value != "+1 555 0100" || a.Index != 3 {
			t.Fatalf("%s: call %+v", name, a)
		}
		if a := c.card.Actions[0]; a.Value != "" || a.Label != "Unsafe" {
			t.Fatalf("%s: unsafe URL kept: %+v", name, a)
		}
	}
	// The hydrated template field wins over the four-row format.
	c := convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{
		HydratedTemplate: tpl("h"), ContextInfo: ci,
		Format: &waE2E.TemplateMessage_HydratedFourRowTemplate_{HydratedFourRowTemplate: tpl("f")},
	}})
	check("hydrated", c, "h")
	if c.msg.ReplyToID != "Q1" || c.msg.ReplyToSender != "999@s.whatsapp.net" || c.msg.ForwardingScore != 3 {
		t.Fatalf("context %+v", c.msg)
	}
	check("four-row", convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{
		Format: &waE2E.TemplateMessage_HydratedFourRowTemplate_{HydratedFourRowTemplate: tpl("f")},
	}}), "f")

	// A template wrapping an interactive message is an interactive card;
	// its own context wins, the template's is the fallback.
	inner := &waE2E.InteractiveMessage{
		Body:               &waE2E.InteractiveMessage_Body{Text: proto.String("Pick")},
		InteractiveMessage: nativeFlow(flowButton("quick_reply", `{"display_text":"Go","id":"go"}`)),
	}
	c = convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{ContextInfo: ci,
		Format: &waE2E.TemplateMessage_InteractiveMessageTemplate{InteractiveMessageTemplate: inner}}})
	if c.card.Format != model.CardInteractive || c.msg.Text != "Pick" || c.card.Actions[0].Flow != model.FlowQuickReply || c.msg.ReplyToID != "Q1" {
		t.Fatalf("interactive template %+v %+v", c.msg, c.card)
	}
	inner.ContextInfo = &waE2E.ContextInfo{StanzaID: proto.String("Q2")}
	c = convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{ContextInfo: ci,
		Format: &waE2E.TemplateMessage_InteractiveMessageTemplate{InteractiveMessageTemplate: inner}}})
	if c.msg.ReplyToID != "Q2" {
		t.Fatalf("inner context lost: %q", c.msg.ReplyToID)
	}
}

func TestConvertTemplateNoBody(t *testing.T) {
	for name, tm := range map[string]*waE2E.TemplateMessage{
		"empty": {},
		"four-row (HSM)": {Format: &waE2E.TemplateMessage_FourRowTemplate_{FourRowTemplate: &waE2E.TemplateMessage_FourRowTemplate{
			Content: &waE2E.HighlyStructuredMessage{Namespace: proto.String("ns")}}}},
		"hydrated empty": {HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{}},
	} {
		c := convertCard(t, &waE2E.Message{TemplateMessage: tm})
		if c.msg.Text != templateFallback || c.card.Format != model.CardTemplate ||
			!reflect.DeepEqual(c.card.Actions, []model.CardAction{{Kind: model.ActionUnsupported, Label: "Business template"}}) {
			t.Errorf("%s: %q %+v", name, c.msg.Text, c.card)
		}
	}
}

func TestConvertListSections(t *testing.T) {
	c := convertCard(t, &waE2E.Message{ListMessage: &waE2E.ListMessage{
		Title: proto.String("Choose"), Description: proto.String("*Offer* https://example.com"), FooterText: proto.String("Plans footer"),
		ButtonText: proto.String("View plans"),
		Sections: []*waE2E.ListMessage_Section{
			{Title: proto.String("Plans"), Rows: []*waE2E.ListMessage_Row{
				{RowID: proto.String("plan-42"), Title: proto.String("Annual"), Description: proto.String("save 20%")},
				{RowID: proto.String("plan-1"), Title: proto.String("Monthly")},
			}},
			{Rows: []*waE2E.ListMessage_Row{{RowID: proto.String("help"), Title: proto.String("Talk to us")}, {Title: proto.String("No ID")}}},
		},
	}})
	if c.card.Format != model.CardList || c.card.Footer != "Plans footer" || c.msg.Text != "Choose\nOffer https://example.com" {
		t.Fatalf("%q %+v", c.msg.Text, c.card)
	}
	want := []model.CardAction{
		{Kind: model.ActionReply, Label: "Annual", ID: "plan-42", Description: "save 20%", Section: "Plans"},
		{Kind: model.ActionReply, Label: "Monthly", ID: "plan-1", Section: "Plans"},
		{Kind: model.ActionReply, Label: "Talk to us", ID: "help"},
		{Kind: model.ActionUnsupported, Label: "No ID"},
	}
	if !reflect.DeepEqual(c.card.Actions, want) {
		t.Fatalf("actions %+v", c.card.Actions)
	}
	// A product list has no rows to choose here.
	c = convertCard(t, &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("Shop"), ListType: waE2E.ListMessage_PRODUCT_LIST.Enum()}})
	if !reflect.DeepEqual(kinds(c.card), []model.CardActionKind{model.ActionUnsupported}) {
		t.Fatalf("product list %+v", c.card)
	}
}

func TestConvertNativeFlowButtons(t *testing.T) {
	c := convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Header: &waE2E.InteractiveMessage_Header{Title: proto.String("Menu")},
		Body:   &waE2E.InteractiveMessage_Body{Text: proto.String("Choose")},
		Footer: &waE2E.InteractiveMessage_Footer{Text: proto.String("Bot")},
		InteractiveMessage: nativeFlow(
			flowButton("quick_reply", `{"display_text":"Yes","id":"y"}`),
			flowButton("single_select", `{"title":"Plans","sections":[{"title":"Plans","rows":[{"id":"annual","title":"Annual","description":"best"},{"id":"m","title":"Monthly"}]},{"rows":[{"id":"z","title":"Other"}]}]}`),
			flowButton("cta_url", `{"display_text":"Open","url":"https://example.com/a"}`),
			flowButton("cta_call", `{"display_text":"Call","phone_number":"+91 98450 12345"}`),
			flowButton("cta_copy", `{"display_text":"Copy code","copy_code":"SAVE10","id":"c"}`),
			flowButton("send_location", `{"display_text":"Share location"}`),
			flowButton("quick_reply", `{"display_text":"Bad"`),
			flowButton("quick_reply", `{"display_text":5,"id":"n"}`),
			flowButton("quick_reply", `{"id":"nolabel"}`),
			flowButton("single_select", `{"title":"Empty menu","sections":[]}`),
			flowButton("cta_url", `{"display_text":"Local","url":"file:///etc/passwd"}`),
			flowButton("quick_reply", ""),
			flowButton("quick_reply", `{"display_text":"Huge","id":"h","pad":"`+strings.Repeat("x", maxFlowParams)+`"}`),
		),
	}})
	if c.card.Format != model.CardInteractive || c.msg.Text != "Menu\nChoose" || c.card.Footer != "Bot" || c.card.Title != "Menu" {
		t.Fatalf("%q %+v", c.msg.Text, c.card)
	}
	want := []model.CardAction{
		{Kind: model.ActionReply, Label: "Yes", ID: "y", Flow: model.FlowQuickReply},
		{Kind: model.ActionReply, Label: "Annual", ID: "annual", Description: "best", Section: "Plans", Flow: model.FlowSingleSelect},
		{Kind: model.ActionReply, Label: "Monthly", ID: "m", Section: "Plans", Flow: model.FlowSingleSelect},
		{Kind: model.ActionReply, Label: "Other", ID: "z", Flow: model.FlowSingleSelect},
		{Kind: model.ActionURL, Label: "Open", Value: "https://example.com/a"},
		{Kind: model.ActionCall, Label: "Call", Value: "+91 98450 12345"},
		{Kind: model.ActionCopy, Label: "Copy code", Value: "SAVE10"},
		{Kind: model.ActionUnsupported, Label: "Share location"},
		{Kind: model.ActionUnsupported},                      // bad JSON
		{Kind: model.ActionUnsupported},                      // wrong JSON type
		{Kind: model.ActionUnsupported},                      // no label
		{Kind: model.ActionUnsupported, Label: "Empty menu"}, // select without rows
		{Kind: model.ActionUnsupported, Label: "Local"},      // file: URL
		{Kind: model.ActionUnsupported},                      // no params
		{Kind: model.ActionUnsupported},                      // params over the size limit
	}
	if !reflect.DeepEqual(c.card.Actions, want) {
		for i := range max(len(want), len(c.card.Actions)) {
			var g, w model.CardAction
			if i < len(c.card.Actions) {
				g = c.card.Actions[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if g != w {
				t.Errorf("action %d: got %+v want %+v", i, g, w)
			}
		}
	}
	// An interactive message without a native flow (shop, collection,
	// carousel) offers one unsupported action.
	c = convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body:               &waE2E.InteractiveMessage_Body{Text: proto.String("Our shop")},
		InteractiveMessage: &waE2E.InteractiveMessage_ShopStorefrontMessage{ShopStorefrontMessage: &waE2E.InteractiveMessage_ShopMessage{}},
	}})
	if !reflect.DeepEqual(c.card.Actions, []model.CardAction{{Kind: model.ActionUnsupported}}) {
		t.Fatalf("shop %+v", c.card.Actions)
	}
}

func TestConvertCardUnsafeURL(t *testing.T) {
	for _, u := range []string{"javascript:alert(1)", "https:///nohost", "file:///etc/passwd", "//example.com/x",
		"https://user:pw@example.com", "https://example.com/\u0000", "tel:+123"} {
		c := convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
			Body:               &waE2E.InteractiveMessage_Body{Text: proto.String("x")},
			InteractiveMessage: nativeFlow(flowButton("cta_url", `{"display_text":"Open","url":`+jsonString(u)+`}`)),
		}})
		if a := c.card.Actions[0]; a.Kind != model.ActionUnsupported || a.Value != "" {
			t.Errorf("%q: %+v", u, a)
		}
		c = convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
			HydratedContentText: proto.String("x"),
			HydratedButtons: []*waE2E.HydratedTemplateButton{{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{
				UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: proto.String("Open"), URL: proto.String(u)}}}},
		}}})
		if a := c.card.Actions[0]; a.Kind != model.ActionUnsupported || a.Value != "" {
			t.Errorf("template %q: %+v", u, a)
		}
	}
	// Bad phone numbers and empty codes are refused too.
	c := convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body: &waE2E.InteractiveMessage_Body{Text: proto.String("x")},
		InteractiveMessage: nativeFlow(
			flowButton("cta_call", `{"display_text":"Call","phone_number":"javascript:1"}`),
			flowButton("cta_copy", `{"display_text":"Copy"}`),
		),
	}})
	if !reflect.DeepEqual(kinds(c.card), []model.CardActionKind{model.ActionUnsupported, model.ActionUnsupported}) {
		t.Fatalf("%+v", c.card.Actions)
	}
}

func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte("0123456789abcdef"[r>>4])
			b.WriteByte("0123456789abcdef"[r&15])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestConvertCardHeaderMedia(t *testing.T) {
	img := &waE2E.ImageMessage{URL: proto.String("https://mmg.example/i"), DirectPath: proto.String("/v/i"), MediaKey: []byte{1},
		Mimetype: proto.String("image/jpeg"), Width: proto.Uint32(640), Height: proto.Uint32(480), JPEGThumbnail: []byte{0xff, 0xd8},
		FileLength: proto.Uint64(1234), Caption: proto.String("ignored caption")}
	c := convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Header:             &waE2E.InteractiveMessage_Header{Title: proto.String("Plans"), Media: &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: img}},
		Body:               &waE2E.InteractiveMessage_Body{Text: proto.String("Choose a plan")},
		InteractiveMessage: nativeFlow(flowButton("quick_reply", `{"display_text":"Go","id":"go"}`)),
	}})
	if c.msg.Kind != model.KindImage || c.media == nil || c.media.Type != int(mtypes.MediaTypeImage) || c.media.Width != 640 ||
		c.media.Height != 480 || c.media.DirectPath != "/v/i" || c.media.FileLength != 1234 || len(c.media.Thumbnail) != 2 {
		t.Fatalf("image header %+v %+v", c.msg, c.media)
	}
	if c.msg.Text != "Plans\nChoose a plan" {
		t.Fatalf("header caption must not replace the card text: %q", c.msg.Text)
	}

	vid := &waE2E.VideoMessage{DirectPath: proto.String("/v/v"), Width: proto.Uint32(320), Height: proto.Uint32(240), Seconds: proto.Uint32(7), GifPlayback: proto.Bool(true)}
	c = convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
		Header: &waE2E.ButtonsMessage_VideoMessage{VideoMessage: vid}, ContentText: proto.String("Watch"),
	}})
	if c.msg.Kind != model.KindVideo || c.media.Type != int(mtypes.MediaTypeVideo) || c.media.Seconds != 7 || !c.media.GifPlayback || c.media.Width != 320 {
		t.Fatalf("video header %+v %+v", c.msg, c.media)
	}

	doc := &waE2E.DocumentMessage{DirectPath: proto.String("/v/d"), FileName: proto.String("menu\xff.pdf"), Mimetype: proto.String("application/pdf")}
	c = convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
		Title: &waE2E.TemplateMessage_HydratedFourRowTemplate_DocumentMessage{DocumentMessage: doc}, HydratedContentText: proto.String("Menu attached"),
	}}})
	if c.msg.Kind != model.KindDocument || c.media.Type != int(mtypes.MediaTypeDocument) || c.msg.FileName != "menu�.pdf" ||
		c.media.FileName != c.msg.FileName || c.msg.Text != "Menu attached" {
		t.Fatalf("document header %+v %+v", c.msg, c.media)
	}

	// Template image header; a location header is not media.
	c = convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
		Title: &waE2E.TemplateMessage_HydratedFourRowTemplate_ImageMessage{ImageMessage: img}, HydratedContentText: proto.String("x"),
	}}})
	if c.msg.Kind != model.KindImage {
		t.Fatalf("template image header kind %d", c.msg.Kind)
	}
	c = convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
		Header: &waE2E.ButtonsMessage_LocationMessage{LocationMessage: &waE2E.LocationMessage{}}, ContentText: proto.String("Visit"),
	}})
	if c.msg.Kind != model.KindText || c.media != nil {
		t.Fatalf("location header %+v", c.msg)
	}
	// A header image alone (no text, no buttons) is still a card.
	c = convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Header: &waE2E.InteractiveMessage_Header{Media: &waE2E.InteractiveMessage_Header_VideoMessage{VideoMessage: vid}},
	}})
	if c.msg.Kind != model.KindVideo || c.msg.Text != "" {
		t.Fatalf("media-only card %+v", c.msg)
	}
}

func TestConvertCardWrapped(t *testing.T) {
	card := &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("Pick"),
		Sections: []*waE2E.ListMessage_Section{{Rows: []*waE2E.ListMessage_Row{{RowID: proto.String("a"), Title: proto.String("A")}}}}}}
	for name, m := range map[string]*waE2E.Message{
		"view once":       {ViewOnceMessage: fp(card)},
		"view once v2":    {ViewOnceMessageV2: fp(card)},
		"group mentioned": {GroupMentionedMessage: fp(card)},
		"ephemeral":       {EphemeralMessage: fp(&waE2E.Message{DocumentWithCaptionMessage: fp(card)})},
	} {
		c := convertCard(t, m)
		if c.card.Format != model.CardList || len(c.card.Actions) != 1 || c.msg.Text != "Pick" {
			t.Errorf("%s: %+v %q", name, c.card, c.msg.Text)
		}
	}
	// An edit carrying a card only changes the text: it never attaches
	// actions to the edited message.
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: &waCommon.MessageKey{ID: proto.String("T1")}, EditedMessage: card,
	}}
	c := convert(info(dm, dm, false), edit, testCanon)
	if c.op != opEdit || c.target != "T1" || c.card != nil || c.msg.Text != "Pick" {
		t.Fatalf("edit %+v", c)
	}
	// A quoted card gives its text as the reply snippet.
	kind, text, ok := quotedSnippet(card)
	if !ok || kind != model.KindText || text != "Pick" {
		t.Fatalf("snippet %d %q %v", kind, text, ok)
	}
}

func TestConvertCardCaps(t *testing.T) {
	var buttons []*waE2E.ButtonsMessage_Button
	for i := range model.MaxCardActions + 8 {
		buttons = append(buttons, replyButton(strings.Repeat("i", i+1), "B"))
	}
	long := strings.Repeat("ü", model.MaxCardField)
	buttons[0] = replyButton("ok", long+"\xff")
	buttons[1] = replyButton(strings.Repeat("i", model.MaxCardActionID+1), "too long ID")
	buttons[2] = replyButton("bad\xffid", "bad ID")
	c := convertCard(t, &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
		Header:      &waE2E.ButtonsMessage_Text{Text: "T\xff" + long},
		ContentText: proto.String("body \xff"),
		FooterText:  proto.String(long + long),
		Buttons:     buttons,
	}})
	if len(c.card.Actions) != model.MaxCardActions {
		t.Fatalf("%d actions", len(c.card.Actions))
	}
	for _, s := range []string{c.msg.Text, c.card.Title, c.card.Footer, c.card.Actions[0].Label} {
		if !utf8.ValidString(s) {
			t.Fatalf("invalid UTF-8 kept: %q", s[:20])
		}
	}
	if len(c.card.Title) > model.MaxCardField || len(c.card.Footer) > model.MaxCardField || len(c.card.Actions[0].Label) > model.MaxCardField {
		t.Fatalf("field not capped: %d %d %d", len(c.card.Title), len(c.card.Footer), len(c.card.Actions[0].Label))
	}
	title, _, _ := strings.Cut(c.msg.Text, "\n")
	if len(title) > model.MaxCardField || !strings.HasPrefix(title, "T�") || !strings.HasSuffix(c.msg.Text, "body �") {
		t.Fatalf("title line %d bytes, text tail %q", len(title), c.msg.Text[len(c.msg.Text)-8:])
	}
	if c.msg.Entities[0] != ent(textfmt.Bold, 0, len(title), "") {
		t.Fatalf("title entity %+v", c.msg.Entities[0])
	}
	if k := kinds(c.card); k[0] != model.ActionReply || k[1] != model.ActionUnsupported || k[2] != model.ActionUnsupported {
		t.Fatalf("kinds %v", k)
	}
	if c.card.Actions[1].ID != "" || c.card.Actions[2].ID != "" {
		t.Fatal("rejected IDs kept")
	}
	// Native flow sections are bounded too.
	var rows []string
	for i := range 3 * model.MaxCardActions {
		rows = append(rows, `{"id":"r`+strings.Repeat("x", i%3)+`","title":"Row"}`)
	}
	c = convertCard(t, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body: &waE2E.InteractiveMessage_Body{Text: proto.String("x")},
		InteractiveMessage: nativeFlow(
			flowButton("single_select", `{"sections":[{"rows":[`+strings.Join(rows, ",")+`]}]}`),
			flowButton("quick_reply", `{"display_text":"Late","id":"late"}`),
		),
	}})
	if len(c.card.Actions) != model.MaxCardActions || c.card.Actions[model.MaxCardActions-1].Label != "Row" {
		t.Fatalf("%d actions", len(c.card.Actions))
	}
	// So are list rows and template buttons.
	var listRows []*waE2E.ListMessage_Row
	var tplButtons []*waE2E.HydratedTemplateButton
	for i := range model.MaxCardActions + 3 {
		listRows = append(listRows, &waE2E.ListMessage_Row{RowID: proto.String("r"), Title: proto.String("Row")})
		tplButtons = append(tplButtons, &waE2E.HydratedTemplateButton{Index: proto.Uint32(uint32(i)),
			HydratedButton: &waE2E.HydratedTemplateButton_QuickReplyButton{QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{
				DisplayText: proto.String("B"), ID: proto.String("b")}}})
	}
	c = convertCard(t, &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("L"),
		Sections: []*waE2E.ListMessage_Section{{Rows: listRows}, {Rows: listRows}}}})
	if len(c.card.Actions) != model.MaxCardActions {
		t.Fatalf("list: %d actions", len(c.card.Actions))
	}
	c = convertCard(t, &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
		HydratedContentText: proto.String("x"), HydratedButtons: tplButtons}}})
	if len(c.card.Actions) != model.MaxCardActions || c.card.Actions[model.MaxCardActions-1].Index != model.MaxCardActions-1 {
		t.Fatalf("template: %d actions", len(c.card.Actions))
	}
	// A menu without rows or title is labelled by its display text.
	if a := flowActions(model.FlowSingleSelect, `{"display_text":"Menu"}`); len(a) != 1 || a[0].Label != "Menu" || a[0].Kind != model.ActionUnsupported {
		t.Fatalf("%+v", a)
	}
}

// Mentions in a card body are canonical, like any message text.
func TestConvertCardMentions(t *testing.T) {
	c := convert(info(group, dm, false), &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Header:      &waE2E.InteractiveMessage_Header{Title: proto.String("Hi")},
		Body:        &waE2E.InteractiveMessage_Body{Text: proto.String("ping @111")},
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"111@lid"}},
	}}, testCanon)
	var found bool
	for _, e := range c.msg.Entities {
		if e.Type == textfmt.Mention {
			found = e.Data == "999@s.whatsapp.net" && c.msg.Text[e.Offset:e.Offset+e.Length] == "@111"
		}
	}
	if !found {
		t.Fatalf("mention %+v in %q", c.msg.Entities, c.msg.Text)
	}
}
