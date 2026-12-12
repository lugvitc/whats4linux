package backend

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Message types beyond the common ones (real-account testing found 569
// "Unsupported message" rows): side payloads that WhatsApp never shows as
// a message of their own are skipped, the rest become the closest kind
// with a short text.

// hiddenAssociations are message associations whose message belongs to
// another one and is not shown on its own: the HD/original copies of a
// photo or video (dual upload), an event's cover image, a motion photo's
// video, a sticker's annotation, an option added to a poll. Album photos
// (MEDIA_ALBUM) are real messages.
var hiddenAssociations = map[waE2E.MessageAssociation_AssociationType]bool{
	waE2E.MessageAssociation_EVENT_COVER_IMAGE:             true,
	waE2E.MessageAssociation_HD_VIDEO_DUAL_UPLOAD:          true,
	waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD:          true,
	waE2E.MessageAssociation_STICKER_ANNOTATION:            true,
	waE2E.MessageAssociation_MOTION_PHOTO:                  true,
	waE2E.MessageAssociation_HEVC_VIDEO_DUAL_UPLOAD:        true,
	waE2E.MessageAssociation_POLL_ADD_OPTION:               true,
	waE2E.MessageAssociation_AV1_VIDEO_DUAL_UPLOAD:         true,
	waE2E.MessageAssociation_STREAMED_HD_VIDEO_DUAL_UPLOAD: true,
	waE2E.MessageAssociation_ORIGINAL_VIDEO_DUAL_UPLOAD:    true,
	waE2E.MessageAssociation_ORIGINAL_IMAGE_DUAL_UPLOAD:    true,
}

// associatedOnly reports a message that only accompanies another one (a
// hidden association on any wrapper layer).
func associatedOnly(raw *waE2E.Message) bool {
	for m := raw; m != nil; m = unwrapOnce(m) {
		if hiddenAssociations[m.GetMessageContextInfo().GetMessageAssociation().GetAssociationType()] {
			return true
		}
	}
	return false
}

// isHidden reports payloads that are not a message of their own: album
// headers (the photos arrive separately), media attached to an event or a
// poll option, key and history bookkeeping, settings, call signalling and
// status-only interactions.
func isHidden(msg *waE2E.Message) bool {
	return msg.GetAlbumMessage() != nil || msg.GetEventCoverImage() != nil ||
		msg.GetPollCreationOptionImageMessage() != nil || msg.GetPollAddOptionMessage() != nil ||
		msg.GetMessageHistoryNotice() != nil || msg.GetGroupRootKeyShare() != nil ||
		msg.GetRootSecretDistributeMessage() != nil || msg.GetStickerSyncRmrMessage() != nil ||
		msg.GetLimitSharingMessage() != nil || msg.GetAcp2SettingMessage() != nil ||
		msg.GetCall() != nil || msg.GetChat() != nil || msg.GetBcallMessage() != nil ||
		msg.GetScheduledCallEditMessage() != nil || msg.GetRequestLocationUpdateMessage() != nil ||
		msg.GetStatusAddYours() != nil || msg.GetStatusQuestionAnswerMessage() != nil ||
		msg.GetStatusStickerInteractionMessage() != nil || msg.GetStatusLinkPreviewMetadata() != nil ||
		msg.GetBotTaskMessage() != nil || msg.GetBotPlatformRegistrationSuccessMessage() != nil ||
		msg.GetBotGroupParticipantMessage() != nil || msg.GetNewsletterAdminProfileMessage() != nil ||
		msg.GetNewsletterAdminProfileStatusMessage() != nil
}

// convertComment converts a comment (on a community announcement or a
// channel post): its content, shown as a reply to the commented message
// unless it quotes one itself. A comment without content is skipped.
func convertComment(info types.MessageInfo, cm *waE2E.CommentMessage, canon func(types.JID) types.JID) converted {
	inner := unwrapMessage(cm.GetMessage())
	if inner == nil {
		return converted{}
	}
	c := convertContent(info, inner, canon)
	if c.op == opSkip {
		return c
	}
	c.content = inner
	if key := cm.GetTargetMessageKey(); c.op == opSave && c.msg.ReplyToID == "" && key.GetID() != "" {
		if canon == nil {
			canon = nonAD
		}
		c.msg.ReplyToID = key.GetID()
		c.msg.ReplyToSender = canonJIDString(canon, key.GetParticipant())
	}
	return c
}

// imageOf is the photo of msg (an instant photo too), nil when none.
func imageOf(msg *waE2E.Message) *waE2E.ImageMessage {
	if img := msg.GetImageMessage(); img != nil {
		return img
	}
	return msg.GetInstantImageMessage()
}

// videoOf is the video of msg (a video note or instant video too), nil
// when none.
func videoOf(msg *waE2E.Message) *waE2E.VideoMessage {
	for _, v := range []*waE2E.VideoMessage{msg.GetVideoMessage(), msg.GetPtvMessage(), msg.GetInstantVideoMessage()} {
		if v != nil {
			return v
		}
	}
	return nil
}

// joinLines joins the non-empty parts with newlines.
func joinLines(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n")
}

// moreMarkup returns the WhatsApp-markup body of business and reply
// message types: interactive messages, buttons with a header, the replies
// to buttons, lists, templates and interactive messages, templated (HSM)
// messages and question answers. ok is false when there is no text.
func moreMarkup(msg *waE2E.Message) (string, bool) {
	var s string
	switch {
	case msg.GetInteractiveMessage() != nil:
		im := msg.GetInteractiveMessage()
		s = joinLines(im.GetHeader().GetTitle(), im.GetBody().GetText(), im.GetFooter().GetText())
	case msg.GetButtonsMessage() != nil:
		bm := msg.GetButtonsMessage()
		s = joinLines(bm.GetText(), bm.GetFooterText())
	case msg.GetButtonsResponseMessage() != nil:
		s = msg.GetButtonsResponseMessage().GetSelectedDisplayText()
	case msg.GetListResponseMessage() != nil:
		lr := msg.GetListResponseMessage()
		s = joinLines(lr.GetTitle(), lr.GetDescription())
	case msg.GetTemplateButtonReplyMessage() != nil:
		s = msg.GetTemplateButtonReplyMessage().GetSelectedDisplayText()
	case msg.GetInteractiveResponseMessage() != nil:
		s = msg.GetInteractiveResponseMessage().GetBody().GetText()
	case msg.GetHighlyStructuredMessage() != nil:
		s = msg.GetHighlyStructuredMessage().GetHydratedHsm().GetHydratedTemplate().GetHydratedContentText()
	case msg.GetQuestionResponseMessage() != nil:
		s = msg.GetQuestionResponseMessage().GetText()
	}
	return s, strings.TrimSpace(s) != ""
}

// noteText is the text of a payment's note.
func noteText(note *waE2E.Message) string {
	if s := note.GetConversation(); s != "" {
		return s
	}
	return note.GetExtendedTextMessage().GetText()
}

// eventTime formats an event or call time (local).
func eventTime(t time.Time) string { return t.Local().Format("Mon, Jan 2 · 3:04 PM") }

// moreText renders scheduled calls, channel invites, sticker packs,
// requests, event invites, poll results, products, orders, payments and
// status mentions as plain text. It reports false for unknown content (or
// a product without a title).
func moreText(c *converted, msg *waE2E.Message) bool {
	var t textBuilder
	switch {
	case msg.GetScheduledCallCreationMessage() != nil:
		sc := msg.GetScheduledCallCreationMessage()
		head := "📞 Scheduled call"
		if sc.GetTitle() != "" {
			head += ": " + sc.GetTitle()
		}
		t.line(head)
		if ms := sc.GetScheduledTimestampMS(); ms > 0 {
			t.line(eventTime(time.UnixMilli(ms)))
		}
	case msg.GetNewsletterAdminInviteMessage() != nil:
		inv := msg.GetNewsletterAdminInviteMessage()
		t.line("📢 Channel admin invite: " + inv.GetNewsletterName())
		if inv.GetCaption() != "" {
			t.line(inv.GetCaption())
		}
	case msg.GetNewsletterFollowerInviteMessageV2() != nil:
		inv := msg.GetNewsletterFollowerInviteMessageV2()
		t.line("📢 Channel: " + inv.GetNewsletterName())
		if inv.GetCaption() != "" {
			t.line(inv.GetCaption())
		}
	case msg.GetStickerPackMessage() != nil:
		sp := msg.GetStickerPackMessage()
		t.line("Sticker pack: " + sp.GetName())
		if sp.GetCaption() != "" {
			t.line(sp.GetCaption())
		}
	case msg.GetRequestPhoneNumberMessage() != nil:
		t.line("📞 Requested your phone number")
	case msg.GetRequestLocationMessage() != nil:
		t.line("📍 Requested your location")
	case msg.GetEventInviteMessage() != nil:
		eventInviteLines(&t, msg.GetEventInviteMessage())
	case msg.GetPollResultSnapshotMessage() != nil || msg.GetPollResultSnapshotMessageV3() != nil:
		pr := msg.GetPollResultSnapshotMessage()
		if pr == nil {
			pr = msg.GetPollResultSnapshotMessageV3()
		}
		t.line("📊 " + pr.GetName())
		for _, v := range pr.GetPollVotes() {
			unit := "votes"
			if v.GetOptionVoteCount() == 1 {
				unit = "vote"
			}
			t.line(fmt.Sprintf("%s: %d %s", v.GetOptionName(), v.GetOptionVoteCount(), unit))
		}
	case msg.GetProductMessage().GetProduct().GetTitle() != "":
		pm := msg.GetProductMessage()
		t.line("🛍 " + pm.GetProduct().GetTitle())
		if pm.GetBody() != "" {
			t.line(pm.GetBody())
		}
	case msg.GetOrderMessage() != nil:
		om := msg.GetOrderMessage()
		head := "🛒 Order"
		if om.GetOrderTitle() != "" {
			head += ": " + om.GetOrderTitle()
		}
		t.line(head)
		if om.GetMessage() != "" {
			t.line(om.GetMessage())
		}
	case msg.GetGroupStatusMentionMessage() != nil:
		t.line("📢 Mentioned this group in a status")
	case msg.GetStatusMentionMessage() != nil:
		t.line("📢 Mentioned you in a status")
	default:
		if !paymentText(&t, msg) {
			return false
		}
	}
	c.msg.Text, c.msg.Entities = t.b.String(), t.ents
	return true
}

func eventInviteLines(t *textBuilder, ev *waE2E.EventInviteMessage) {
	head := "📅 " + ev.GetEventTitle()
	if ev.GetIsCanceled() {
		head += " (canceled)"
	}
	t.line(head)
	if ev.GetStartTime() > 0 {
		t.line(eventTime(time.Unix(ev.GetStartTime(), 0)))
	}
	if ev.GetLocationName() != "" {
		t.line("📍 " + ev.GetLocationName())
	}
	if ev.GetCaption() != "" {
		t.line(ev.GetCaption())
	}
}

// paymentText writes the summary of a payment message (WhatsApp Pay) and
// reports whether msg is one.
func paymentText(t *textBuilder, msg *waE2E.Message) bool {
	var head, note string
	switch {
	case msg.GetSendPaymentMessage() != nil:
		head, note = "💳 Payment", noteText(msg.GetSendPaymentMessage().GetNoteMessage())
	case msg.GetRequestPaymentMessage() != nil:
		head, note = "💳 Payment request", noteText(msg.GetRequestPaymentMessage().GetNoteMessage())
	case msg.GetDeclinePaymentRequestMessage() != nil:
		head = "💳 Payment request declined"
	case msg.GetCancelPaymentRequestMessage() != nil:
		head = "💳 Payment request canceled"
	case msg.GetPaymentInviteMessage() != nil, msg.GetPaymentReminderMessage() != nil,
		msg.GetSplitPaymentMessage() != nil, msg.GetSplitPaymentUpdateMessage() != nil,
		msg.GetPaymentDetailsMessage() != nil:
		head = "💳 Payment"
	default:
		return false
	}
	t.line(head)
	if note != "" {
		t.line(note)
	}
	return true
}

// contentFields names the set top-level fields of msg (protobuf names,
// never values) except key material and context, for logging payloads
// convert does not know.
func contentFields(msg *waE2E.Message) []string {
	if msg == nil {
		return nil
	}
	var out []string
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		switch fd.Name() {
		case "messageContextInfo", "senderKeyDistributionMessage", "fastRatchetKeySenderKeyDistributionMessage":
		default:
			out = append(out, string(fd.Name()))
		}
		return true
	})
	// Fields this protobuf version does not know (truly new types): by
	// number, once each, never their bytes.
	seen := map[protowire.Number]bool{}
	var nums []protowire.Number
	for raw := msg.ProtoReflect().GetUnknown(); len(raw) > 0; {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			break
		}
		raw = raw[n:]
		if m := protowire.ConsumeFieldValue(num, typ, raw); m < 0 {
			raw = nil
		} else {
			raw = raw[m:]
		}
		if !seen[num] {
			seen[num] = true
			nums = append(nums, num)
		}
	}
	slices.Sort(nums)
	for _, num := range nums {
		out = append(out, fmt.Sprintf("#%d", num))
	}
	return out
}
