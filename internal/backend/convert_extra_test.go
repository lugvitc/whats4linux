package backend

import (
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// Real account (2026-12-12): 569 stored rows were "Unsupported message".
// The store does not keep payloads, so the types were inferred from their
// neighbours: ~160 followed an image/video of the same sender by seconds
// with the same caption (HD dual-upload children), ~110 preceded 2+ images
// (album headers), one was quoted as a poll, the rest sat in comment
// threads under announcements and in business chats.

func fp(m *waE2E.Message) *waE2E.FutureProofMessage { return &waE2E.FutureProofMessage{Message: m} }

func assoc(t waE2E.MessageAssociation_AssociationType) *waE2E.MessageContextInfo {
	return &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{
		AssociationType:  t.Enum(),
		ParentMessageKey: &waCommon.MessageKey{ID: proto.String("PARENT")},
	}}
}

func img(caption string) *waE2E.ImageMessage {
	return &waE2E.ImageMessage{Caption: proto.String(caption), Mimetype: proto.String("image/jpeg")}
}

// System and side-channel payloads create no row (and so no chat preview).
func TestConvertHiddenPayloadsAreSkipped(t *testing.T) {
	in := info(group, dm, false)
	hd := &waE2E.Message{ImageMessage: img("pls"), MessageContextInfo: assoc(waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD)}
	cases := map[string]*waE2E.Message{
		"album header":           {AlbumMessage: &waE2E.AlbumMessage{ExpectedImageCount: proto.Uint32(3)}},
		"HD image child wrapped": {AssociatedChildMessage: fp(hd)},
		"HD image child plain":   hd,
		"HD video child": {AssociatedChildMessage: fp(&waE2E.Message{VideoMessage: &waE2E.VideoMessage{},
			MessageContextInfo: assoc(waE2E.MessageAssociation_HD_VIDEO_DUAL_UPLOAD)})},
		"original image upload":   {ImageMessage: img(""), MessageContextInfo: assoc(waE2E.MessageAssociation_ORIGINAL_IMAGE_DUAL_UPLOAD)},
		"motion photo":            {VideoMessage: &waE2E.VideoMessage{}, MessageContextInfo: assoc(waE2E.MessageAssociation_MOTION_PHOTO)},
		"event cover image":       {EventCoverImage: fp(&waE2E.Message{ImageMessage: img("")})},
		"poll option image":       {PollCreationOptionImageMessage: fp(&waE2E.Message{ImageMessage: img("")})},
		"poll add option":         {PollAddOptionMessage: &waE2E.PollAddOptionMessage{}},
		"history notice":          {MessageHistoryNotice: &waE2E.MessageHistoryNotice{}},
		"group root key share":    {GroupRootKeyShare: &waE2E.GroupRootKeyShare{}},
		"root secret":             {RootSecretDistributeMessage: &waE2E.RootSecretDistributeMessage{}},
		"sticker sync":            {StickerSyncRmrMessage: &waE2E.StickerSyncRMRMessage{}},
		"limit sharing":           {LimitSharingMessage: fp(&waE2E.Message{})},
		"call":                    {Call: &waE2E.Call{}},
		"chat":                    {Chat: &waE2E.Chat{}},
		"bcall":                   {BcallMessage: &waE2E.BCallMessage{}},
		"scheduled call edit":     {ScheduledCallEditMessage: &waE2E.ScheduledCallEditMessage{}},
		"status add yours":        {StatusAddYours: fp(&waE2E.Message{Conversation: proto.String("x")})},
		"status question answer":  {StatusQuestionAnswerMessage: &waE2E.StatusQuestionAnswerMessage{}},
		"status sticker":          {StatusStickerInteractionMessage: &waE2E.StatusStickerInteractionMessage{}},
		"status link preview":     {StatusLinkPreviewMetadata: &waE2E.StatusLinkPreviewMetadata{}},
		"location update request": {RequestLocationUpdateMessage: &waE2E.RequestLocationUpdateMessage{}},
		"acp2 setting":            {Acp2SettingMessage: fp(&waE2E.Message{})},
		"fast ratchet key only": {FastRatchetKeySenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{},
			MessageContextInfo: &waE2E.MessageContextInfo{}},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			if got := convert(in, m, testCanon); got.op != opSkip {
				t.Fatalf("op %d kind %d text %q, want skip", got.op, got.msg.Kind, got.msg.Text)
			}
		})
	}
	// An album child (MEDIA_ALBUM) is a real photo of the album.
	child := &waE2E.Message{ImageMessage: img("one"), MessageContextInfo: assoc(waE2E.MessageAssociation_MEDIA_ALBUM)}
	if got := convert(in, child, testCanon); got.op != opSave || got.msg.Kind != model.KindImage {
		t.Fatalf("album child: op %d kind %d", got.op, got.msg.Kind)
	}
	if got := convert(in, &waE2E.Message{AssociatedChildMessage: fp(child)}, testCanon); got.op != opSave || got.msg.Kind != model.KindImage || got.msg.Text != "one" {
		t.Fatalf("wrapped album child: op %d kind %d", got.op, got.msg.Kind)
	}
}

// Wrappers whatsmeow does not peel for every path (quotes, nested) and
// newer ones it does not know reach their content.
func TestUnwrapMessageMoreWrappers(t *testing.T) {
	inner := &waE2E.Message{Conversation: proto.String("x")}
	for name, m := range map[string]*waE2E.Message{
		"bot invoke":           {BotInvokeMessage: fp(inner)},
		"spoiler":              {SpoilerMessage: fp(inner)},
		"group mentioned":      {GroupMentionedMessage: fp(inner)},
		"lottie sticker":       {LottieStickerMessage: fp(inner)},
		"audio sticker":        {AudioStickerMessage: fp(inner)},
		"associated child":     {AssociatedChildMessage: fp(inner)},
		"group status":         {GroupStatusMessage: fp(inner)},
		"group status v2":      {GroupStatusMessageV2: fp(inner)},
		"bot forwarded":        {BotForwardedMessage: fp(inner)},
		"question":             {QuestionMessage: fp(inner)},
		"question reply":       {QuestionReplyMessage: fp(inner)},
		"newsletter scheduled": {NewsletterScheduledMessage: fp(inner)},
		"poll v4 wrapper":      {PollCreationMessageV4: fp(inner)},
		"nested":               {EphemeralMessage: fp(&waE2E.Message{GroupStatusMessageV2: fp(inner)})},
	} {
		if got := unwrapMessage(m); got != inner {
			t.Errorf("%s: not unwrapped", name)
		}
	}
	// A wrapper without content is left as is (then skipped or unsupported).
	empty := &waE2E.Message{SpoilerMessage: &waE2E.FutureProofMessage{}}
	if unwrapMessage(empty) != empty {
		t.Error("empty wrapper unwrapped")
	}
}

func TestConvertPollVersions(t *testing.T) {
	in := info(group, dm, false)
	poll := func() *waE2E.PollCreationMessage {
		return &waE2E.PollCreationMessage{Name: proto.String("FAT done?"), SelectableOptionsCount: proto.Uint32(1),
			Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("yes")}, {OptionName: proto.String("no")}}}
	}
	for name, m := range map[string]*waE2E.Message{
		"v4": {PollCreationMessageV4: fp(&waE2E.Message{PollCreationMessageV3: poll()})},
		"v5": {PollCreationMessageV5: poll()},
		"v6": {PollCreationMessageV6: poll()},
	} {
		t.Run(name, func(t *testing.T) {
			got := convert(in, m, testCanon)
			if got.op != opSave || got.msg.Kind != model.KindPoll || got.msg.Text != "FAT done?" {
				t.Fatalf("op %d kind %d text %q", got.op, got.msg.Kind, got.msg.Text)
			}
			if got.poll == nil || !slices.Equal(got.poll.Options, []string{"yes", "no"}) || got.poll.SelectableCount != 1 {
				t.Fatalf("poll %+v", got.poll)
			}
		})
	}
}

func TestConvertInstantMedia(t *testing.T) {
	in := info(dm, dm, false)
	got := convert(in, &waE2E.Message{InstantImageMessage: img("now")}, testCanon)
	if got.op != opSave || got.msg.Kind != model.KindImage || got.msg.Text != "now" || got.media == nil || got.media.Type != int(mtypes.MediaTypeImage) {
		t.Fatalf("instant image: %+v", got)
	}
	got = convert(in, &waE2E.Message{InstantVideoMessage: &waE2E.VideoMessage{Caption: proto.String("clip"), Seconds: proto.Uint32(4)}}, testCanon)
	if got.op != opSave || got.msg.Kind != model.KindVideo || got.msg.Text != "clip" || got.media == nil || got.media.Seconds != 4 {
		t.Fatalf("instant video: %+v", got)
	}
}

// A comment under an announcement (community announcement groups, channels)
// shows as a reply to the message it comments on.
func TestConvertCommentMessage(t *testing.T) {
	in := info(group, dm, false)
	target := &waCommon.MessageKey{ID: proto.String("ANN1"), Participant: proto.String("111@lid")}
	got := convert(in, &waE2E.Message{CommentMessage: &waE2E.CommentMessage{
		Message: &waE2E.Message{Conversation: proto.String("+1 *great*")}, TargetMessageKey: target,
	}}, testCanon)
	if got.op != opSave || got.msg.Kind != model.KindText || got.msg.Text != "+1 great" || len(got.msg.Entities) != 1 {
		t.Fatalf("comment: op %d %+v", got.op, got.msg)
	}
	if got.msg.ReplyToID != "ANN1" || got.msg.ReplyToSender != "999@s.whatsapp.net" {
		t.Fatalf("comment target: %q %q", got.msg.ReplyToID, got.msg.ReplyToSender)
	}
	if got.content == nil || got.content.GetConversation() != "+1 *great*" {
		t.Fatalf("content %v", got.content)
	}
	// Its own quote wins over the comment target.
	got = convert(in, &waE2E.Message{CommentMessage: &waE2E.CommentMessage{
		Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("re"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("Q"), Participant: proto.String("555@s.whatsapp.net")}}},
		TargetMessageKey: target,
	}}, testCanon)
	if got.msg.ReplyToID != "Q" {
		t.Fatalf("quote: %q", got.msg.ReplyToID)
	}
	// A comment without content, or whose content is a reaction, is
	// not a visible row.
	if got := convert(in, &waE2E.Message{CommentMessage: &waE2E.CommentMessage{TargetMessageKey: target}}, testCanon); got.op != opSkip {
		t.Fatalf("empty comment op %d", got.op)
	}
	// A comment whose content has nothing to show is skipped.
	if got := convert(in, &waE2E.Message{CommentMessage: &waE2E.CommentMessage{
		Message: &waE2E.Message{MessageContextInfo: &waE2E.MessageContextInfo{}}, TargetMessageKey: target,
	}}, testCanon); got.op != opSkip || got.content != nil {
		t.Fatalf("empty content comment op %d", got.op)
	}
	// Without a canonicaliser the target sender only loses its device.
	got = convert(in, &waE2E.Message{CommentMessage: &waE2E.CommentMessage{
		Message:          &waE2E.Message{Conversation: proto.String("x")},
		TargetMessageKey: &waCommon.MessageKey{ID: proto.String("A"), Participant: proto.String("555:3@s.whatsapp.net")},
	}}, nil)
	if got.msg.ReplyToSender != "555@s.whatsapp.net" {
		t.Fatalf("nil canon sender %q", got.msg.ReplyToSender)
	}
	// A comment without a target is a plain message.
	got = convert(in, &waE2E.Message{CommentMessage: &waE2E.CommentMessage{Message: &waE2E.Message{Conversation: proto.String("hi")}}}, testCanon)
	if got.op != opSave || got.msg.ReplyToID != "" || got.msg.Text != "hi" {
		t.Fatalf("targetless comment %+v", got.msg)
	}
}

// Business, channel, call and payment payloads become text rows with a
// sensible summary.
func TestConvertMoreSpecialMessages(t *testing.T) {
	in := info(dm, dm, false)
	ms := proto.Int64(convAt.UnixMilli())
	cases := []struct {
		name     string
		msg      *waE2E.Message
		contains []string
	}{
		{"interactive", &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
			Header: &waE2E.InteractiveMessage_Header{Title: proto.String("Menu")},
			Body:   &waE2E.InteractiveMessage_Body{Text: proto.String("Pick *one*")},
			Footer: &waE2E.InteractiveMessage_Footer{Text: proto.String("Ambrocias")},
		}}, []string{"Menu", "Pick one"}}, // the footer is the card's (convert_business_test.go)
		{"interactive body only", &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
			Body: &waE2E.InteractiveMessage_Body{Text: proto.String("Order now")},
		}}, []string{"Order now"}},
		{"buttons header text", &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
			Header: &waE2E.ButtonsMessage_Text{Text: "Title"}, FooterText: proto.String("foot"),
		}}, []string{"Title"}},
		{"buttons response", &waE2E.Message{ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{
			Response: &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: "Yes please"},
		}}, []string{"Yes please"}},
		{"list response", &waE2E.Message{ListResponseMessage: &waE2E.ListResponseMessage{
			Title: proto.String("Pizza"), Description: proto.String("large"),
		}}, []string{"Pizza", "large"}},
		{"template reply", &waE2E.Message{TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{
			SelectedDisplayText: proto.String("Track order"),
		}}, []string{"Track order"}},
		{"interactive response", &waE2E.Message{InteractiveResponseMessage: &waE2E.InteractiveResponseMessage{
			Body: &waE2E.InteractiveResponseMessage_Body{Text: proto.String("Sent the form")},
		}}, []string{"Sent the form"}},
		{"highly structured", &waE2E.Message{HighlyStructuredMessage: &waE2E.HighlyStructuredMessage{
			HydratedHsm: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
				HydratedContentText: proto.String("Your OTP"),
			}},
		}}, []string{"Your OTP"}},
		{"scheduled call", &waE2E.Message{ScheduledCallCreationMessage: &waE2E.ScheduledCallCreationMessage{
			Title: proto.String("Standup"), ScheduledTimestampMS: ms,
		}}, []string{"📞 Scheduled call: Standup", convAt.Local().Format("Mon, Jan 2")}},
		{"scheduled call untitled", &waE2E.Message{ScheduledCallCreationMessage: &waE2E.ScheduledCallCreationMessage{}},
			[]string{"📞 Scheduled call"}},
		{"newsletter admin invite", &waE2E.Message{NewsletterAdminInviteMessage: &waE2E.NewsletterAdminInviteMessage{
			NewsletterName: proto.String("Linux News"), Caption: proto.String("be admin"),
		}}, []string{"📢 Channel admin invite: Linux News", "be admin"}},
		{"newsletter follower invite", &waE2E.Message{NewsletterFollowerInviteMessageV2: &waE2E.NewsletterFollowerInviteMessage{
			NewsletterName: proto.String("Linux News"), Caption: proto.String("follow"),
		}}, []string{"📢 Channel: Linux News", "follow"}},
		{"sticker pack", &waE2E.Message{StickerPackMessage: &waE2E.StickerPackMessage{
			Name: proto.String("Cats"), Caption: proto.String("cute"),
		}}, []string{"Sticker pack: Cats", "cute"}},
		{"request phone number", &waE2E.Message{RequestPhoneNumberMessage: &waE2E.RequestPhoneNumberMessage{}},
			[]string{"📞 Requested your phone number"}},
		{"request location", &waE2E.Message{RequestLocationMessage: &waE2E.RequestLocationMessage{}},
			[]string{"📍 Requested your location"}},
		{"event invite", &waE2E.Message{EventInviteMessage: &waE2E.EventInviteMessage{
			EventTitle: proto.String("Hack night"), StartTime: proto.Int64(convAt.Unix()), LocationName: proto.String("Lab 3"),
			Caption: proto.String("come"), IsCanceled: proto.Bool(true),
		}}, []string{"📅 Hack night (canceled)", "📍 Lab 3", "come"}},
		{"poll results", &waE2E.Message{PollResultSnapshotMessage: &waE2E.PollResultSnapshotMessage{
			Name: proto.String("Best distro?"), PollVotes: []*waE2E.PollResultSnapshotMessage_PollVote{
				{OptionName: proto.String("Arch"), OptionVoteCount: proto.Int64(7)},
				{OptionName: proto.String("Debian"), OptionVoteCount: proto.Int64(1)},
			},
		}}, []string{"📊 Best distro?", "Arch: 7 votes", "Debian: 1 vote"}},
		{"poll results v3", &waE2E.Message{PollResultSnapshotMessageV3: &waE2E.PollResultSnapshotMessage{
			Name: proto.String("Q"),
		}}, []string{"📊 Q"}},
		{"product", &waE2E.Message{ProductMessage: &waE2E.ProductMessage{
			Product: &waE2E.ProductMessage_ProductSnapshot{Title: proto.String("Biryani")}, Body: proto.String("spicy"),
		}}, []string{"🛍 Biryani", "spicy"}},
		{"order", &waE2E.Message{OrderMessage: &waE2E.OrderMessage{
			OrderTitle: proto.String("Lunch"), Message: proto.String("by 1 pm"),
		}}, []string{"🛒 Order: Lunch", "by 1 pm"}},
		{"order untitled", &waE2E.Message{OrderMessage: &waE2E.OrderMessage{}}, []string{"🛒 Order"}},
		{"send payment", &waE2E.Message{SendPaymentMessage: &waE2E.SendPaymentMessage{
			NoteMessage: &waE2E.Message{Conversation: proto.String("for tea")},
		}}, []string{"💳 Payment", "for tea"}},
		{"request payment", &waE2E.Message{RequestPaymentMessage: &waE2E.RequestPaymentMessage{
			NoteMessage: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("split")}},
		}}, []string{"💳 Payment request", "split"}},
		{"decline payment", &waE2E.Message{DeclinePaymentRequestMessage: &waE2E.DeclinePaymentRequestMessage{}},
			[]string{"💳 Payment request declined"}},
		{"cancel payment", &waE2E.Message{CancelPaymentRequestMessage: &waE2E.CancelPaymentRequestMessage{}},
			[]string{"💳 Payment request canceled"}},
		{"payment invite", &waE2E.Message{PaymentInviteMessage: &waE2E.PaymentInviteMessage{}}, []string{"💳 Payment"}},
		{"question response", &waE2E.Message{QuestionResponseMessage: &waE2E.QuestionResponseMessage{Text: proto.String("42")}},
			[]string{"42"}},
		{"group status mention", &waE2E.Message{GroupStatusMentionMessage: fp(&waE2E.Message{})},
			[]string{"Mentioned this group in a status"}},
		{"status mention", &waE2E.Message{StatusMentionMessage: fp(&waE2E.Message{})},
			[]string{"Mentioned you in a status"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := convert(in, c.msg, testCanon)
			if got.op != opSave || got.msg.Kind != model.KindText {
				t.Fatalf("op %d kind %d text %q, want a text row", got.op, got.msg.Kind, got.msg.Text)
			}
			for _, s := range c.contains {
				if !strings.Contains(got.msg.Text, s) {
					t.Errorf("text %q lacks %q", got.msg.Text, s)
				}
			}
			for _, e := range got.msg.Entities {
				if e.Offset < 0 || e.Offset+e.Length > len(got.msg.Text) {
					t.Fatalf("entity %+v outside %q", e, got.msg.Text)
				}
			}
		})
	}
}

// Business messages carry ContextInfo: replies keep their quote.
func TestConvertSpecialMessageKeepsReply(t *testing.T) {
	ci := &waE2E.ContextInfo{StanzaID: proto.String("Q1"), Participant: proto.String("111@lid"), IsForwarded: proto.Bool(true)}
	for name, m := range map[string]*waE2E.Message{
		"list response":  {ListResponseMessage: &waE2E.ListResponseMessage{Title: proto.String("x"), ContextInfo: ci}},
		"location":       {LocationMessage: &waE2E.LocationMessage{ContextInfo: ci}},
		"buttons":        {ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("x"), ContextInfo: ci}},
		"event invite":   {EventInviteMessage: &waE2E.EventInviteMessage{EventTitle: proto.String("e"), ContextInfo: ci}},
		"template reply": {TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{SelectedDisplayText: proto.String("x"), ContextInfo: ci}},
	} {
		got := convert(info(group, dm, false), m, testCanon)
		if got.msg.ReplyToID != "Q1" || got.msg.ReplyToSender != "999@s.whatsapp.net" || !got.msg.Forwarded {
			t.Errorf("%s: reply %q sender %q fwd %v", name, got.msg.ReplyToID, got.msg.ReplyToSender, got.msg.Forwarded)
		}
	}
}

// Content that has nothing to show stays unsupported rather than an empty
// text row.
func TestConvertEmptySpecialsStayUnsupported(t *testing.T) {
	in := info(dm, dm, false)
	for name, m := range map[string]*waE2E.Message{
		"interactive":          {InteractiveMessage: &waE2E.InteractiveMessage{}},
		"buttons response":     {ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{}},
		"list response":        {ListResponseMessage: &waE2E.ListResponseMessage{}},
		"template reply":       {TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{}},
		"interactive response": {InteractiveResponseMessage: &waE2E.InteractiveResponseMessage{}},
		"highly structured":    {HighlyStructuredMessage: &waE2E.HighlyStructuredMessage{}},
		"product":              {ProductMessage: &waE2E.ProductMessage{}},
		"question response":    {QuestionResponseMessage: &waE2E.QuestionResponseMessage{}},
		"rich response":        {RichResponseMessage: &waE2E.AIRichResponseMessage{}},
	} {
		if got := convert(in, m, testCanon); got.op != opSave || got.msg.Kind != model.KindUnsupported {
			t.Errorf("%s: op %d kind %d text %q, want unsupported", name, got.op, got.msg.Kind, got.msg.Text)
		}
	}
}

// contentFields names the set top-level fields of an unsupported payload
// for the log (never their values).
func TestContentFields(t *testing.T) {
	m := &waE2E.Message{RichResponseMessage: &waE2E.AIRichResponseMessage{}, MessageContextInfo: &waE2E.MessageContextInfo{}}
	if got := contentFields(m); !slices.Equal(got, []string{"richResponseMessage"}) {
		t.Fatalf("%v", got)
	}
	if got := contentFields(nil); got != nil {
		t.Fatalf("nil: %v", got)
	}
	// Fields this protobuf version does not know are named by number
	// (once each, never their bytes).
	u := &waE2E.Message{}
	var raw []byte
	raw = protowire.AppendTag(raw, 9999, protowire.BytesType)
	raw = protowire.AppendBytes(raw, []byte("secret content"))
	raw = protowire.AppendTag(raw, 9999, protowire.BytesType)
	raw = protowire.AppendBytes(raw, []byte("x"))
	raw = protowire.AppendTag(raw, 77, protowire.VarintType)
	raw = protowire.AppendVarint(raw, 1)
	u.ProtoReflect().SetUnknown(raw)
	if got := contentFields(u); !slices.Equal(got, []string{"#77", "#9999"}) {
		t.Fatalf("unknown: %v", got)
	}
	// Malformed unknown bytes: whatever parses is named, nothing panics.
	bad := &waE2E.Message{}
	bad.ProtoReflect().SetUnknown([]byte{0xff})
	_ = contentFields(bad)
}

// Editing a comment (an announcement or channel comment) keeps it a text
// row: the comment wrapper inside the edit is unwrapped.
func TestConvertCommentEdit(t *testing.T) {
	in := info(group, dm, false)
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("C1"), EditedMessage: &waE2E.Message{CommentMessage: &waE2E.CommentMessage{
			Message: &waE2E.Message{Conversation: proto.String("fixed *typo*")}, TargetMessageKey: mkey("ANN1")}}}}
	got := convert(in, edit, testCanon)
	if got.op != opEdit || got.target != "C1" || got.msg.Kind != model.KindText || got.msg.Text != "fixed typo" || len(got.msg.Entities) != 1 {
		t.Fatalf("comment edit: op %d %+v", got.op, got.msg)
	}
	// A comment edit without content edits nothing.
	empty := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("C1"), EditedMessage: &waE2E.Message{CommentMessage: &waE2E.CommentMessage{TargetMessageKey: mkey("ANN1")}}}}
	if got := convert(in, empty, testCanon); got.op != opSkip {
		t.Fatalf("empty comment edit op %d", got.op)
	}
}

// An unknown payload is still stored (hidden: store.Hidden) and its field
// names are logged so the type can be identified; known ones log nothing.
func TestUnsupportedPayloadLogged(t *testing.T) {
	b, _ := newTestBackend(t)
	lg := &recLog{}
	b.log = lg
	b.handleEvent(msgEvent(dm, dm, "u1", false, convAt, &waE2E.Message{RichResponseMessage: &waE2E.AIRichResponseMessage{}}))
	if got := mustMsg(t, b, dm, "u1"); got.Kind != model.KindUnsupported {
		t.Fatalf("kind %d", got.Kind)
	}
	if !lg.has("INFO", "unsupported message u1") || !lg.has("INFO", "richResponseMessage") {
		t.Fatalf("not logged: %v", lg.lines)
	}
	b.handleEvent(msgEvent(dm, dm, "t1", false, convAt, text("hi")))
	if lg.has("INFO", "t1") {
		t.Fatalf("text logged: %v", lg.lines)
	}
}
