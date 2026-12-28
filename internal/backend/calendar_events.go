package backend

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	"google.golang.org/protobuf/proto"
)

var (
	_ model.EventsService  = (*Backend)(nil)
	_ model.EventSender    = (*Backend)(nil)
	_ model.EventResponder = (*Backend)(nil)
	_ model.EventEditor    = (*Backend)(nil)
)

// ListEvents returns all WhatsApp calendar events captured in the local store,
// enriched with chat names.
func (b *Backend) ListEvents(ctx context.Context) ([]model.CalendarEvent, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	st := b.st()
	if st == nil {
		return nil, ErrNotReady
	}
	evs, err := st.ListEvents()
	if err != nil {
		return nil, err
	}
	chatNames := map[string]string{}
	for i := range evs {
		if name, ok := chatNames[evs[i].ChatID]; ok {
			evs[i].ChatName = name
			continue
		}
		if ch, err := st.Chat(evs[i].ChatID); err == nil {
			evs[i].ChatName = ch.Name
			chatNames[evs[i].ChatID] = ch.Name
		}
	}
	return evs, nil
}

// SendEvent creates a WhatsApp EventMessage with a 32-byte MessageSecret
// (required by WhatsApp Web/Android/iOS to render the event and accept
// encrypted RSVPs/edits), and sends it through sendAndStore so it gets
// disappearing-message context, permission checks, status ACKs, and proper
// local persistence.
func (b *Backend) SendEvent(ctx context.Context, chatID string, ev model.NewEvent) (model.CalendarEvent, error) {
	ev.Title = strings.TrimSpace(ev.Title)
	ev.Description = strings.TrimSpace(ev.Description)
	ev.Location = strings.TrimSpace(ev.Location)
	if err := ev.Validate(); err != nil {
		return model.CalendarEvent{}, err
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.CalendarEvent{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.CalendarEvent{}, err
	}
	to, err := types.ParseJID(chatID)
	if err != nil {
		return model.CalendarEvent{}, fmt.Errorf("%w: invalid chat JID", model.ErrInvalid)
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return model.CalendarEvent{}, fmt.Errorf("generate event message secret: %w", err)
	}

	em := &waE2E.EventMessage{
		Name:               proto.String(ev.Title),
		StartTime:          proto.Int64(ev.StartAt.Unix()),
		IsCanceled:         proto.Bool(false),
		IsScheduleCall:     proto.Bool(ev.IsCall),
		ExtraGuestsAllowed: proto.Bool(ev.ExtraGuestsAllowed),
		HasReminder:        proto.Bool(ev.HasReminder),
	}
	if ev.Description != "" {
		em.Description = proto.String(ev.Description)
	}
	if ev.Location != "" {
		em.Location = &waE2E.LocationMessage{Name: proto.String(ev.Location)}
	}
	if !ev.EndAt.IsZero() {
		em.EndTime = proto.Int64(ev.EndAt.Unix())
	}
	if ev.HasReminder && ev.ReminderOffsetSec > 0 {
		em.ReminderOffsetSec = proto.Int64(ev.ReminderOffsetSec)
	}

	msg := &waE2E.Message{
		EventMessage: em,
		MessageContextInfo: &waE2E.MessageContextInfo{
			MessageSecret: secret,
		},
	}

	sent, err := b.sendAndStore(ctx, client, to, msg, sentFile{})
	if err != nil {
		return model.CalendarEvent{}, markOffline(err)
	}

	var ce model.CalendarEvent
	if sent.Event != nil {
		ce = *sent.Event
	} else {
		ce = model.CalendarEvent{
			ID:          sent.ID,
			ChatID:      chatID,
			HostJID:     b.ownJID(),
			HostName:    "You",
			Title:       ev.Title,
			Description: ev.Description,
			Location:    ev.Location,
			IsCall:      ev.IsCall,
			StartAt:     ev.StartAt,
			EndAt:       ev.EndAt,
			Going:       1,
			SelfRSVP:    model.EventRSVPGoing,
		}
	}
	if st := b.st(); st != nil {
		if ch, cerr := st.Chat(chatID); cerr == nil {
			ce.ChatName = ch.Name
		}
	}
	return ce, nil
}

// RespondToEvent updates the user's RSVP for eventID in chatID, persists it
// locally, publishes EventMessageUpdate, and sends an encrypted
// EncEventResponseMessage to the chat when the original message secret is
// available.
func (b *Backend) RespondToEvent(ctx context.Context, chatID, eventID string, rsvp model.EventRSVP) (model.CalendarEvent, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.CalendarEvent{}, opErr
	}
	defer done()
	st := b.st()
	if st == nil {
		return model.CalendarEvent{}, ErrNotReady
	}
	selfJID := ""
	if c, cerr := b.loggedIn(); cerr == nil && c != nil && c.DeviceStore() != nil {
		selfJID = c.DeviceStore().GetJID().ToNonAD().String()
	}
	ce, err := st.ApplyEventSenderRSVP(chatID, eventID, selfJID, rsvp, selfJID)
	if errors.Is(err, store.ErrNotFound) {
		// fallback for stores missing RSVP table row / old behavior
		ce, err = st.SetEventRSVP(chatID, eventID, rsvp)
	}
	if errors.Is(err, store.ErrNotFound) {
		return model.CalendarEvent{}, fmt.Errorf("backend: event %s in %s: %w", eventID, chatID, model.ErrNotFound)
	}
	if err != nil {
		return model.CalendarEvent{}, err
	}
	if ch, cerr := st.Chat(chatID); cerr == nil {
		ce.ChatName = ch.Name
	}
	if msg, merr := st.Message(chatID, eventID); merr == nil {
		cp := ce
		msg.Event = &cp
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}, Message: &msg})
	} else {
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}})
	}

	if client, cerr := b.loggedIn(); cerr != nil {
		return ce, markOffline(cerr)
	} else if serr := b.sendEncryptedEventRSVP(ctx, client, chatID, ce, rsvp); serr != nil {
		b.log.Warnf("send event RSVP %s in %s: %v", eventID, chatID, serr)
		return ce, markOffline(serr)
	}
	return ce, nil
}

func (b *Backend) sendEncryptedEventRSVP(ctx context.Context, client waClient, chatID string, ev model.CalendarEvent, rsvp model.EventRSVP) error {
	chatJID, err := types.ParseJID(chatID)
	if err != nil {
		return err
	}
	ownID := client.DeviceStore().GetJID().ToNonAD()
	if ownID.IsEmpty() {
		return ErrNotReady
	}
	origSender, err := types.ParseJID(ev.HostJID)
	if err != nil || origSender.IsEmpty() {
		origSender = ownID
	}
	origSender = origSender.ToNonAD()
	baseEncKey, storedOrigSender, err := client.DeviceStore().MsgSecrets.GetMessageSecret(ctx, chatJID, origSender, ev.ID)
	if err != nil {
		return err
	}
	if baseEncKey == nil {
		return whatsmeow.ErrOriginalMessageSecretNotFound
	}
	if !storedOrigSender.IsEmpty() {
		origSender = storedOrigSender.ToNonAD()
	}

	var respType waE2E.EventResponseMessage_EventResponseType
	switch rsvp {
	case model.EventRSVPGoing:
		respType = waE2E.EventResponseMessage_GOING
	case model.EventRSVPDeclined:
		respType = waE2E.EventResponseMessage_NOT_GOING
	case model.EventRSVPMaybe:
		respType = waE2E.EventResponseMessage_MAYBE
	default:
		respType = waE2E.EventResponseMessage_UNKNOWN
	}

	plaintext, err := proto.Marshal(&waE2E.EventResponseMessage{
		Response:        respType.Enum(),
		TimestampMS:     proto.Int64(time.Now().UnixMilli()),
		ExtraGuestCount: proto.Int32(0),
	})
	if err != nil {
		return err
	}

	origSenderStr := origSender.String()
	ownStr := ownID.String()
	useCaseSecret := make([]byte, 0, len(ev.ID)+len(origSenderStr)+len(ownStr)+len(whatsmeow.EncSecretEventResponse))
	useCaseSecret = append(useCaseSecret, ev.ID...)
	useCaseSecret = append(useCaseSecret, origSenderStr...)
	useCaseSecret = append(useCaseSecret, ownStr...)
	useCaseSecret = append(useCaseSecret, whatsmeow.EncSecretEventResponse...)
	secretKey := hkdfutil.SHA256(baseEncKey, nil, useCaseSecret, 32)
	additionalData := fmt.Appendf(nil, "%s\x00%s", ev.ID, ownStr)

	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return err
	}
	ciphertext, err := gcmutil.Encrypt(secretKey, iv, plaintext, additionalData)
	if err != nil {
		return err
	}

	key := &waCommon.MessageKey{
		RemoteJID: proto.String(chatID),
		FromMe:    proto.Bool(origSender.User == ownID.User),
		ID:        proto.String(ev.ID),
	}
	if chatJID.Server == types.GroupServer {
		key.Participant = proto.String(origSenderStr)
	}

	_, err = b.sendMessage(ctx, chatJID, &waE2E.Message{
		EncEventResponseMessage: &waE2E.EncEventResponseMessage{
			EventCreationMessageKey: key,
			EncPayload:              ciphertext,
			EncIV:                   iv,
		},
	}, whatsmeow.SendRequestExtra{})
	return err
}

// EditEvent updates an existing event locally, publishes EventMessageUpdate,
// and sends an encrypted SecretEncryptedMessage (EVENT_EDIT) so other
// WhatsApp clients update the event card in place.
func (b *Backend) EditEvent(ctx context.Context, chatID, eventID string, ev model.NewEvent) (model.CalendarEvent, error) {
	ev.Title = strings.TrimSpace(ev.Title)
	ev.Description = strings.TrimSpace(ev.Description)
	ev.Location = strings.TrimSpace(ev.Location)
	if err := ev.Validate(); err != nil {
		return model.CalendarEvent{}, err
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.CalendarEvent{}, opErr
	}
	defer done()
	st := b.st()
	if st == nil {
		return model.CalendarEvent{}, ErrNotReady
	}
	existing, err := st.Event(chatID, eventID)
	if errors.Is(err, store.ErrNotFound) {
		return model.CalendarEvent{}, fmt.Errorf("backend: event %s in %s: %w", eventID, chatID, model.ErrNotFound)
	}
	if err != nil {
		return model.CalendarEvent{}, err
	}

	client, cerr := b.loggedIn()
	if cerr != nil {
		return model.CalendarEvent{}, markOffline(cerr)
	}
	origMsg, origErr := st.Message(chatID, eventID)
	if origErr == nil && !origMsg.FromMe {
		ownID := client.DeviceStore().GetJID().ToNonAD()
		hostJID, jerr := types.ParseJID(existing.HostJID)
		if jerr != nil || hostJID.IsEmpty() || hostJID.ToNonAD() != ownID {
			return model.CalendarEvent{}, fmt.Errorf("%w: only the event host can edit this event", model.ErrNotAllowed)
		}
	}

	existing.Title = ev.Title
	existing.Description = ev.Description
	existing.Location = ev.Location
	existing.IsCall = ev.IsCall
	existing.StartAt = ev.StartAt
	existing.EndAt = ev.EndAt
	if err := st.SaveEvent(existing); err != nil {
		return model.CalendarEvent{}, err
	}
	if ch, cerr := st.Chat(chatID); cerr == nil {
		existing.ChatName = ch.Name
	}

	if origErr == nil {
		origMsg.Text = ev.Title
		cp := existing
		origMsg.Event = &cp
		_ = st.SaveMessage(origMsg)
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}, Message: &origMsg})
	} else {
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}})
	}
	b.publishChatUpdate(chatID)

	if serr := b.sendEncryptedEventEdit(ctx, client, chatID, existing, ev); serr != nil {
		b.log.Warnf("send event edit %s in %s: %v", eventID, chatID, serr)
		return existing, markOffline(serr)
	}
	return existing, nil
}

func (b *Backend) sendEncryptedEventEdit(ctx context.Context, client waClient, chatID string, existing model.CalendarEvent, ev model.NewEvent) error {
	chatJID, err := types.ParseJID(chatID)
	if err != nil {
		return err
	}
	ownID := client.DeviceStore().GetJID().ToNonAD()
	if ownID.IsEmpty() {
		return ErrNotReady
	}
	origSender, err := types.ParseJID(existing.HostJID)
	if err != nil || origSender.IsEmpty() {
		origSender = ownID
	}
	origSender = origSender.ToNonAD()
	baseEncKey, storedOrigSender, err := client.DeviceStore().MsgSecrets.GetMessageSecret(ctx, chatJID, origSender, existing.ID)
	if err != nil {
		return err
	}
	if baseEncKey == nil {
		return whatsmeow.ErrOriginalMessageSecretNotFound
	}
	if !storedOrigSender.IsEmpty() {
		origSender = storedOrigSender.ToNonAD()
	}

	em := &waE2E.EventMessage{
		Name:               proto.String(ev.Title),
		StartTime:          proto.Int64(ev.StartAt.Unix()),
		IsCanceled:         proto.Bool(existing.Canceled),
		IsScheduleCall:     proto.Bool(ev.IsCall),
		ExtraGuestsAllowed: proto.Bool(ev.ExtraGuestsAllowed),
		HasReminder:        proto.Bool(ev.HasReminder),
	}
	if ev.Description != "" {
		em.Description = proto.String(ev.Description)
	}
	if ev.Location != "" {
		em.Location = &waE2E.LocationMessage{Name: proto.String(ev.Location)}
	}
	if !ev.EndAt.IsZero() {
		em.EndTime = proto.Int64(ev.EndAt.Unix())
	}
	if ev.HasReminder && ev.ReminderOffsetSec > 0 {
		em.ReminderOffsetSec = proto.Int64(ev.ReminderOffsetSec)
	}

	plaintext, err := proto.Marshal(&waE2E.Message{EventMessage: em})
	if err != nil {
		return err
	}

	origSenderStr := origSender.String()
	ownStr := ownID.String()
	useCaseSecret := make([]byte, 0, len(existing.ID)+len(origSenderStr)+len(ownStr)+len(whatsmeow.EncSecretEventEdit))
	useCaseSecret = append(useCaseSecret, existing.ID...)
	useCaseSecret = append(useCaseSecret, origSenderStr...)
	useCaseSecret = append(useCaseSecret, ownStr...)
	useCaseSecret = append(useCaseSecret, whatsmeow.EncSecretEventEdit...)
	secretKey := hkdfutil.SHA256(baseEncKey, nil, useCaseSecret, 32)
	// Per whatsmeow msgsecret.go: EncSecretEventEdit uses nil additionalData.

	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return err
	}
	ciphertext, err := gcmutil.Encrypt(secretKey, iv, plaintext, nil)
	if err != nil {
		return err
	}

	key := &waCommon.MessageKey{
		RemoteJID: proto.String(chatID),
		FromMe:    proto.Bool(origSender.User == ownID.User),
		ID:        proto.String(existing.ID),
	}
	if chatJID.Server == types.GroupServer {
		key.Participant = proto.String(origSenderStr)
	}

	_, err = b.sendMessage(ctx, chatJID, &waE2E.Message{
		SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
			TargetMessageKey: key,
			EncPayload:       ciphertext,
			EncIV:            iv,
			SecretEncType:    waE2E.SecretEncryptedMessage_EVENT_EDIT.Enum(),
		},
	}, whatsmeow.SendRequestExtra{})
	return err
}

func (b *Backend) applyEventEdit(v *events.Message, enc *waE2E.SecretEncryptedMessage) {
	wc := b.client()
	if wc == nil || enc.GetTargetMessageKey().GetID() == "" {
		return
	}
	content, err := wc.DecryptSecretEncryptedMessage(b.ctx, v)
	if err != nil {
		b.log.Warnf("decrypt event edit %s: %v", v.Info.ID, err)
		return
	}
	em := content.GetEventMessage()
	if em == nil {
		return
	}
	chatID := v.Info.Chat.String()
	eventID := enc.GetTargetMessageKey().GetID()
	st := b.st()
	if st == nil {
		return
	}
	existing, err := st.Event(chatID, eventID)
	if errors.Is(err, store.ErrNotFound) {
		// create a minimal record so the edit is not lost
		existing = model.CalendarEvent{ID: eventID, ChatID: chatID}
	} else if err != nil {
		b.log.Warnf("load event for edit %s/%s: %v", chatID, eventID, err)
		return
	}
	existing.Title = strings.TrimSpace(em.GetName())
	existing.Description = strings.TrimSpace(em.GetDescription())
	if loc := em.GetLocation(); loc != nil {
		existing.Location = strings.TrimSpace(loc.GetName())
	}
	existing.StartAt = time.Unix(em.GetStartTime(), 0)
	if end := em.GetEndTime(); end > 0 {
		existing.EndAt = time.Unix(end, 0)
	} else {
		existing.EndAt = time.Time{}
	}
	existing.IsCall = em.GetIsScheduleCall()
	existing.Canceled = em.GetIsCanceled()
	if err := st.SaveEvent(existing); err != nil {
		b.log.Warnf("save edited event %s/%s: %v", chatID, eventID, err)
		return
	}
	if msg, merr := st.Message(chatID, eventID); merr == nil {
		msg.Text = existing.Title
		cp := existing
		msg.Event = &cp
		_ = st.SaveMessage(msg)
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}, Message: &msg})
	} else {
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}})
	}
	b.publishChatUpdate(chatID)
}

func (b *Backend) applyEventResponse(v *events.Message, resp *waE2E.EncEventResponseMessage) {
	key := resp.GetEventCreationMessageKey()
	if key == nil || key.GetID() == "" {
		return
	}
	wc := b.client()
	if wc == nil {
		return
	}
	chatID := v.Info.Chat.String()
	eventID := key.GetID()
	ownID := wc.DeviceStore().GetJID().ToNonAD()
	if ownID.IsEmpty() {
		return
	}
	// Determine original sender from key.
	var origSender types.JID
	if key.GetFromMe() {
		origSender = ownID
	} else if v.Info.Chat.Server == types.GroupServer || v.Info.Chat.Server == types.BroadcastServer {
		p, err := types.ParseJID(key.GetParticipant())
		if err != nil {
			return
		}
		origSender = p
	} else {
		p, err := types.ParseJID(key.GetRemoteJID())
		if err != nil {
			return
		}
		origSender = p
	}
	origSender = origSender.ToNonAD()
	baseEncKey, storedOrigSender, err := wc.DeviceStore().MsgSecrets.GetMessageSecret(b.ctx, v.Info.Chat, origSender, eventID)
	if err != nil || baseEncKey == nil {
		b.log.Debugf("event response secret missing for %s/%s: %v", chatID, eventID, err)
		return
	}
	if !storedOrigSender.IsEmpty() {
		origSender = storedOrigSender.ToNonAD()
	}
	modSender := v.Info.Sender.ToNonAD()
	modSenderStr := modSender.String()
	origSenderStr := origSender.String()
	useCaseSecret := make([]byte, 0, len(eventID)+len(origSenderStr)+len(modSenderStr)+len(whatsmeow.EncSecretEventResponse))
	useCaseSecret = append(useCaseSecret, eventID...)
	useCaseSecret = append(useCaseSecret, origSenderStr...)
	useCaseSecret = append(useCaseSecret, modSenderStr...)
	useCaseSecret = append(useCaseSecret, whatsmeow.EncSecretEventResponse...)
	secretKey := hkdfutil.SHA256(baseEncKey, nil, useCaseSecret, 32)
	additionalData := fmt.Appendf(nil, "%s\x00%s", eventID, modSenderStr)
	plaintext, err := gcmutil.Decrypt(secretKey, resp.GetEncIV(), resp.GetEncPayload(), additionalData)
	if err != nil {
		b.log.Warnf("decrypt event response %s/%s: %v", chatID, eventID, err)
		return
	}
	var r waE2E.EventResponseMessage
	if err := proto.Unmarshal(plaintext, &r); err != nil {
		b.log.Warnf("decode event response %s/%s: %v", chatID, eventID, err)
		return
	}
	st := b.st()
	if st == nil {
		return
	}
	var rsvp model.EventRSVP
	switch r.GetResponse() {
	case waE2E.EventResponseMessage_GOING:
		rsvp = model.EventRSVPGoing
	case waE2E.EventResponseMessage_NOT_GOING:
		rsvp = model.EventRSVPDeclined
	case waE2E.EventResponseMessage_MAYBE:
		rsvp = model.EventRSVPMaybe
	default:
		rsvp = model.EventRSVPNone
	}
	ce, err := st.ApplyEventSenderRSVP(chatID, eventID, modSender.String(), rsvp, ownID.String())
	if err != nil {
		b.log.Warnf("apply event response %s/%s from %s: %v", chatID, eventID, modSender.String(), err)
		return
	}
	if msg, merr := st.Message(chatID, eventID); merr == nil {
		cp := ce
		msg.Event = &cp
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}, Message: &msg})
	} else {
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{eventID}})
	}
}
