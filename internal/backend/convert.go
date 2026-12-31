package backend

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// opKind is what a converted protobuf message does to the store.
type opKind uint8

const (
	opSkip     opKind = iota // protocol noise: nothing to store or show
	opSave                   // a new visible message (msg + optional aux rows)
	opEdit                   // replace target's text and entities (msg.Text/Entities)
	opRevoke                 // mark target deleted for everyone
	opReaction               // msg.SenderID reacts to target with emoji ("" removes)
	opPollVote               // msg.SenderID voted on poll target (decrypted by the caller)
	opPin                    // pin (pin=true, for expiry; 0 = no end) or unpin target
)

// converted is the store operation derived from one WhatsApp message.
// msg always carries the header (canonical chat, sender, time) of the
// incoming message; for opEdit, msg.ID is the edited message.
type converted struct {
	op      opKind
	msg     model.Message
	target  string
	emoji   string
	pin     bool
	expiry  time.Duration
	media   *store.Media
	preview *store.LinkPreview
	poll    *store.Poll
	card    *model.BusinessCard // business card (buttons, list, template, interactive)
	event   *model.CalendarEvent
	// noBump: storing the message must not move its chat's preview or
	// order when the chat already has activity (an orphan history edit
	// stands for an older message; its time is the edit's).
	noBump bool
	// raw is the whatsmeow message this was converted from, for hooks
	// (saveHook, opAppliedHook); nil when unknown. Never modified.
	raw *events.Message
	// content is the unwrapped protobuf content convert used (nil for
	// opSkip and synthetic rows), for save hooks. Never modified.
	content *waE2E.Message
	// sent marks our own send (sendAndStore): save hooks see live=true.
	sent bool
}

// unwrapMessage peels container messages (ephemeral, view-once, device-sent,
// document-with-caption, edited, bot, spoiler, group-mention, sticker,
// associated-child, group-status, question, poll-v4 …) off to reach the
// content. whatsmeow does this for the common wrappers of live and history
// messages, but not for quoted copies nor for the newer wrappers.
func unwrapMessage(m *waE2E.Message) *waE2E.Message {
	for m != nil {
		inner := unwrapOnce(m)
		if inner == nil {
			return m
		}
		m = inner
	}
	return m
}

// unwrapOnce is the content of wrapper m, nil when m is not a wrapper (or
// an empty one).
func unwrapOnce(m *waE2E.Message) *waE2E.Message {
	if inner := m.GetDeviceSentMessage().GetMessage(); inner != nil {
		return inner
	}
	for _, w := range []*waE2E.FutureProofMessage{
		m.GetEphemeralMessage(), m.GetViewOnceMessage(), m.GetViewOnceMessageV2(),
		m.GetViewOnceMessageV2Extension(), m.GetDocumentWithCaptionMessage(), m.GetEditedMessage(),
		m.GetBotInvokeMessage(), m.GetSpoilerMessage(), m.GetGroupMentionedMessage(),
		m.GetLottieStickerMessage(), m.GetAudioStickerMessage(), m.GetAssociatedChildMessage(),
		m.GetGroupStatusMessage(), m.GetGroupStatusMessageV2(), m.GetBotForwardedMessage(),
		m.GetQuestionMessage(), m.GetQuestionReplyMessage(), m.GetNewsletterScheduledMessage(),
		m.GetPollCreationMessageV4(),
	} {
		if inner := w.GetMessage(); inner != nil {
			return inner
		}
	}
	return nil
}

// pollFromMessage returns the poll creation payload of any version.
func pollFromMessage(msg *waE2E.Message) *waE2E.PollCreationMessage {
	if poll := msg.GetPollCreationMessage(); poll != nil {
		return poll
	}
	for _, poll := range []*waE2E.PollCreationMessage{
		msg.GetPollCreationMessageV2(), msg.GetPollCreationMessageV3(),
		msg.GetPollCreationMessageV5(), msg.GetPollCreationMessageV6(),
	} {
		if poll != nil {
			return poll
		}
	}
	return nil
}

// isNoise reports payloads that are protocol or encrypted side data rather
// than something to show: encrypted reactions/comments/event responses,
// call logs, placeholders, secret-encrypted wrappers, history
// bundles and status notifications.
func isNoise(msg *waE2E.Message) bool {
	return msg.GetEncReactionMessage() != nil || msg.GetEncCommentMessage() != nil ||
		msg.GetEncEventResponseMessage() != nil ||
		msg.GetPlaceholderMessage() != nil || msg.GetSecretEncryptedMessage() != nil ||
		msg.GetMessageHistoryBundle() != nil ||
		msg.GetStatusNotificationMessage() != nil
}

// isEmptyContent reports a message that only carries key material or
// context (sender key distribution, message secret): nothing to show.
func isEmptyContent(msg *waE2E.Message) bool {
	c := proto.Clone(msg).(*waE2E.Message)
	c.SenderKeyDistributionMessage = nil
	c.FastRatchetKeySenderKeyDistributionMessage = nil
	c.MessageContextInfo = nil
	return proto.Size(c) == 0
}

// validUTF8 replaces invalid UTF-8 in a remote string (names, file names,
// titles) with U+FFFD: everything above the backend may assume valid text
// (GTK labels and Pango reject invalid UTF-8).
func validUTF8(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }

func nonAD(j types.JID) types.JID {
	if j.IsEmpty() {
		return j
	}
	return j.ToNonAD()
}

// convert turns one WhatsApp message into a store operation. canon maps
// chat, sender, mention and quoted-participant JIDs to their stored form
// (LID→PN); nil only strips device parts. Pure: no I/O.
func convert(info types.MessageInfo, raw *waE2E.Message, canon func(types.JID) types.JID) converted {
	if associatedOnly(raw) {
		return converted{}
	}
	msg := unwrapMessage(raw)
	if cm := msg.GetCommentMessage(); cm != nil {
		return convertComment(info, cm, canon)
	}
	c := convertContent(info, msg, canon)
	if c.op != opSkip {
		c.content = msg
	}
	if c.op == opSave {
		c.msg.ViewOnce = isViewOnce(raw, msg)
		if c.media != nil && !c.msg.ViewOnce && (c.msg.Kind == model.KindImage || c.msg.Kind == model.KindVideo) {
			for layer := raw; layer != nil; layer = unwrapOnce(layer) {
				a := layer.GetMessageContextInfo().GetMessageAssociation()
				if a.GetAssociationType() == waE2E.MessageAssociation_MEDIA_ALBUM {
					if id := a.GetParentMessageKey().GetID(); validMessageID(id) == nil {
						c.media.AlbumID = id
					}
					break
				}
			}
		}
	}
	return c
}

// isViewOnce reports whether raw (with content msg) is a view-once
// message: one of the view-once wrappers, or media flagged view-once.
func isViewOnce(raw, msg *waE2E.Message) bool {
	for m := raw; m != nil; m = unwrapOnce(m) {
		if m.GetViewOnceMessage() != nil || m.GetViewOnceMessageV2() != nil || m.GetViewOnceMessageV2Extension() != nil {
			return true
		}
	}
	return msg.GetImageMessage().GetViewOnce() || msg.GetVideoMessage().GetViewOnce() || msg.GetAudioMessage().GetViewOnce()
}

// convertContent is convert of the unwrapped content msg.
func convertContent(info types.MessageInfo, msg *waE2E.Message, canon func(types.JID) types.JID) converted {
	if canon == nil {
		canon = nonAD
	}
	if msg == nil {
		return converted{}
	}
	head := model.Message{
		ID: info.ID, ChatID: canon(info.Chat).String(), SenderID: canon(info.Sender).String(),
		SenderName: validUTF8(info.PushName), FromMe: info.IsFromMe, At: info.Timestamp,
		Kind: model.KindText, Status: model.StatusSent,
	}
	switch {
	case msg.GetProtocolMessage() != nil:
		return convertProtocol(head, msg.GetProtocolMessage(), canon)
	case msg.GetReactionMessage() != nil:
		r := msg.GetReactionMessage()
		return targeted(head, opReaction, r.GetKey().GetID(), func(c *converted) { c.emoji = r.GetText() })
	case msg.GetPollUpdateMessage() != nil:
		return targeted(head, opPollVote, msg.GetPollUpdateMessage().GetPollCreationMessageKey().GetID(), nil)
	case msg.GetPinInChatMessage() != nil:
		return convertPin(head, msg)
	case msg.GetCallLogMesssage() != nil:
		head.Kind = model.KindCall
		call := msg.GetCallLogMesssage()
		// The protobuf getter defaults to CONNECTED even for an empty stub.
		if call.CallOutcome == nil {
			return converted{}
		}
		title := "Voice call"
		if call.GetIsVideo() {
			title = "Video call"
		}
		if !info.IsFromMe && call.GetCallOutcome() == waE2E.CallLogMessage_MISSED {
			title = "Missed " + strings.ToLower(title)
		}
		detail := "No answer"
		switch call.GetCallOutcome() {
		case waE2E.CallLogMessage_CONNECTED:
			if secs := call.GetDurationSecs(); secs > 0 {
				detail = callDuration(secs)
			} else {
				detail = "Connected"
			}
		case waE2E.CallLogMessage_ACCEPTED_ELSEWHERE:
			detail = "Answered on another device"
		case waE2E.CallLogMessage_MISSED:
			if !info.IsFromMe {
				detail = "Click to call back"
			}
		case waE2E.CallLogMessage_REJECTED:
			detail = "Declined"
		case waE2E.CallLogMessage_FAILED:
			detail = "Failed"
		}
		head.Text = title + "\n" + detail
		return converted{op: opSave, msg: head}
	case msg.GetKeepInChatMessage() != nil:
		k := msg.GetKeepInChatMessage()
		head.Kind = model.KindGroupNotice
		switch k.GetKeepType() {
		case waE2E.KeepType_KEEP_FOR_ALL:
			head.Text = "kept a message"
		case waE2E.KeepType_UNDO_KEEP_FOR_ALL:
			head.Text = "stopped keeping a message"
		default:
			return converted{}
		}
		return converted{op: opSave, msg: head}
	case isNoise(msg), isHidden(msg), isEmptyContent(msg):
		return converted{}
	}
	c := converted{op: opSave, msg: head}
	fillContent(&c, msg, canon)
	return c
}

// isEditMessage reports whether raw (a history-sync payload) is an edit.
// whatsmeow's ParseWebMessage turns edits into the edited content under the
// target's ID, which convert would see as a new message.
func isEditMessage(raw *waE2E.Message) bool {
	return unwrapMessage(raw).GetProtocolMessage().GetType() == waE2E.ProtocolMessage_MESSAGE_EDIT
}

// asEdit turns a converted message that is really an edit of the message
// with the same ID into an edit operation.
func asEdit(c converted) converted {
	if c.op != opSave {
		return c
	}
	return converted{op: opEdit, target: c.msg.ID, msg: editedCopy(c.msg), content: c.content}
}

func editedCopy(m model.Message) model.Message {
	m.Edited = true
	return m
}

// targeted builds an operation on another message; a missing target skips.
func targeted(head model.Message, op opKind, target string, f func(*converted)) converted {
	if target == "" {
		return converted{}
	}
	c := converted{op: op, msg: head, target: target}
	if f != nil {
		f(&c)
	}
	return c
}

func convertProtocol(head model.Message, p *waE2E.ProtocolMessage, canon func(types.JID) types.JID) converted {
	switch p.GetType() {
	case waE2E.ProtocolMessage_MESSAGE_EDIT:
		edited := unwrapMessage(p.GetEditedMessage())
		if cm := edited.GetCommentMessage(); cm != nil {
			// An edited comment: its content is the new text (the reply
			// context of the row stays as stored).
			edited = unwrapMessage(cm.GetMessage())
		}
		if edited == nil {
			return converted{}
		}
		return targeted(head, opEdit, p.GetKey().GetID(), func(c *converted) {
			c.msg.ID, c.msg.Edited = c.target, true
			body := converted{msg: c.msg}
			fillContent(&body, edited, canon)
			c.msg.Event = body.event
			c.msg.Kind, c.msg.Text, c.msg.Entities = body.msg.Kind, body.msg.Text, body.msg.Entities
		})
	case waE2E.ProtocolMessage_REVOKE:
		return targeted(head, opRevoke, p.GetKey().GetID(), nil)
	}
	return converted{}
}

func convertPin(head model.Message, msg *waE2E.Message) converted {
	p := msg.GetPinInChatMessage()
	var pin bool
	switch p.GetType() {
	case waE2E.PinInChatMessage_PIN_FOR_ALL:
		pin = true
	case waE2E.PinInChatMessage_UNPIN_FOR_ALL:
	default:
		return converted{}
	}
	return targeted(head, opPin, p.GetKey().GetID(), func(c *converted) {
		c.pin = pin
		if pin {
			c.expiry = time.Duration(msg.GetMessageContextInfo().GetMessageAddOnDurationInSecs()) * time.Second
		}
	})
}

// mediaSource is the download reference every WhatsApp media message has.
type mediaSource interface {
	GetURL() string
	GetMimetype() string
	GetDirectPath() string
	GetMediaKey() []byte
	GetFileSHA256() []byte
	GetFileEncSHA256() []byte
	GetFileLength() uint64
	GetMediaKeyTimestamp() int64
}

func mediaOf(t mtypes.MediaType, src mediaSource) *store.Media {
	return &store.Media{
		Type: int(t), URL: src.GetURL(), Mimetype: src.GetMimetype(), DirectPath: src.GetDirectPath(),
		MediaKey: src.GetMediaKey(), FileSHA256: src.GetFileSHA256(), FileEncSHA256: src.GetFileEncSHA256(),
		FileLength: fileLength(src.GetFileLength()), MediaKeyTimestamp: max(src.GetMediaKeyTimestamp(), 0),
	}
}

// fileLength converts a protobuf file size; sizes beyond int64 are unknown (0).
func fileLength(n uint64) int64 {
	if n > math.MaxInt64 {
		return 0
	}
	return int64(n)
}

// fillContent sets kind, text, entities, reply/forward info and aux rows of
// a visible message from its (unwrapped) content.
func fillContent(c *converted, msg *waE2E.Message, canon func(types.JID) types.JID) {
	var ci *waE2E.ContextInfo
	markup := ""
	m := &c.msg
	switch {
	case msg.GetConversation() != "":
		markup = msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		etm := msg.GetExtendedTextMessage()
		markup, ci = etm.GetText(), etm.GetContextInfo()
		c.preview = linkPreviewOf(etm)
	case imageOf(msg) != nil:
		img := imageOf(msg)
		m.Kind, markup, ci = model.KindImage, img.GetCaption(), img.GetContextInfo()
		c.media = imageMedia(img)
	case videoOf(msg) != nil:
		vid := videoOf(msg)
		m.Kind, markup, ci = model.KindVideo, vid.GetCaption(), vid.GetContextInfo()
		c.media = videoMedia(vid)
		c.media.PTV = vid == msg.GetPtvMessage() // the video shown is the note
	case msg.GetAudioMessage() != nil:
		aud := msg.GetAudioMessage()
		m.Kind, ci = model.KindAudio, aud.GetContextInfo()
		c.media = mediaOf(mtypes.MediaTypeAudio, aud)
		c.media.Seconds, c.media.PTT = int(aud.GetSeconds()), aud.GetPTT()
	case msg.GetDocumentMessage() != nil:
		doc := msg.GetDocumentMessage()
		m.Kind, markup, ci, m.FileName = model.KindDocument, doc.GetCaption(), doc.GetContextInfo(), validUTF8(doc.GetFileName())
		c.media = documentMedia(doc, m.FileName)
	case msg.GetStickerMessage() != nil:
		st := msg.GetStickerMessage()
		m.Kind, ci = model.KindSticker, st.GetContextInfo()
		c.media = mediaOf(mtypes.MediaTypeSticker, st)
		c.media.Width, c.media.Height = int(st.GetWidth()), int(st.GetHeight())
	case pollFromMessage(msg) != nil:
		poll := pollFromMessage(msg)
		m.Kind, ci = model.KindPoll, poll.GetContextInfo()
		m.Text = validUTF8(poll.GetName())
		opts := make([]string, 0, len(poll.GetOptions()))
		for _, o := range poll.GetOptions() {
			opts = append(opts, validUTF8(o.GetOptionName()))
		}
		c.poll = &store.Poll{Name: m.Text, Options: opts, SelectableCount: int(poll.GetSelectableOptionsCount()), HideVoterNames: poll.GetHideParticipantName()}
		if poll.GetEndTime() > 0 {
			c.poll.EndTime = time.UnixMilli(poll.GetEndTime())
		}
	case msg.GetEventInviteMessage() != nil:
		invite := msg.GetEventInviteMessage()
		ci = invite.GetContextInfo()
		ce := calendarInvite(*m, invite)
		c.event, m.Event = &ce, &ce
		m.Kind, m.Text = model.KindEvent, ce.Title
	case msg.GetEventMessage() != nil:
		ev := msg.GetEventMessage()
		ci = ev.GetContextInfo()
		m.Kind = model.KindEvent
		m.Text = validUTF8(ev.GetName())
		ce := &model.CalendarEvent{
			ID:      m.ID,
			ChatID:  m.ChatID,
			HostJID: m.SenderID,
			FromMe:  m.FromMe, CreatedAt: m.At,
			ExtraGuestsAllowed: ev.GetExtraGuestsAllowed(), HasReminder: ev.GetHasReminder(), ReminderOffsetSec: ev.GetReminderOffsetSec(),
			Going:       1,
			HostName:    m.SenderName,
			Title:       validUTF8(ev.GetName()),
			Description: validUTF8(ev.GetDescription()),
			JoinLink:    validUTF8(ev.GetJoinLink()),
			IsCall:      ev.GetIsScheduleCall(),
			Canceled:    ev.GetIsCanceled(),
		}
		if loc := ev.GetLocation(); loc != nil {
			l := loc.GetName()
			if l == "" {
				l = loc.GetAddress()
			}
			ce.Location = validUTF8(l)
		}
		if ev.GetStartTime() > 0 {
			ce.StartAt = time.Unix(ev.GetStartTime(), 0)
		}
		if ev.GetEndTime() > 0 {
			ce.EndAt = time.Unix(ev.GetEndTime(), 0)
		}
		if m.FromMe {
			if ce.HostName == "" {
				ce.HostName = "You"
			}
			ce.Going = 1
			ce.SelfRSVP = model.EventRSVPGoing
		}
		c.event = ce
		m.Event = ce
	default:
		if cc, ok := businessCard(msg); ok {
			fillCard(c, cc, canon)
			return
		}
		ci = anyContextInfo(msg)
		var ok bool
		if markup, ok = moreMarkup(msg); !ok {
			if !specialText(c, msg) && !moreText(c, msg) {
				m.Kind = model.KindUnsupported
				return
			}
		}
	}
	if markup != "" {
		m.Text, m.Entities = textfmt.ParseWithAll(markup, ci.GetMentionedJID(), ci.GetNonJIDMentions()&mentionEveryoneFlag != 0)
		canonMentions(m.Entities, canon)
	}
	applyContext(m, ci, canon)
}

// canonMentions rewrites the JIDs of mention entities to their stored form.
func canonMentions(ents []model.Entity, canon func(types.JID) types.JID) {
	for i, e := range ents {
		if e.Type == textfmt.Mention && e.Data != "" {
			ents[i].Data = canonJIDString(canon, e.Data)
		}
	}
}

// applyContext sets the reply and forward fields of m from ci.
func applyContext(m *model.Message, ci *waE2E.ContextInfo, canon func(types.JID) types.JID) {
	m.ReplyToID = ci.GetStanzaID()
	m.ReplyToSender = canonJIDString(canon, ci.GetParticipant())
	m.Forwarded = ci.GetIsForwarded()
	if m.Forwarded {
		m.ForwardingScore = max(int(ci.GetForwardingScore()), 1)
	}
}

func imageMedia(img *waE2E.ImageMessage) *store.Media {
	md := mediaOf(mtypes.MediaTypeImage, img)
	md.Width, md.Height, md.Thumbnail = int(img.GetWidth()), int(img.GetHeight()), img.GetJPEGThumbnail()
	return md
}

func videoMedia(vid *waE2E.VideoMessage) *store.Media {
	md := mediaOf(mtypes.MediaTypeVideo, vid)
	md.Width, md.Height, md.Thumbnail = int(vid.GetWidth()), int(vid.GetHeight()), vid.GetJPEGThumbnail()
	md.GifPlayback, md.Seconds = vid.GetGifPlayback(), int(vid.GetSeconds())
	return md
}

// documentMedia is the media row of doc; name is its valid UTF-8 file name.
func documentMedia(doc *waE2E.DocumentMessage, name string) *store.Media {
	md := mediaOf(mtypes.MediaTypeDocument, doc)
	md.Thumbnail = doc.GetJPEGThumbnail()
	md.FileName = name
	return md
}

func canonJIDString(canon func(types.JID) types.JID, s string) string {
	if s == "" {
		return ""
	}
	j, err := types.ParseJID(s)
	if err != nil || j.IsEmpty() {
		return s
	}
	return canon(j).String()
}

// linkPreviewOf extracts the link preview card of a text message, if any.
func linkPreviewOf(etm *waE2E.ExtendedTextMessage) *store.LinkPreview {
	if etm.GetTitle() == "" && len(etm.GetJPEGThumbnail()) == 0 && etm.GetThumbnailDirectPath() == "" {
		return nil
	}
	return &store.LinkPreview{
		URL: validUTF8(etm.GetMatchedText()), Title: validUTF8(etm.GetTitle()), Description: validUTF8(etm.GetDescription()),
		Thumbnail: etm.GetJPEGThumbnail(), DirectPath: etm.GetThumbnailDirectPath(),
		MediaKey: etm.GetMediaKey(), FileSHA256: etm.GetThumbnailSHA256(), FileEncSHA256: etm.GetThumbnailEncSHA256(),
	}
}

// textBuilder assembles plain text for structured messages, recording URL
// entities. User-provided pieces are made valid UTF-8 and never parsed as
// markup.
type textBuilder struct {
	b    strings.Builder
	ents []model.Entity
}

func (t *textBuilder) line(s string) {
	if t.b.Len() > 0 {
		t.b.WriteByte('\n')
	}
	t.b.WriteString(validUTF8(s))
}

func (t *textBuilder) url(u string) {
	t.line("")
	t.ents = append(t.ents, model.Entity{Type: textfmt.URL, Offset: t.b.Len(), Length: len(u), Data: u})
	t.b.WriteString(u)
}

var vcardTelRE = regexp.MustCompile(`(?m)^TEL[^:]*:(.+)$`)

func mapsURL(lat, lng float64) string {
	return fmt.Sprintf("https://www.google.com/maps?q=%f,%f", lat, lng)
}

func contactLines(t *textBuilder, c *waE2E.ContactMessage) {
	t.line(c.GetDisplayName())
	if m := vcardTelRE.FindStringSubmatch(c.GetVcard()); m != nil {
		t.line(strings.TrimSpace(m[1]))
	}
}

// specialText renders locations, contacts and group invites as plain text
// (+ URL entities). It reports false for unknown content.
func specialText(c *converted, msg *waE2E.Message) bool {
	var t textBuilder
	m := &c.msg
	switch {
	case msg.GetLocationMessage() != nil:
		loc := msg.GetLocationMessage()
		label := loc.GetName()
		if label == "" {
			label = loc.GetAddress()
		}
		if label == "" {
			label = "Location"
		}
		t.line("📍 " + label)
		if a := loc.GetAddress(); a != "" && a != label {
			t.line(a)
		}
		t.url(mapsURL(loc.GetDegreesLatitude(), loc.GetDegreesLongitude()))
		m.Kind = model.KindLocation
	case msg.GetLiveLocationMessage() != nil:
		live := msg.GetLiveLocationMessage()
		t.line("📍 Live location")
		if live.GetCaption() != "" {
			t.line(live.GetCaption())
		}
		t.url(mapsURL(live.GetDegreesLatitude(), live.GetDegreesLongitude()))
		m.Kind = model.KindLocation
	case msg.GetContactMessage() != nil:
		contactLines(&t, msg.GetContactMessage())
		m.Kind = model.KindContact
	case msg.GetContactsArrayMessage() != nil:
		arr := msg.GetContactsArrayMessage()
		for _, ct := range arr.GetContacts() {
			contactLines(&t, ct)
		}
		if t.b.Len() == 0 {
			t.line(arr.GetDisplayName())
		}
		m.Kind = model.KindContact
	case msg.GetGroupInviteMessage() != nil:
		inv := msg.GetGroupInviteMessage()
		t.line("👥 Group invite: " + inv.GetGroupName())
		if inv.GetInviteCode() != "" {
			t.url("https://chat.whatsapp.com/" + inv.GetInviteCode())
		}
		if inv.GetCaption() != "" {
			t.line(inv.GetCaption())
		}
	default:
		return false
	}
	m.Text, m.Entities = t.b.String(), t.ents
	return true
}

// statusFromWeb maps a history-sync message status to the stored status.
func statusFromWeb(st waWeb.WebMessageInfo_Status) model.MessageStatus {
	switch st {
	case waWeb.WebMessageInfo_ERROR:
		return model.StatusFailed
	case waWeb.WebMessageInfo_PENDING:
		return model.StatusPending
	case waWeb.WebMessageInfo_DELIVERY_ACK:
		return model.StatusDelivered
	case waWeb.WebMessageInfo_READ:
		return model.StatusRead
	case waWeb.WebMessageInfo_PLAYED:
		return model.StatusPlayed
	default:
		return model.StatusSent
	}
}

// receiptStatus maps a receipt for our own messages to a delivery status;
// ok is false for receipt types that do not change it.
func receiptStatus(t types.ReceiptType) (model.MessageStatus, bool) {
	switch t {
	case types.ReceiptTypeDelivered:
		return model.StatusDelivered, true
	case types.ReceiptTypeRead:
		return model.StatusRead, true
	case types.ReceiptTypePlayed:
		return model.StatusPlayed, true
	case types.ReceiptTypeServerError:
		return model.StatusFailed, true
	}
	return 0, false
}

// receiptStatusIn caps a receipt's status by chat kind for the built-in
// fallback path (handleReceipt): outside direct chats a single read/played
// receipt proves only delivery. Since M3 the receipts hook
// (actions_receipts.go) owns delivered/read/played receipts of direct chats
// and groups, so this path only sees server errors (StatusFailed, passed
// through), broadcast-list receipts and group receipts without a sender.
func receiptStatusIn(kind model.ChatKind, st model.MessageStatus) model.MessageStatus {
	if kind != model.ChatDirect && (st == model.StatusRead || st == model.StatusPlayed) {
		return model.StatusDelivered
	}
	return st
}

// chatKindFor derives a chat's kind from its JID (community parents are
// refined from group metadata).
func chatKindFor(j types.JID) model.ChatKind {
	switch j.Server {
	case types.GroupServer:
		return model.ChatGroup
	case types.NewsletterServer:
		return model.ChatNewsletter
	case types.BroadcastServer:
		return model.ChatBroadcast
	}
	return model.ChatDirect
}

const previewRunes = 120

// previewText is the one-line summary of a message for notifications.
// Group mention tokens lose their "@g.us" suffix (see previewGroupMentions);
// resolving a name would need context this pure helper does not have, so they
// fall back to "@<digits>". User mentions "@<digits>" are left unchanged.
func previewText(m model.Message) string {
	if m.Deleted || m.Kind == model.KindDeleted {
		return "This message was deleted"
	}
	first := strings.TrimSpace(m.Text)
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = strings.TrimSpace(first[:i])
	}
	first = previewGroupMentions(first)
	or := func(s, def string) string {
		if s == "" {
			return def
		}
		return s
	}
	var out string
	switch m.Kind {
	case model.KindImage:
		out = "📷 " + or(first, "Photo")
	case model.KindVideo:
		out = "🎥 " + or(first, "Video")
	case model.KindAudio:
		out = "🎤 Audio"
	case model.KindDocument:
		out = "📄 " + or(m.FileName, "Document")
	case model.KindSticker:
		out = "Sticker"
	case model.KindEvent:
		out = "📅 " + or(first, "Event")
	case model.KindPoll:
		out = "📊 " + first
	case model.KindContact:
		out = "👤 " + first
	default:
		out = or(first, "Message")
	}
	if utf8.RuneCountInString(out) > previewRunes {
		out = string([]rune(out)[:previewRunes]) + "…"
	}
	return out
}

const groupMentionSuffix = "@g.us"

// groupMentionEnd returns the end offset of a standalone "@<digits>@g.us"
// token in text starting at at (which must point at '@'), or 0 when none
// starts there. The start and end boundaries match textfmt's mention rule:
// the "@" does not follow a letter or digit, and the token is not followed
// by a letter, digit or underscore.
func groupMentionEnd(text string, at int) int {
	if at < 0 || at >= len(text) || text[at] != '@' {
		return 0
	}
	if at > 0 {
		if prev, _ := utf8.DecodeLastRuneInString(text[:at]); unicode.IsLetter(prev) || unicode.IsDigit(prev) {
			return 0
		}
	}
	j := at + 1
	for j < len(text) && text[j] >= '0' && text[j] <= '9' {
		j++
	}
	if j == at+1 || !strings.HasPrefix(text[j:], groupMentionSuffix) {
		return 0
	}
	end := j + len(groupMentionSuffix)
	if end < len(text) {
		if next, _ := utf8.DecodeRuneInString(text[end:]); unicode.IsLetter(next) || unicode.IsDigit(next) || next == '_' {
			return 0
		}
	}
	return end
}

// previewGroupMentions rewrites group mention tokens "@<digits>@g.us" to
// "@<digits>" for notification previews, leaving the rest of the text and
// user mentions unchanged. It looks at the plain text only (stored entities
// are optional and may be legacy), is pure, and never resolves names.
func previewGroupMentions(text string) string {
	if !strings.Contains(text, groupMentionSuffix) {
		return text
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(text); {
		rel := strings.IndexByte(text[i:], '@')
		if rel < 0 {
			break
		}
		at := i + rel
		end := groupMentionEnd(text, at)
		if end == 0 {
			i = at + 1
			continue
		}
		suffix := end - len(groupMentionSuffix)
		b.WriteString(text[last:suffix])
		last = end
		i = end
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// mentionJIDs returns the phone-number JIDs ("<digits>@s.whatsapp.net") of
// the "@<digits>" tokens in markup, using textfmt's mention rule: the "@"
// does not follow a letter or digit and the digits do not run on into a
// word. Duplicates are dropped; order is kept. Group mention tokens
// ("@<digits>@g.us") are skipped: they name a group, not a phone user, and
// must never produce "<digits>@s.whatsapp.net".
func mentionJIDs(markup string) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; i < len(markup); i++ {
		if markup[i] != '@' {
			continue
		}
		if i > 0 {
			if prev, _ := utf8.DecodeLastRuneInString(markup[:i]); unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				continue
			}
		}
		j := i + 1
		for j < len(markup) && markup[j] >= '0' && markup[j] <= '9' {
			j++
		}
		if j == i+1 {
			continue
		}
		// Skip the full group token, including malformed trailing text:
		// nothing after the digits of a "@<digits>@g.us" token is a
		// phone-number mention.
		if strings.HasPrefix(markup[j:], groupMentionSuffix) {
			i = j + len(groupMentionSuffix) - 1
			continue
		}
		if j < len(markup) {
			if next, _ := utf8.DecodeRuneInString(markup[j:]); unicode.IsLetter(next) || unicode.IsDigit(next) {
				continue
			}
		}
		if jid := markup[i+1:j] + "@" + types.DefaultUserServer; !seen[jid] {
			seen[jid] = true
			out = append(out, jid)
		}
		i = j - 1
	}
	return out
}
