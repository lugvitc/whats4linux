package backend

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var (
	_ model.EventsService  = (*Backend)(nil)
	_ model.EventSender    = (*Backend)(nil)
	_ model.EventResponder = (*Backend)(nil)
	_ model.EventEditor    = (*Backend)(nil)
	_ model.EventGuests    = (*Backend)(nil)
)

func (b *Backend) ListEvents(ctx context.Context) ([]model.CalendarEvent, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if b.st() == nil {
		return nil, ErrNotReady
	}
	return b.st().ListEvents(ctx)
}

// Reuse the same roster as mentions. Resolve participants in one batch
// rather than issuing a contact or group request for every row.
func (b *Backend) EventGuests(ctx context.Context, chat, id string) ([]model.EventGuest, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	st := b.st()
	if st == nil {
		return nil, ErrNotReady
	}
	ev, err := st.Event(chat, id)
	if err != nil {
		return nil, err
	}
	if ev.PrimaryOnly() {
		return nil, model.ErrNotAllowed
	}
	guests, err := st.EventGuests(ctx, chat, id)
	if err != nil {
		return nil, err
	}
	self := b.ownJID()
	host := ev.HostJID
	if ev.FromMe {
		host = self
	}
	var members []model.Member
	if strings.HasSuffix(chat, "@g.us") {
		members, err = b.GroupMembers(ctx, chat)
		if err != nil {
			members = b.CachedGroupMembers(ctx, chat)
		}
	} else {
		members = []model.Member{{JID: self}, {JID: chat, Name: ev.ChatName}}
	}
	names := make(map[string]string, len(members))
	for _, m := range members {
		names[m.JID] = m.Name
	}
	seen := make(map[string]bool, len(guests)+1)
	for i, g := range guests {
		guests[i].Name = names[g.JID]
		guests[i].Self = g.JID == self
		seen[g.JID] = true
	}
	if !seen[host] && host != "" {
		name := names[host]
		if name == "" {
			name = ev.HostName
		}
		guests = append(guests, model.EventGuest{JID: host, Name: name, Self: ev.FromMe, Response: model.EventRSVPGoing, At: ev.CreatedAt})
		seen[host] = true
	}
	for _, m := range members {
		if m.JID != "" && !seen[m.JID] {
			guests = append(guests, model.EventGuest{JID: m.JID, Name: m.Name, Self: m.JID == self})
			seen[m.JID] = true
		}
	}
	return guests, ctx.Err()
}

func eventMessage(ev model.NewEvent) *waE2E.EventMessage {
	m := &waE2E.EventMessage{
		Name: &ev.Title, StartTime: proto.Int64(ev.StartAt.Unix()), IsCanceled: &ev.Canceled,
		IsScheduleCall: &ev.IsCall, ExtraGuestsAllowed: &ev.ExtraGuestsAllowed, HasReminder: &ev.HasReminder,
	}
	if ev.Description != "" {
		m.Description = &ev.Description
	}
	if ev.Location != "" {
		m.Location = &waE2E.LocationMessage{Name: &ev.Location}
	}
	if ev.JoinLink != "" {
		m.JoinLink = &ev.JoinLink
	}
	if !ev.EndAt.IsZero() {
		m.EndTime = proto.Int64(ev.EndAt.Unix())
	}
	if ev.HasReminder {
		m.ReminderOffsetSec = &ev.ReminderOffsetSec
	}
	return m
}

func newEventMessage(ev model.NewEvent) *waE2E.Message {
	secret := make([]byte, 32)
	rand.Read(secret)
	return &waE2E.Message{EventMessage: eventMessage(ev), MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: secret}}
}

func (b *Backend) eventChat(chatID string) (types.JID, error) {
	chat, err := b.actionChat(chatID)
	if err != nil {
		return types.JID{}, err
	}
	if !isDirect(chat) && chat.Server != types.GroupServer {
		return types.JID{}, model.ErrNotAllowed
	}
	return chat, nil
}

func cleanEvent(ev model.NewEvent) model.NewEvent {
	ev.Title = strings.TrimSpace(ev.Title)
	ev.Description = strings.TrimSpace(ev.Description)
	ev.Location = strings.TrimSpace(ev.Location)
	ev.JoinLink = strings.TrimSpace(ev.JoinLink)
	return ev
}

func (b *Backend) SendEvent(ctx context.Context, chatID string, ev model.NewEvent) (model.CalendarEvent, error) {
	ev = cleanEvent(ev)
	if err := ev.Validate(); err != nil {
		return model.CalendarEvent{}, err
	}
	if ev.Canceled || !ev.StartAt.After(b.clock()) || ev.JoinLink != "" && ev.StartAt.After(b.clock().AddDate(1, 0, 0)) {
		return model.CalendarEvent{}, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.CalendarEvent{}, err
	}
	defer done()
	chat, err := b.eventChat(chatID)
	if err != nil {
		return model.CalendarEvent{}, err
	}
	client, err := b.loggedIn()
	if err != nil {
		return model.CalendarEvent{}, err
	}
	sent, err := b.sendAndStore(ctx, client, chat, newEventMessage(ev), sentFile{})
	if err != nil {
		// A failed delivery already has a retryable timeline row. Returning
		// its ID lets the form avoid creating a second message on retry.
		if sent.Event != nil && (sent.Status == model.StatusFailed || sent.Status == model.StatusUnconfirmed) {
			return *sent.Event, markOffline(err)
		}
		return model.CalendarEvent{}, markOffline(err)
	}
	if sent.Event != nil {
		out := *sent.Event
		out.CreatedAt = sent.At
		return out, nil
	}
	return b.st().Event(chat.String(), sent.ID)
}

// whatsmeow exposes its event codecs through DangerousInternals. Keep the
// pinned adapter here so outgoing events use the same wire format and device
// identity handling as the library's incoming event edits.
type eventCodec interface {
	sealEvent(context.Context, types.JID, types.JID, string, whatsmeow.MsgSecretType, []byte) ([]byte, []byte, error)
	openResponse(context.Context, *events.Message, *waE2E.EncEventResponseMessage) ([]byte, error)
}

func (c waAdapter) sealEvent(ctx context.Context, chat, author types.JID, id string, kind whatsmeow.MsgSecretType, data []byte) ([]byte, []byte, error) {
	own := c.Store.GetLID()
	if own.IsEmpty() {
		own = c.Store.GetJID()
	}
	return c.DangerousInternals().EncryptMsgSecret(ctx, own.ToNonAD(), chat, author, id, kind, data)
}
func (c waAdapter) openResponse(ctx context.Context, v *events.Message, r *waE2E.EncEventResponseMessage) ([]byte, error) {
	return c.DangerousInternals().DecryptMsgSecret(ctx, v, whatsmeow.EncSecretEventResponse, r, r.GetEventCreationMessageKey())
}

func (b *Backend) eventTarget(ctx context.Context, chatID, id string) (model.CalendarEvent, error) {
	if err := validMessageID(id); err != nil {
		return model.CalendarEvent{}, err
	}
	chat, err := b.eventChat(chatID)
	if err != nil {
		return model.CalendarEvent{}, err
	}
	client, err := b.loggedIn()
	if err != nil {
		return model.CalendarEvent{}, err
	}
	if err = b.writeRefused(ctx, client, chat); err != nil {
		return model.CalendarEvent{}, err
	}
	ev, err := b.st().Event(chat.String(), id)
	if errors.Is(err, store.ErrNotFound) {
		return ev, model.ErrNotFound
	}
	if err != nil {
		return ev, err
	}
	if ev.FromMe {
		m, err := b.st().Message(ev.ChatID, id)
		if err != nil {
			return ev, err
		}
		if m.Status < model.StatusSent || m.Status > model.StatusPlayed {
			return ev, model.ErrNotAllowed
		}
	}
	if ev.Canceled || ev.PrimaryOnly() || ev.Ended(b.clock()) {
		return ev, model.ErrNotAllowed
	}
	return ev, nil
}

// Publish only after WhatsApp acknowledges the change. A failed send must
// leave the stored event and response counts untouched.
func (b *Backend) sendEventChange(ctx context.Context, ev model.CalendarEvent, kind whatsmeow.MsgSecretType, payload proto.Message) (time.Time, error) {
	client, err := b.loggedIn()
	if err != nil {
		return time.Time{}, err
	}
	codec, ok := client.(eventCodec)
	if !ok || client.DeviceStore() == nil || client.DeviceStore().MsgSecrets == nil {
		return time.Time{}, ErrNotReady
	}
	chat, err := parseJID(ev.ChatID)
	if err != nil {
		return time.Time{}, err
	}
	author, err := parseJID(ev.HostJID)
	if err != nil {
		return time.Time{}, err
	}
	data, err := proto.Marshal(payload)
	if err != nil {
		return time.Time{}, err
	}
	enc, iv, err := codec.sealEvent(ctx, chat, author, ev.ID, kind, data)
	if err != nil {
		return time.Time{}, err
	}
	key := &waCommon.MessageKey{RemoteJID: &ev.ChatID, ID: &ev.ID, FromMe: &ev.FromMe}
	if chat.Server == types.GroupServer {
		key.Participant = proto.String(author.String())
	}
	var msg waE2E.Message
	if kind == whatsmeow.EncSecretEventEdit {
		msg.SecretEncryptedMessage = &waE2E.SecretEncryptedMessage{TargetMessageKey: key, EncPayload: enc, EncIV: iv, SecretEncType: waE2E.SecretEncryptedMessage_EVENT_EDIT.Enum()}
	} else {
		msg.EncEventResponseMessage = &waE2E.EncEventResponseMessage{EventCreationMessageKey: key, EncPayload: enc, EncIV: iv}
	}
	ack, err := b.sendMessage(ctx, chat, &msg, whatsmeow.SendRequestExtra{})
	if err != nil {
		return time.Time{}, markOffline(err)
	}
	if ack.Timestamp.IsZero() {
		return b.clock(), nil
	}
	return ack.Timestamp, nil
}

func (b *Backend) RespondToEvent(ctx context.Context, chat, id string, rsvp model.EventRSVP) (model.CalendarEvent, error) {
	var response waE2E.EventResponseMessage_EventResponseType
	switch rsvp {
	case model.EventRSVPGoing:
		response = waE2E.EventResponseMessage_GOING
	case model.EventRSVPMaybe:
		response = waE2E.EventResponseMessage_MAYBE
	case model.EventRSVPDeclined:
		response = waE2E.EventResponseMessage_NOT_GOING
	default:
		return model.CalendarEvent{}, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.CalendarEvent{}, err
	}
	defer done()
	ev, err := b.eventTarget(ctx, chat, id)
	if err != nil {
		return ev, err
	}
	if ev.FromMe {
		return ev, model.ErrNotAllowed
	}
	if ev.SelfRSVP == rsvp {
		return ev, nil
	}
	self := b.ownJID()
	if self == "" {
		return ev, ErrNotReady
	}
	at, err := b.sendEventChange(ctx, ev, whatsmeow.EncSecretEventResponse, &waE2E.EventResponseMessage{Response: response.Enum(), TimestampMS: proto.Int64(b.clock().UnixMilli()), ExtraGuestCount: proto.Int32(0)})
	if err != nil {
		return ev, err
	}
	ev, err = b.st().ApplyEventSenderRSVP(ev.ChatID, id, self, rsvp, self, at)
	if err == nil {
		b.publishCalendar(ev)
	}
	return ev, err
}

func (b *Backend) EditEvent(ctx context.Context, chat, id string, edit model.NewEvent) (model.CalendarEvent, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.CalendarEvent{}, err
	}
	defer done()
	ev, err := b.eventTarget(ctx, chat, id)
	if err != nil {
		return ev, err
	}
	if !ev.FromMe {
		return ev, model.ErrNotAllowed
	}
	edit = cleanEvent(edit)
	if edit.Canceled {
		edit = ev.Draft()
		edit.Canceled = true
	}
	if !edit.Canceled {
		now := b.clock()
		if !edit.StartAt.Equal(ev.StartAt) && !edit.StartAt.After(now) || edit.JoinLink != "" && edit.StartAt.After(now.AddDate(1, 0, 0)) {
			return ev, model.ErrInvalid
		}
		if err = edit.Validate(); err != nil {
			return ev, err
		}
	}
	em := eventMessage(edit)
	at, err := b.sendEventChange(ctx, ev, whatsmeow.EncSecretEventEdit, &waE2E.Message{EventMessage: em})
	if err != nil {
		return ev, err
	}
	return b.commitEventEdit(ev, em, at)
}

func (b *Backend) publishCalendar(ev model.CalendarEvent) {
	msg, err := b.st().Message(ev.ChatID, ev.ID)
	if err != nil || msg.Deleted {
		return
	}
	b.attachEventCover(&ev)
	msg.Event = &ev
	b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: ev.ChatID, MessageIDs: []string{ev.ID}, Message: &msg})
}

func (b *Backend) commitEventEdit(ev model.CalendarEvent, m *waE2E.EventMessage, at time.Time) (model.CalendarEvent, error) {
	// Some cancellations only carry the flag. Preserve the original details.
	if m.GetName() != "" && m.GetStartTime() > 0 {
		ev.Title = validUTF8(m.GetName())
		ev.Description = validUTF8(m.GetDescription())
		ev.Location = validUTF8(m.GetLocation().GetName())
		if ev.Location == "" {
			ev.Location = validUTF8(m.GetLocation().GetAddress())
		}
		ev.JoinLink = validUTF8(m.GetJoinLink())
		ev.IsCall, ev.ExtraGuestsAllowed = m.GetIsScheduleCall(), m.GetExtraGuestsAllowed()
		ev.HasReminder, ev.ReminderOffsetSec = m.GetHasReminder(), m.GetReminderOffsetSec()
		ev.StartAt = time.Unix(m.GetStartTime(), 0)
		ev.EndAt = time.Time{}
		if m.GetEndTime() > 0 {
			ev.EndAt = time.Unix(m.GetEndTime(), 0)
		}
	} else if !m.GetIsCanceled() {
		return ev, model.ErrInvalid
	}
	ev.Canceled = m.GetIsCanceled()
	if err := b.st().ApplyEventEdit(ev, at); err != nil {
		return ev, err
	}
	updated, err := b.st().Event(ev.ChatID, ev.ID)
	if err == nil {
		b.publishCalendar(updated)
		b.publishChatUpdate(updated.ChatID)
	}
	return updated, err
}

// An edit wrapped in a regular protocol message must update the calendar
// record as well as the message text. apply has already checked the author.
func (b *Backend) applyCalendarEdit(c converted) bool {
	m := c.msg
	if m.Event == nil {
		return false
	}
	if pm := c.content.GetProtocolMessage(); pm != nil {
		c.content = unwrapMessage(pm.GetEditedMessage())
	}
	if m.Event.Invite {
		c.event = m.Event
		return b.restoreCalendar(c)
	}
	original, err := b.st().Event(m.ChatID, c.target)
	if err != nil || original.PrimaryOnly() || original.Canceled {
		return false
	}
	_, err = b.commitEventEdit(original, c.content.GetEventMessage(), m.At)
	return err == nil
}

func (b *Backend) applyEventEdit(v *events.Message, enc *waE2E.SecretEncryptedMessage) {
	wc, st := b.client(), b.st()
	id := enc.GetTargetMessageKey().GetID()
	if wc == nil || st == nil || id == "" || len(enc.GetEncIV()) != 12 {
		return
	}
	chat := b.canon(v.Info.Chat).String()
	original, err := st.Message(chat, id)
	by := model.Message{FromMe: v.Info.IsFromMe, ChatID: chat, SenderID: b.canon(v.Info.Sender).String()}
	if err != nil || original.Deleted || original.Kind != model.KindEvent || !sameAuthor(original, by, b.canon) {
		return
	}
	ev, err := st.Event(chat, id)
	if err != nil || ev.Canceled || ev.PrimaryOnly() {
		return
	}
	content, err := wc.DecryptSecretEncryptedMessage(b.ctx, v)
	if err != nil || content.GetEventMessage() == nil {
		return
	}
	if _, err = b.commitEventEdit(ev, content.GetEventMessage(), v.Info.Timestamp); err != nil && !errors.Is(err, store.ErrNotFound) {
		b.log.Warnf("apply event edit: %v", err)
	}
}

func (b *Backend) applyEventResponse(v *events.Message, r *waE2E.EncEventResponseMessage) {
	wc := b.client()
	codec, ok := wc.(eventCodec)
	id := r.GetEventCreationMessageKey().GetID()
	if !ok || id == "" || len(r.GetEncIV()) != 12 || wc.DeviceStore() == nil || wc.DeviceStore().MsgSecrets == nil {
		return
	}
	data, err := codec.openResponse(b.ctx, v, r)
	if err != nil {
		return
	}
	var reply waE2E.EventResponseMessage
	if proto.Unmarshal(data, &reply) != nil {
		return
	}
	if guest, ok := b.eventResponse(v.Info.Sender, v.Info.IsFromMe, &reply, v.Info.Timestamp); ok {
		b.recordResponses(b.canon(v.Info.Chat).String(), id, []model.EventGuest{guest}, true)
	}
}

// Synced history includes the latest replies on the original event, even
// when the encrypted live response messages are absent.
func (b *Backend) importEventResponses(ev *model.CalendarEvent, rs []*waWeb.EventResponse) {
	var guests []model.EventGuest
	for _, r := range rs {
		key := r.GetEventResponseMessageKey()
		if key == nil {
			continue
		}
		who := key.GetParticipant()
		if who == "" && !strings.HasSuffix(ev.ChatID, "@g.us") {
			who = ev.ChatID
		}
		sender, _ := types.ParseJID(who)
		ms := r.GetTimestampMS()
		if ms <= 0 {
			ms = r.GetEventResponseMessage().GetTimestampMS()
		}
		if guest, ok := b.eventResponse(sender, key.GetFromMe(), r.GetEventResponseMessage(), time.UnixMilli(ms)); ok {
			guests = append(guests, guest)
		}
	}
	if len(guests) > 0 {
		b.recordResponses(ev.ChatID, ev.ID, guests, false)
	}
}

func (b *Backend) eventResponse(sender types.JID, fromMe bool, reply *waE2E.EventResponseMessage, at time.Time) (model.EventGuest, bool) {
	if reply == nil || reply.Response == nil {
		return model.EventGuest{}, false
	}
	var rsvp model.EventRSVP
	switch reply.GetResponse() {
	case waE2E.EventResponseMessage_GOING:
		rsvp = model.EventRSVPGoing
	case waE2E.EventResponseMessage_NOT_GOING:
		rsvp = model.EventRSVPDeclined
	case waE2E.EventResponseMessage_MAYBE:
		rsvp = model.EventRSVPMaybe
	default:
		return model.EventGuest{}, false
	}
	self := b.ownJID()
	who := b.canon(sender).String()
	if fromMe || b.self().has(sender) {
		who = self
	}
	return model.EventGuest{JID: who, Response: rsvp, At: at}, who != ""
}

func (b *Backend) recordResponses(chat, id string, guests []model.EventGuest, live bool) {
	st := b.st()
	if st == nil {
		return
	}
	ev, err := st.ApplyEventResponses(chat, id, b.ownJID(), guests)
	if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, model.ErrNotAllowed) {
		b.log.Warnf("apply event response: %v", err)
	}
	if err == nil && live {
		b.publishCalendar(ev)
	}
}
