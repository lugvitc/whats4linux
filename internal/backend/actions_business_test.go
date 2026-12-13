package backend

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// seedBusiness stores the fake business scenario's messages as the real
// backend keeps them: each message without its card, the card in
// business_cards, then the revoke or edit.
func seedBusiness(t *testing.T, b *Backend) map[string]model.Message {
	t.Helper()
	byID := map[string]model.Message{}
	for _, f := range fake.BusinessFixtures(t0) {
		m := f.Msg
		card := m.Card
		m.Card = nil
		seedRow(t, b, m)
		if card != nil {
			if err := b.st().SaveBusinessCard(m.ChatID, m.ID, *card); err != nil {
				t.Fatal(err)
			}
		}
		switch {
		case f.Revoke:
			if err := b.st().MarkDeleted(m.ChatID, m.ID); err != nil {
				t.Fatal(err)
			}
		case f.EditText != "":
			text, ents := textfmt.Parse(f.EditText, nil)
			if err := b.st().EditMessage(m.ChatID, m.ID, text, ents); err != nil {
				t.Fatal(err)
			}
		}
		byID[m.ID] = f.Msg
	}
	return byID
}

// newBizFake is a connected backend seeded with the business scenario.
func newBizFake(t *testing.T) (*Backend, *groupFakeWA, *sendLog, map[string]model.Message) {
	t.Helper()
	b, g, _, sends := newActionFake(t)
	fixtures := seedBusiness(t, b)
	drain(b)
	return b, g, sends, fixtures
}

// TestBusinessReplyParity runs the fake's reply table (fake.BusinessReplyCases)
// against the real backend: both accept and refuse the same requests.
func TestBusinessReplyParity(t *testing.T) {
	for _, c := range fake.BusinessReplyCases() {
		t.Run(c.Name, func(t *testing.T) {
			b, _, sends, fixtures := newBizFake(t)
			got, err := b.SendBusinessReply(context.Background(), c.ChatID, c.MessageID, c.Action, c.ActionID)
			if c.Err != nil {
				if !errors.Is(err, c.Err) {
					t.Fatalf("err = %v, want %v", err, c.Err)
				}
				if n := len(sends.all()); n != 0 {
					t.Fatalf("a refused reply sent %d messages", n)
				}
				if evs := drain(b); len(evs) != 0 {
					t.Fatalf("a refused reply published %+v", evs)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want, _ := textfmt.Parse(c.Text, nil)
			if !got.FromMe || got.Kind != model.KindText || got.ChatID != c.ChatID || got.ReplyToID != c.MessageID ||
				got.ReplyToSender != fixtures[c.MessageID].SenderID || got.Card != nil || got.Text != want {
				t.Fatalf("reply %+v", got)
			}
			if got.Quote == nil || got.Quote.MessageID != c.MessageID {
				t.Fatalf("quote %+v", got.Quote)
			}
			stored := mustMsg(t, b, c.ChatID, got.ID)
			if stored.Text != want || stored.ReplyToID != c.MessageID || !stored.FromMe {
				t.Fatalf("stored %+v", stored)
			}
			if len(sends.all()) != 1 || !sends.last(t).extra.CheckPermissions {
				t.Fatalf("sends %+v", sends.all())
			}
			if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 1 || evs[0].Message.ID != got.ID {
				t.Fatalf("echo %+v", evs)
			}
		})
	}
}

// replyOf sends the reply of case name of the parity table and returns
// the protobuf sent.
func replyOf(t *testing.T, b *Backend, sends *sendLog, chat, id string, action int, actionID string) *waE2E.Message {
	t.Helper()
	if _, err := b.SendBusinessReply(context.Background(), chat, id, action, actionID); err != nil {
		t.Fatal(err)
	}
	return sends.last(t).msg
}

// params decodes a native flow response's ParamsJSON.
func params(t *testing.T, s string) map[string]string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("params %q: %v", s, err)
	}
	return out
}

func TestBusinessReplyButtons(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	msg := replyOf(t, b, sends, fake.BusinessChatID, fake.BizMsgButtons, 1, "no")
	br := msg.GetButtonsResponseMessage()
	if br.GetSelectedButtonID() != "no" || br.GetSelectedDisplayText() != "No thanks" ||
		br.GetType() != waE2E.ButtonsResponseMessage_DISPLAY_TEXT {
		t.Fatalf("buttons response %v", br)
	}
	ci := br.GetContextInfo()
	if ci.GetStanzaID() != fake.BizMsgButtons || ci.GetParticipant() != fake.BusinessChatID {
		t.Fatalf("context %v", ci)
	}
	q := ci.GetQuotedMessage().GetButtonsMessage()
	if q.GetText() != "Order #4512" || q.GetHeaderType() != waE2E.ButtonsMessage_TEXT ||
		q.GetContentText() != "Your order has shipped 📦\nDo you want delivery updates?" || q.GetFooterText() != "Acme Store" ||
		len(q.GetButtons()) != 2 || q.GetButtons()[1].GetButtonID() != "no" || q.GetButtons()[1].GetButtonText().GetDisplayText() != "No thanks" ||
		q.GetButtons()[0].GetType() != waE2E.ButtonsMessage_Button_RESPONSE {
		t.Fatalf("quoted buttons %v", q)
	}
}

func TestBusinessReplyTemplate(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	msg := replyOf(t, b, sends, fake.BusinessChatID, fake.BizMsgTemplate, 1, "confirm")
	tr := msg.GetTemplateButtonReplyMessage()
	if tr.GetSelectedID() != "confirm" || tr.GetSelectedDisplayText() != "Confirm" || tr.GetSelectedIndex() != 1 {
		t.Fatalf("template reply %v", tr)
	}
	tm := tr.GetContextInfo().GetQuotedMessage().GetTemplateMessage()
	h := tm.GetHydratedTemplate()
	if h == nil || !proto.Equal(tm.GetHydratedFourRowTemplate(), h) || h.GetHydratedTitleText() != "Appointment" ||
		h.GetHydratedContentText() != "Your fitting is on *Monday* at 10:00." || h.GetHydratedFooterText() != "Reply to confirm" {
		t.Fatalf("quoted template %v", tm)
	}
	btns := h.GetHydratedButtons()
	if len(btns) != 3 || btns[0].GetUrlButton().GetURL() != "https://acme.example/booking?ref=wa&lang=en" ||
		btns[1].GetQuickReplyButton().GetID() != "confirm" || btns[1].GetIndex() != 1 ||
		btns[2].GetCallButton().GetPhoneNumber() != "+1 555 0100" || btns[2].GetIndex() != 2 {
		t.Fatalf("quoted template buttons %v", btns)
	}
}

func TestBusinessReplyList(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	msg := replyOf(t, b, sends, fake.BusinessChatID, fake.BizMsgList, 1, "plan-annual")
	lr := msg.GetListResponseMessage()
	if lr.GetTitle() != "Annual" || lr.GetDescription() != "Save 20%" || lr.GetListType() != waE2E.ListResponseMessage_SINGLE_SELECT ||
		lr.GetSingleSelectReply().GetSelectedRowID() != "plan-annual" {
		t.Fatalf("list response %v", lr)
	}
	q := lr.GetContextInfo().GetQuotedMessage().GetListMessage()
	if q.GetTitle() != "Choose a plan" || q.GetDescription() != "Pick the membership that suits you." ||
		q.GetFooterText() != "Prices include tax" || len(q.GetSections()) != 2 ||
		len(q.GetSections()[0].GetRows()) != 2 || q.GetSections()[1].GetTitle() != "Help" ||
		q.GetSections()[0].GetRows()[1].GetDescription() != "Save 20%" {
		t.Fatalf("quoted list %v", q)
	}
	// A row without a description sends none.
	msg = replyOf(t, b, sends, fake.BusinessChatID, fake.BizMsgList, 2, "sales")
	if lr := msg.GetListResponseMessage(); lr.Description != nil || lr.GetTitle() != "Talk to sales" {
		t.Fatalf("row without description %v", lr)
	}
}

func TestBusinessReplyNativeQuick(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	msg := replyOf(t, b, sends, fake.BusinessChatID, fake.BizMsgNative, 0, "talk")
	ir := msg.GetInteractiveResponseMessage()
	nf := ir.GetNativeFlowResponseMessage()
	if ir.GetBody().GetText() != "Talk to an agent" || nf.GetName() != model.FlowQuickReply || nf.GetVersion() != 3 {
		t.Fatalf("native response %v", ir)
	}
	if p := params(t, nf.GetParamsJSON()); p["id"] != "talk" || p["display_text"] != "Talk to an agent" || len(p) != 2 {
		t.Fatalf("params %v", p)
	}
	im := ir.GetContextInfo().GetQuotedMessage().GetInteractiveMessage()
	if im.GetHeader().GetTitle() != "New arrivals 👕" || im.GetBody().GetText() != "Pick a size and we'll hold one for you." ||
		im.GetFooter().GetText() != "Acme Store · Reply STOP to opt out" || im.GetHeader().GetHasMediaAttachment() {
		t.Fatalf("quoted interactive %v", im)
	}
	var names []string
	for _, btn := range im.GetNativeFlowMessage().GetButtons() {
		names = append(names, btn.GetName())
	}
	if strings.Join(names, ",") != "quick_reply,cta_url,cta_call,cta_copy,single_select" {
		t.Fatalf("quoted flow buttons %v", names)
	}
	var menu struct {
		Sections []struct {
			Title string `json:"title"`
			Rows  []struct {
				ID, Title, Description string
			} `json:"rows"`
		} `json:"sections"`
	}
	last := im.GetNativeFlowMessage().GetButtons()[4]
	if err := json.Unmarshal([]byte(last.GetButtonParamsJSON()), &menu); err != nil || len(menu.Sections) != 1 ||
		menu.Sections[0].Title != "Sizes" || len(menu.Sections[0].Rows) != 2 || menu.Sections[0].Rows[1].ID != "size-m" {
		t.Fatalf("quoted menu %s %v", last.GetButtonParamsJSON(), err)
	}
}

func TestBusinessReplyNativeSelect(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	msg := replyOf(t, b, sends, fake.BusinessChatID, fake.BizMsgNative, 2, "size-m")
	nf := msg.GetInteractiveResponseMessage().GetNativeFlowResponseMessage()
	p := params(t, nf.GetParamsJSON())
	if nf.GetName() != model.FlowSingleSelect || p["id"] != "size-m" || p["title"] != "Medium" || p["description"] != "Most popular" {
		t.Fatalf("select response %v %v", nf, p)
	}
	if msg.GetInteractiveResponseMessage().GetBody().GetText() != "Medium" {
		t.Fatal("select body")
	}
}

// The error cases of the plan, beyond the parity table: each refused
// before anything is sent.
func TestBusinessReplyRefusals(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		chat, id, actionID string
		action             int
		want               error
	}{
		"wrong chat":      {fake.BusinessOtherChatID, fake.BizMsgList, "plan-annual", 1, model.ErrNotFound},
		"index out":       {fake.BusinessChatID, fake.BizMsgList, "plan-annual", 7, model.ErrInvalid},
		"ID mismatch":     {fake.BusinessChatID, fake.BizMsgList, "plan-monthly", 1, model.ErrInvalid},
		"own card":        {fake.BusinessChatID, fake.BizMsgOwn, "own-yes", 0, model.ErrNotAllowed},
		"revoked":         {fake.BusinessChatID, fake.BizMsgRevoked, "show", 0, model.ErrNotAllowed},
		"edited to plain": {fake.BusinessChatID, fake.BizMsgEdited, "great", 0, model.ErrInvalid},
		"oversized ID":    {fake.BusinessChatID, fake.BizMsgButtons, strings.Repeat("y", 257), 0, model.ErrInvalid},
		"bad chat":        {"nouser", fake.BizMsgButtons, "yes", 0, model.ErrInvalid},
		"invalid UTF-8":   {fake.BusinessChatID, fake.BizMsgButtons, "\xff", 0, model.ErrInvalid},
	} {
		if _, err := b.SendBusinessReply(ctx, tc.chat, tc.id, tc.action, tc.actionID); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if n := len(sends.all()); n != 0 {
		t.Fatalf("refusals sent %d messages", n)
	}
	if _, ok := b.claimBusinessReply(fake.BusinessChatID, fake.BizMsgButtons); !ok {
		t.Fatal("a refused reply left its claim behind")
	}
}

func TestBusinessReplyStateErrors(t *testing.T) {
	ctx := context.Background()
	// Cancelled context, closing backend, not logged in.
	b, _, _, _ := newBizFake(t)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.SendBusinessReply(cancelled, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	nb, _ := newTestBackend(t)
	if _, err := nb.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); err == nil {
		t.Fatal("sent while logged out")
	}
	// Store failures are not ErrNotFound.
	orig := cardsForSeam
	cardsForSeam = func(*store.Store, string, []string) (map[string]model.BusinessCard, error) {
		return nil, errors.New("disk")
	}
	_, err := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes")
	cardsForSeam = orig
	if err == nil || errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrInvalid) {
		t.Fatalf("card read failure: %v", err)
	}
	breakStore(t, b)
	if _, err := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("store failure: %v", err)
	}
	markClosing(nb)
	if _, err := nb.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closing: %v", err)
	}
}

// A failed send returns the failed reply (with its quote) and releases
// the claim, so the user can try again.
func TestBusinessReplySendFails(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	sends.fail(errors.New("boom"))
	m, err := b.SendBusinessReply(context.Background(), fake.BusinessChatID, fake.BizMsgButtons, 0, "yes")
	if err == nil || m.Status != model.StatusFailed || m.Quote == nil || m.ReplyToID != fake.BizMsgButtons {
		t.Fatalf("failed reply %+v %v", m, err)
	}
	sends.fail(nil)
	if _, err := b.SendBusinessReply(context.Background(), fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
	// No permission in the group maps to ErrNotAllowed.
	sends.fail(whatsmeow.ErrNoPermissionInGroup)
	if _, err := b.SendBusinessReply(context.Background(), fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("no permission: %v", err)
	}
}

// contextFields lists every ContextInfo or MessageContextInfo set
// anywhere in m (field paths).
func contextFields(m protoreflect.Message, path string) []string {
	var out []string
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		p := path + "." + string(fd.Name())
		if fd.Kind() != protoreflect.MessageKind && fd.Kind() != protoreflect.GroupKind {
			return true
		}
		switch fd.Message().Name() {
		case "ContextInfo", "MessageContextInfo":
			out = append(out, p)
			return true
		}
		switch {
		case fd.IsList():
			for i := 0; i < v.List().Len(); i++ {
				out = append(out, contextFields(v.List().Get(i).Message(), p)...)
			}
		case fd.IsMap():
		default:
			out = append(out, contextFields(v.Message(), p)...)
		}
		return true
	})
	return out
}

// The quote is rebuilt from the stored card: the original's context
// (its quote chain, mentions, forwarding info, message secret) is never
// sent back, while the reply itself has exactly one ContextInfo.
func TestBusinessReplyQuoteSanitized(t *testing.T) {
	b, _, sends := func() (*Backend, *groupFakeWA, *sendLog) {
		b, g, _, s := newActionFake(t)
		return b, g, s
	}()
	ctxInfo := &waE2E.ContextInfo{StanzaID: proto.String("older"), Participant: proto.String(actPeer),
		QuotedMessage: &waE2E.Message{Conversation: proto.String("secret quote")}, MentionedJID: []string{actPeer},
		IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(3)}
	card := &waE2E.Message{
		MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: []byte("0123456789abcdef0123456789abcdef")},
		ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("Pick *one*"), ContextInfo: ctxInfo,
			Header: &waE2E.ButtonsMessage_Text{Text: "Hello"},
			Buttons: []*waE2E.ButtonsMessage_Button{{ButtonID: proto.String("b1"), Type: waE2E.ButtonsMessage_Button_RESPONSE.Enum(),
				ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String("One")}}}},
	}
	b.handleEvent(msgEvent(actDM, actDM, "card1", false, t0, card))
	drain(b)
	if _, err := b.SendBusinessReply(context.Background(), actDM, "card1", 0, "b1"); err != nil {
		t.Fatal(err)
	}
	sent := sends.last(t).msg
	got := contextFields(sent.ProtoReflect(), "msg")
	if len(got) != 1 || got[0] != "msg.buttonsResponseMessage.contextInfo" {
		t.Fatalf("context fields of the reply: %v", got)
	}
	q := sent.GetButtonsResponseMessage().GetContextInfo().GetQuotedMessage()
	if q.GetButtonsMessage().GetContentText() != "Pick *one*" || q.GetButtonsMessage().GetText() != "Hello" {
		t.Fatalf("quoted %v", q)
	}
	if strings.Contains(q.String(), "secret quote") || strings.Contains(q.String(), "0123456789") {
		t.Fatal("quote leaks the original context")
	}
}

// In a LID-addressed group the quoted sender is named by their LID.
func TestBusinessReplyLIDParticipant(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	cacheLIDRoster(t, b, g, false)
	seedRow(t, b, model.Message{ID: "gc", ChatID: actGroup, SenderID: actPeer, At: t0, Kind: model.KindText,
		Text: "Pick", Status: model.StatusRead})
	if err := b.st().SaveBusinessCard(actGroup, "gc", model.BusinessCard{Format: model.CardButtons,
		Actions: []model.CardAction{{Kind: model.ActionReply, Label: "Ok", ID: "ok"}}}); err != nil {
		t.Fatal(err)
	}
	m, err := b.SendBusinessReply(context.Background(), actGroup, "gc", 0, "ok")
	if err != nil {
		t.Fatal(err)
	}
	ci := sends.last(t).msg.GetButtonsResponseMessage().GetContextInfo()
	if ci.GetParticipant() != "111@lid" || ci.GetStanzaID() != "gc" {
		t.Fatalf("participant %v", ci)
	}
	if m.ReplyToSender != actPeer {
		t.Fatalf("stored reply sender %q", m.ReplyToSender)
	}
}

// A second reply to the same card while one is being sent is refused;
// another card's reply is not; after the first ends a new one goes out.
func TestBusinessReplyConcurrentRejected(t *testing.T) {
	b, g, sends, _ := newBizFake(t)
	entered, release := make(chan struct{}, 4), make(chan struct{})
	inner := g.send
	g.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if msg.GetButtonsResponseMessage() != nil {
			entered <- struct{}{}
			<-release
		}
		return inner(ctx, to, msg, extra)
	}
	ctx := context.Background()
	var wg sync.WaitGroup
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, firstErr = b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes")
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first reply never sent")
	}
	if _, err := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 1, "no"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("concurrent reply: %v", err)
	}
	if _, err := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgTemplate, 1, "confirm"); err != nil {
		t.Fatalf("another card blocked: %v", err)
	}
	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	if _, err := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 1, "no"); err != nil {
		t.Fatalf("reply after the first ended: %v", err)
	}
	if n := len(sends.all()); n != 3 {
		t.Fatalf("%d sends, want 3", n)
	}
}

// Logs and errors carry IDs and indexes only: never labels, reply IDs,
// URLs, numbers, codes or card text.
func TestBusinessReplyNoContentInLogs(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	logs := &bizLog{}
	b.log = logs
	ctx := context.Background()
	var errs []string
	try := func(chat, id string, action int, actionID string) {
		if _, err := b.SendBusinessReply(ctx, chat, id, action, actionID); err != nil {
			errs = append(errs, err.Error())
		}
	}
	try(fake.BusinessChatID, fake.BizMsgNative, 2, "size-m")
	try(fake.BusinessChatID, fake.BizMsgNative, 3, "size-m")
	try(fake.BusinessChatID, fake.BizMsgList, 1, "plan-monthly")
	try(fake.BusinessOtherChatID, fake.BizMsgList, 1, "plan-annual")
	sends.fail(errors.New("offline"))
	try(fake.BusinessChatID, fake.BizMsgList, 1, "plan-annual")
	breakStore(t, b)
	try(fake.BusinessChatID, fake.BizMsgButtons, 0, "yes")
	if len(errs) < 4 {
		t.Fatalf("only %d errors: the test does not exercise the failure paths", len(errs))
	}
	all := logs.String() + "\n" + strings.Join(errs, "\n")
	for _, secret := range []string{"size-m", "Medium", "plan-annual", "plan-monthly", "Annual", "Save 20%",
		"acme.example", "555 0100", "SAVE10", "Pick a size", "Choose a plan"} {
		if strings.Contains(all, secret) {
			t.Fatalf("logs or errors leak %q:\n%s", secret, all)
		}
	}
}

func TestBusinessResponseRefusesUnknown(t *testing.T) {
	a := model.CardAction{Kind: model.ActionReply, Label: "x", ID: "x"}
	if _, err := businessResponse(model.CardInteractive, a, nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("interactive without flow: %v", err)
	}
	if _, err := businessResponse(model.CardFormat(99), a, nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("unknown format: %v", err)
	}
}

// TestBusinessResponseFoldsLabel pins M1: every response format sends the
// label (and list description) exactly as the button shows it.
func TestBusinessResponseFoldsLabel(t *testing.T) {
	a := model.CardAction{Kind: model.ActionReply, ID: "x", Label: " \u202eYes\u202c\n\u2066now\u2069\t\u200f", Description: "\u200esave\n20%"}
	want := model.CardDisplayText(a.Label, false)
	if want != "Yes now" {
		t.Fatalf("display %q", want)
	}
	m, _ := businessResponse(model.CardButtons, a, nil)
	if got := m.GetButtonsResponseMessage().GetSelectedDisplayText(); got != want {
		t.Errorf("buttons %q", got)
	}
	m, _ = businessResponse(model.CardTemplate, a, nil)
	if got := m.GetTemplateButtonReplyMessage().GetSelectedDisplayText(); got != want {
		t.Errorf("template %q", got)
	}
	m, _ = businessResponse(model.CardList, a, nil)
	if lr := m.GetListResponseMessage(); lr.GetTitle() != want || lr.GetDescription() != "save 20%" {
		t.Errorf("list %q %q", lr.GetTitle(), lr.GetDescription())
	}
	a.Flow = model.FlowSingleSelect
	m, _ = businessResponse(model.CardInteractive, a, nil)
	ir := m.GetInteractiveResponseMessage()
	if p := params(t, ir.GetNativeFlowResponseMessage().GetParamsJSON()); ir.GetBody().GetText() != want || p["title"] != want || p["description"] != "save 20%" {
		t.Errorf("interactive %q %v", ir.GetBody().GetText(), p)
	}
}

func TestCardBody(t *testing.T) {
	bold := func(off, n int) model.Entity { return model.Entity{Type: textfmt.Bold, Offset: off, Length: n} }
	for _, tc := range []struct {
		name string
		m    model.Message
		want string
	}{
		{"no title", model.Message{Text: "a b", Entities: []model.Entity{bold(2, 1)}, Card: &model.BusinessCard{}}, "a *b*"},
		{"title line", model.Message{Text: "T\nbody", Entities: []model.Entity{bold(0, 1), bold(2, 4)}, Card: &model.BusinessCard{Title: "T"}}, "*body*"},
		{"title only", model.Message{Text: "T", Entities: []model.Entity{bold(0, 1)}, Card: &model.BusinessCard{Title: "T"}}, ""},
		{"title with markup (old row: parsed title in the text)", model.Message{Text: "Big\nx", Card: &model.BusinessCard{Title: "_Big_"}}, "x"},
		{"raw title with markup and a newline", model.Message{Text: "*Sale*\n_now_ <b>\nbody x", Entities: []model.Entity{bold(0, 16), bold(22, 1)},
			Card: &model.BusinessCard{Title: "*Sale*\n_now_ <b>"}}, "body *x*"},
		{"raw title only", model.Message{Text: "*T*\nx", Entities: []model.Entity{bold(0, 6)}, Card: &model.BusinessCard{Title: "*T*\nx"}}, ""},
		{"text differs: first line cut", model.Message{Text: "Other\nrest", Card: &model.BusinessCard{Title: "T"}}, "rest"},
		{"text differs, one line", model.Message{Text: "Other", Card: &model.BusinessCard{Title: "T"}}, ""},
		{"entity across the cut dropped", model.Message{Text: "T\nab", Entities: []model.Entity{bold(0, 3)}, Card: &model.BusinessCard{Title: "T"}}, "ab"},
	} {
		if got := cardBody(tc.m); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTitleCut(t *testing.T) {
	for _, tc := range []struct {
		text   string
		titles []string
		want   int
	}{
		{"a\nb\nc", []string{"", "a\nb"}, 4},
		{"a\nb", []string{"a\nb"}, 3},
		{"ab\nc", []string{"a"}, 3},
		{"abc", []string{"x"}, 3},
		{"", nil, 0},
	} {
		if got := titleCut(tc.text, tc.titles...); got != tc.want {
			t.Errorf("titleCut(%q, %q) = %d, want %d", tc.text, tc.titles, got, tc.want)
		}
	}
}

// Header media is quoted by reference (no caption) in every format; a
// card without media header and a non-header media type quote none.
func TestQuotedCardHeaderMedia(t *testing.T) {
	media := func(typ mtypes.MediaType) *store.Media {
		return &store.Media{Type: int(typ), URL: "https://mmg.example/x", Mimetype: "image/jpeg",
			DirectPath: "/x", FileSHA256: []byte{1}, FileEncSHA256: []byte{2}, Width: 640, Height: 480, FileName: "menu.pdf"}
	}
	msg := func(f model.CardFormat, title string) model.Message {
		return model.Message{Text: title + "\nbody", Card: &model.BusinessCard{Format: f, Title: title, Footer: "foot",
			Actions: []model.CardAction{{Kind: model.ActionReply, Label: "A", ID: "a", Flow: model.FlowQuickReply},
				{Kind: model.ActionUnsupported, Label: "U"}, {Kind: model.ActionCopy, Label: "C", Value: "code"}}}}
	}
	img, vid, doc := media(mtypes.MediaTypeImage), media(mtypes.MediaTypeVideo), media(mtypes.MediaTypeDocument)

	if h := quotedCard(msg(model.CardButtons, "T"), img).GetButtonsMessage(); h.GetImageMessage().GetURL() == "" ||
		h.GetHeaderType() != waE2E.ButtonsMessage_IMAGE || h.GetImageMessage().Caption != nil || len(h.GetButtons()) != 1 {
		t.Fatalf("buttons image %v", h)
	}
	if h := quotedCard(msg(model.CardButtons, "T"), vid).GetButtonsMessage(); h.GetVideoMessage() == nil || h.GetHeaderType() != waE2E.ButtonsMessage_VIDEO {
		t.Fatalf("buttons video %v", h)
	}
	if h := quotedCard(msg(model.CardButtons, "T"), doc).GetButtonsMessage(); h.GetDocumentMessage().GetFileName() != "menu.pdf" ||
		h.GetHeaderType() != waE2E.ButtonsMessage_DOCUMENT || h.GetDocumentMessage().Caption != nil {
		t.Fatalf("buttons document %v", h)
	}
	if h := quotedCard(msg(model.CardButtons, ""), nil).GetButtonsMessage(); h.GetHeaderType() != waE2E.ButtonsMessage_EMPTY || h.Header != nil {
		t.Fatalf("buttons without header %v", h)
	}
	tmpl := func(m *store.Media) *waE2E.TemplateMessage_HydratedFourRowTemplate {
		return quotedCard(msg(model.CardTemplate, "T"), m).GetTemplateMessage().GetHydratedTemplate()
	}
	if tmpl(img).GetImageMessage() == nil || tmpl(vid).GetVideoMessage() == nil || tmpl(doc).GetDocumentMessage() == nil ||
		tmpl(nil).GetHydratedTitleText() != "T" || len(tmpl(nil).GetHydratedButtons()) != 1 {
		t.Fatal("template headers")
	}
	if quotedCard(msg(model.CardTemplate, ""), nil).GetTemplateMessage().GetHydratedTemplate().Title != nil {
		t.Fatal("template without title")
	}
	ia := func(m *store.Media) *waE2E.InteractiveMessage_Header {
		return quotedCard(msg(model.CardInteractive, "T"), m).GetInteractiveMessage().GetHeader()
	}
	if ia(img).GetImageMessage() == nil || !ia(img).GetHasMediaAttachment() || ia(vid).GetVideoMessage() == nil ||
		ia(doc).GetDocumentMessage() == nil || ia(nil).GetHasMediaAttachment() {
		t.Fatal("interactive headers")
	}
	// Audio and stickers are no card header; a list never has one.
	if headerOf(media(mtypes.MediaTypeAudio)) != nil || headerOf(nil) != nil {
		t.Fatal("non-header media quoted")
	}
	l := quotedCard(msg(model.CardList, "T"), img).GetListMessage()
	if l.GetTitle() != "T" || l.GetDescription() != "body" || len(l.GetSections()) != 1 || l.GetSections()[0].Title != nil {
		t.Fatalf("list %v", l)
	}
	// No body, no footer: optional fields stay unset.
	empty := model.Message{Card: &model.BusinessCard{Format: model.CardInteractive}}
	if im := quotedCard(empty, nil).GetInteractiveMessage(); im.Body != nil || im.Footer != nil || im.GetHeader().Title != nil {
		t.Fatalf("empty interactive %v", im)
	}
}

// A stored interactive reply without a native flow (not produced by
// convert) is refused before anything is sent.
func TestBusinessReplyInteractiveWithoutFlow(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	seedRow(t, b, model.Message{ID: "ic", ChatID: actDM, SenderID: actDM, At: t0, Kind: model.KindText, Text: "Pick", Status: model.StatusRead})
	if err := b.st().SaveBusinessCard(actDM, "ic", model.BusinessCard{Format: model.CardInteractive,
		Actions: []model.CardAction{{Kind: model.ActionReply, Label: "Ok", ID: "ok"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SendBusinessReply(context.Background(), actDM, "ic", 0, "ok"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("interactive reply without flow: %v", err)
	}
	if len(sends.all()) != 0 {
		t.Fatal("sent")
	}
	if _, ok := b.claimBusinessReply(actDM, "ic"); !ok {
		t.Fatal("claim not released")
	}
}
