package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	maxTextBytes   = 65536
	maxUploadBytes = 100 << 20
	// PinDuration is WhatsApp's default message pin duration.
	PinDuration = 7 * 24 * time.Hour
)

// FetchMessages returns up to limit messages of a chat strictly older than
// before (nil = newest), oldest first, with sender names and the aux data
// of the registered enrichers attached. When paging back past the local
// history it asks the phone for the missing part (on-demand history sync,
// bounded wait, up to 15 s) and reads again. A channel's newest page first
// fetches its recent posts from WhatsApp (openChannel, bounded).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) FetchMessages(ctx context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if before == nil {
		// A channel's posts are fetched from WhatsApp (channels_sync.go).
		b.openChannel(ctx, chatID)
	}
	msgs, err := b.st().Messages(chatID, limit, before)
	if err != nil {
		return nil, err
	}
	// The phone has no channel history to send on demand.
	if before != nil && before.ID != "" && len(msgs) < limit && connected(b.client()) && !isChannelChat(chatID) {
		anchor := before.ID
		if len(msgs) > 0 {
			anchor = msgs[0].ID
		}
		// Hidden rows (store.Hidden) are left out of the page but may be
		// older still: ask for what precedes the oldest stored row, or the
		// phone would only send those rows again.
		if id, err := b.st().OldestBefore(chatID, *before); err == nil {
			anchor = id
		}
		for round := 0; round < maxHiddenHistoryRounds; round++ {
			if err := b.requestHistory(ctx, chatID, anchor, limit-len(msgs)); err != nil {
				if errors.Is(err, ErrClosed) || ctx.Err() != nil {
					return nil, err
				}
				b.log.Warnf("on-demand history %s: %v", chatID, err)
				break
			}
			if msgs, err = b.st().Messages(chatID, limit, before); err != nil {
				return nil, err
			}
			// A batch made only of hidden rows leaves the page empty
			// although older visible messages may exist: go on from the
			// new oldest row while the phone keeps sending rows.
			if len(msgs) > 0 {
				break
			}
			next, err := b.st().OldestBefore(chatID, *before)
			if err != nil || next == anchor {
				break
			}
			anchor = next
		}
	}
	b.fillSenderNames(msgs)
	b.enrich(chatID, msgs)
	b.recoverInvites(chatID, msgs, before)
	return msgs, nil
}

// fillSenderNames sets SenderName of incoming messages (not stored).
func (b *Backend) fillSenderNames(msgs []model.Message) {
	names := map[string]string{}
	for i := range msgs {
		if !msgs[i].FromMe && msgs[i].SenderName == "" {
			msgs[i].SenderName = b.displayName(msgs[i].SenderID, names)
		}
	}
}

// maxHiddenHistoryRounds bounds the on-demand history requests of one
// FetchMessages when the phone answers with hidden-only batches.
const maxHiddenHistoryRounds = 3

// OutgoingKind selects what Send sends.
type OutgoingKind int

const (
	OutText OutgoingKind = iota
	OutImage
	OutVideo
	OutAudio
	OutDocument
	OutSticker
	OutPoll
)

// Outgoing is a message to send. Text is WhatsApp markup (body, caption or
// poll question). Media is read from Path.
type Outgoing struct {
	Kind            OutgoingKind
	Text            string
	Path            string   // media file to upload
	Mime            string   // "" = a default for Kind
	FileName        string   // documents; "" = base name of Path
	QuoteSelection  string   // exact excerpt for a partial reply
	QuotedID        string   // message being replied to ("" = none)
	Mentions        []string // mentioned JIDs ("@<number>" in Text)
	PollOptions     []string // OutPoll
	SelectableCount int      // OutPoll: 1 = single choice, 0 = any number
	HideVoterNames  bool
	EndTime         time.Time
}

// SendText sends WhatsApp markup as a text message ("@<number>" tokens
// become mentions). See Send.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendText(ctx context.Context, chatID, markup string) (model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	return b.Send(ctx, chatID, Outgoing{Kind: OutText, Text: markup})
}

// Send sends a message and returns it with its final status. The pending
// echo and the result carry the aux data of the registered enrichers.
//
// The message is stored first as StatusPending and announced with
// EventNewMessage; after the server acknowledges it the status becomes
// Sent (or Failed when sending fails, returned with the error), announced
// with EventMessageStatus. Receipts that race the acknowledgement find the
// stored row, and a status never moves backwards. "@<number>" tokens in
// the markup are sent as mentions (merged with out.Mentions), so the
// returned entities include Mention entities. A contact we blocked or a
// group we left is refused first (model.ErrNotAllowed: writeRefused).
//
// Performs network and disk I/O (uploads, send, store); never call it on
// the GTK main thread.
func (b *Backend) Send(ctx context.Context, chatID string, out Outgoing) (model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Message{}, err
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return model.Message{}, err
	}
	if len(out.Text) > maxTextBytes {
		return model.Message{}, fmt.Errorf("backend: message too long (%d bytes, max %d)", len(out.Text), maxTextBytes)
	}
	// After the local checks (it may wait for the blocklist), before any
	// upload.
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return model.Message{}, err
	}
	ci, err := b.quotedContext(ctx, chat, out.QuotedID, out.QuoteSelection)
	if err != nil {
		return model.Message{}, err
	}
	if out.Kind != OutPoll {
		ci = b.mentionContext(ctx, chat, out.Text, out.Mentions, ci)
	}
	msg, data, err := b.buildOutgoing(ctx, client, out, ci)
	if err != nil {
		return model.Message{}, err
	}
	return b.sendAndStore(ctx, client, chat, msg, sentFile{image: data, mime: out.Mime})
}

// mergeMentions joins explicit and derived mention JIDs without duplicates.
func mergeMentions(explicit, derived []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, list := range [][]string{explicit, derived} {
		for _, j := range list {
			if j != "" && !seen[j] {
				seen[j] = true
				out = append(out, j)
			}
		}
	}
	return out
}

// sendMessage sends through the WhatsApp client the result of the send
// mutators (registerSendMutator) on msg; msg itself is not modified.
func (b *Backend) sendMessage(ctx context.Context, chat types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	return b.sendMutated(ctx, chat, b.mutateSend(chat.String(), msg), extra)
}

// sendMutated sends msg, on which the send mutators already ran. Every
// send but a revoke of our own message asks whatsmeow to check the group's
// send permissions (CheckPermissions): in an admins-only group only admins
// may send, while reactions and poll votes still pass. whatsmeow's check
// refuses every protocol message for a non-admin there, yet deleting our
// own message for everyone stays allowed, so an own revoke is left to the
// server. A refusal matches model.ErrNotAllowed (and
// whatsmeow.ErrNoPermissionInGroup).
func (b *Backend) sendMutated(ctx context.Context, chat types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	c := b.client()
	if c == nil {
		return whatsmeow.SendResponse{}, ErrNotReady
	}
	extra.CheckPermissions = !isOwnRevoke(msg)
	resp, err := c.SendMessage(ctx, chat, msg, extra)
	// not connected / timed out → model.ErrOffline; no permission → model.ErrNotAllowed
	err = markNotAllowed(markOffline(err))
	if sendMayHaveLeft(err) {
		err = fmt.Errorf("%w: %w", model.ErrUnconfirmed, err)
	}
	return resp, err
}

// isOwnRevoke reports whether msg (possibly wrapped) is a REVOKE of one of
// our own messages.
func isOwnRevoke(msg *waE2E.Message) bool {
	pm := unwrapMessage(msg).GetProtocolMessage()
	return pm.GetType() == waE2E.ProtocolMessage_REVOKE && pm.GetKey().GetFromMe()
}

// sendAndStore stores msg as a pending own message under a fresh ID,
// publishes it, sends it with that ID and records the outcome; a chat we
// may not write to (writeRefused) is refused first, before anything is
// stored or published. An uploaded
// image and the preview of a photo or video are cached (file), so the UI
// shows them without downloading or blurring them. The
// pending message is stamped with sendStamp (the estimated server time),
// so a computer clock that is off does not show one time until the
// acknowledgement moves it to the server's (serverTime, which publishes
// the move for every caller's timeline). The acknowledgement's time is a
// server clock sample too.
func (b *Backend) sendAndStore(ctx context.Context, client waClient, chat types.JID, msg *waE2E.Message, file sentFile) (model.Message, error) {
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return model.Message{}, err
	}
	id := client.GenerateMessageID()
	// This is the last point at which a cancelled upload can be discarded.
	// After the handoff the ordinary pending echo owns the delivery state.
	if hook := model.UploadFrom(ctx); hook != nil && !hook.BeginSend(id) {
		return model.Message{}, context.Canceled
	}
	return b.sendWithID(ctx, client, chat, msg, id, file)
}

// sendWithID takes ownership once the upload has been committed to delivery.
func (b *Backend) sendWithID(ctx context.Context, client waClient, chat types.JID, msg *waE2E.Message, id string, file sentFile) (model.Message, error) {
	info := types.MessageInfo{
		MessageSource: types.MessageSource{Chat: chat, Sender: client.DeviceStore().GetJID(), IsFromMe: true,
			IsGroup: chat.Server == types.GroupServer},
		ID: id, Timestamp: b.sendStamp(chat.String()), PushName: client.DeviceStore().PushName,
	}
	msg = b.mutateSend(chat.String(), msg) // before convert: the stored row matches what is sent
	c := convert(info, msg, b.canon)
	c.raw = &events.Message{Info: info, Message: msg}
	c.sent = true
	c.msg.Status = model.StatusPending
	m := c.msg
	stored := false
	if c.op == opSave {
		// The echo and the result are the stored message: after the save
		// hooks (reply snippet) and with its arrival sequence.
		var saved model.Message
		if saved, stored = b.saveNewMsg(c, false); stored {
			m = saved
		}
		if !stored {
			return m, fmt.Errorf("backend: outgoing message %s was not stored", id)
		}
	}
	if stored {
		if img := msg.GetImageMessage(); img != nil && len(file.image) > 0 {
			if _, err := b.st().SaveImage(id, file.image, file.mime, int(img.GetWidth()), int(img.GetHeight())); err != nil {
				b.log.Warnf("cache sent image %s: %v", id, err)
			}
		}
		if len(file.preview) > 0 {
			b.keepPreview(m.ChatID, id, file.preview)
		}
	}
	// Enrich after caching the image so a media enricher sees it ready. The
	// pending echo and the result share the aux pointers.
	one := []model.Message{m}
	b.enrich(m.ChatID, one)
	m = one[0]
	if stored {
		pending := m
		b.publish(model.Event{Type: model.EventNewMessage, ChatID: m.ChatID, Message: &pending})
	}
	return b.deliverStored(ctx, chat, msg, m, stored)
}

func (b *Backend) deliverStored(ctx context.Context, chat types.JID, msg *waE2E.Message, m model.Message, stored bool) (model.Message, error) {
	id := m.ID
	resp, sendErr := b.sendMutated(ctx, chat, msg, whatsmeow.SendRequestExtra{ID: id})
	st := model.StatusSent
	if sendErr != nil {
		st = model.StatusFailed
		if sendMayHaveLeft(sendErr) {
			st = model.StatusUnconfirmed
		}
	}
	m.Status = st
	if stored {
		// Before the retime, which publishes the stored row with its status.
		b.advanceStatus(m.ChatID, []string{id}, st)
		if cur, err := b.st().Message(m.ChatID, id); err == nil {
			m.Status = cur.Status
		}
	}
	if sendErr == nil {
		sessionValue(b.cur(), serverClockKey{}, newServerClock).observeAck(resp.Timestamp, b.clock())
		m.At = b.serverTime(m, resp.Timestamp, stored)
	}
	if sendErr != nil {
		return m, fmt.Errorf("backend: send: %w", sendErr)
	}
	return m, nil
}

// sendStamp is the time a new own message of chat is stored with: the
// estimated server time (serverNow), but never before the chat's newest
// stored message, so a send lists last even while the estimate lags (no
// fresh sample yet and a clock behind the server's). A newest message more
// than maxClockSkew ahead is not trusted. It is whole seconds, like the
// store: a sub-second stamp would order differently in an open timeline
// than in the store (a message received in the same second, later in
// arrival order, would list before it).
func (b *Backend) sendStamp(chat string) time.Time {
	at := b.serverNow().Truncate(time.Second)
	newest, err := b.st().Messages(chat, 1, nil)
	if err != nil || len(newest) == 0 {
		return at
	}
	if n := newest[0].At; n.After(at) && n.Sub(at) <= maxClockSkew {
		return n
	}
	return at
}

// serverTime moves a sent message to the server's timestamp from the send
// acknowledgement (the local clock may be off), updating the stored row and
// its chat's preview when the message was stored, and publishes the moved
// stored message (EventMessageUpdate: an open timeline re-places it, whoever sent
// it; only the text composer applies a send's result) and the chat, so the
// sidebar's time and order follow. It returns the message's time: the
// server's (in whole seconds, like the store), or m.At when the server
// gave none or the update failed.
func (b *Backend) serverTime(m model.Message, ts time.Time, stored bool) time.Time {
	if ts.IsZero() {
		return m.At
	}
	ts = ts.Truncate(time.Second)
	if stored && ts.Unix() != m.At.Unix() { // the store keeps seconds
		if err := b.st().RetimeMessage(m.ChatID, m.ID, ts); err != nil {
			b.log.Warnf("server time of %s/%s: %v", m.ChatID, m.ID, err)
			return m.At
		}
		// The stored row, not m: a field changed since the echo (starred,
		// edited, revoked meanwhile) must not be reverted in the timeline.
		moved := m
		moved.At = ts
		if cur, err := b.st().Message(m.ChatID, m.ID); err == nil {
			one := []model.Message{cur}
			b.fillSenderNames(one)
			moved = one[0]
		} else {
			b.log.Warnf("server time of %s/%s: read back: %v", m.ChatID, m.ID, err)
		}
		b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: m.ChatID, MessageIDs: []string{m.ID}, Message: &moved})
		b.publishChatUpdate(m.ChatID)
	}
	return ts
}

// buildOutgoing turns an Outgoing into a protobuf message, uploading media.
// It returns the uploaded bytes (nil for text and polls).
func (b *Backend) buildOutgoing(ctx context.Context, client waClient, out Outgoing, ci *waE2E.ContextInfo) (*waE2E.Message, []byte, error) {
	switch out.Kind {
	case OutText:
		// Sent as typed: leading/trailing space only decides emptiness.
		text := out.Text
		if strings.TrimSpace(text) == "" {
			return nil, nil, errors.New("backend: empty message")
		}
		if ci == nil {
			return &waE2E.Message{Conversation: proto.String(text)}, nil, nil
		}
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}, nil, nil
	case OutPoll:
		name := strings.TrimSpace(out.Text)
		var opts []string
		for _, o := range out.PollOptions {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		if name == "" || len(opts) < 2 {
			return nil, nil, errors.New("backend: a poll needs a question and at least two options")
		}
		msg := client.BuildPollCreation(name, opts, out.SelectableCount)
		if out.HideVoterNames || !out.EndTime.IsZero() {
			msg.PollCreationMessageV6 = msg.PollCreationMessage
			msg.PollCreationMessage = nil
			msg.PollCreationMessageV6.HideParticipantName = proto.Bool(out.HideVoterNames)
			if !out.EndTime.IsZero() {
				msg.PollCreationMessageV6.EndTime = proto.Int64(out.EndTime.UnixMilli())
			}
		}
		return msg, nil, nil
	case OutImage, OutVideo, OutAudio, OutDocument, OutSticker:
		return b.buildMedia(ctx, client, out, ci)
	}
	return nil, nil, fmt.Errorf("backend: unsupported outgoing kind %d", out.Kind)
}

func readUpload(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("backend: no file to send")
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("backend: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("backend: %s is not a regular file", path)
	}
	if st.Size() == 0 || st.Size() > maxUploadBytes {
		return nil, fmt.Errorf("backend: %s has size %d (1..%d bytes allowed)", path, st.Size(), maxUploadBytes)
	}
	return os.ReadFile(path)
}

func defaultMime(k OutgoingKind) string {
	switch k {
	case OutImage:
		return "image/jpeg"
	case OutVideo:
		return "video/mp4"
	case OutAudio:
		return "audio/ogg; codecs=opus"
	case OutSticker:
		return "image/webp"
	}
	return "application/octet-stream"
}

func (b *Backend) buildMedia(ctx context.Context, client waClient, out Outgoing, ci *waE2E.ContextInfo) (*waE2E.Message, []byte, error) {
	data, err := readUpload(out.Path)
	if err != nil {
		return nil, nil, err
	}
	mime := out.Mime
	if mime == "" {
		mime = defaultMime(out.Kind)
	}
	waType := map[OutgoingKind]whatsmeow.MediaType{
		OutImage: whatsmeow.MediaImage, OutVideo: whatsmeow.MediaVideo, OutAudio: whatsmeow.MediaAudio,
		OutDocument: whatsmeow.MediaDocument, OutSticker: whatsmeow.MediaImage,
	}[out.Kind]
	up, err := client.Upload(ctx, data, waType)
	if err != nil {
		return nil, nil, fmt.Errorf("backend: upload: %w", err)
	}
	caption := proto.String(out.Text)
	ref := func() (*string, *string, []byte, []byte, []byte, *uint64) {
		return proto.String(up.URL), proto.String(up.DirectPath), up.MediaKey, up.FileEncSHA256, up.FileSHA256, proto.Uint64(up.FileLength)
	}
	msg := &waE2E.Message{}
	switch out.Kind {
	case OutImage:
		m := &waE2E.ImageMessage{Mimetype: proto.String(mime), Caption: caption, ContextInfo: ci}
		m.URL, m.DirectPath, m.MediaKey, m.FileEncSHA256, m.FileSHA256, m.FileLength = ref()
		msg.ImageMessage = m
	case OutVideo:
		m := &waE2E.VideoMessage{Mimetype: proto.String(mime), Caption: caption, ContextInfo: ci}
		m.URL, m.DirectPath, m.MediaKey, m.FileEncSHA256, m.FileSHA256, m.FileLength = ref()
		msg.VideoMessage = m
	case OutAudio:
		m := &waE2E.AudioMessage{Mimetype: proto.String(mime), ContextInfo: ci}
		m.URL, m.DirectPath, m.MediaKey, m.FileEncSHA256, m.FileSHA256, m.FileLength = ref()
		msg.AudioMessage = m
	case OutDocument:
		name := strings.TrimSpace(out.FileName)
		if name == "" {
			name = safeDownloadName("document", "", fileBase(out.Path))
		}
		m := &waE2E.DocumentMessage{Mimetype: proto.String(mime), FileName: proto.String(name), Caption: caption, ContextInfo: ci}
		m.URL, m.DirectPath, m.MediaKey, m.FileEncSHA256, m.FileSHA256, m.FileLength = ref()
		msg.DocumentMessage = m
	case OutSticker:
		m := &waE2E.StickerMessage{Mimetype: proto.String(mime), ContextInfo: ci}
		m.URL, m.DirectPath, m.MediaKey, m.FileEncSHA256, m.FileSHA256, m.FileLength = ref()
		msg.StickerMessage = m
	}
	return msg, data, nil
}

func fileBase(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// quotedContext builds the reply context for quotedID in chat ("" = no
// reply). The quoted sender is named in the form the chat addresses
// members by (targetParticipant: the LID in LID-addressed groups, as in
// the keys of reactions, pins and revokes), so it may fetch the group's
// roster: network I/O, never on the GTK main thread.
func (b *Backend) quotedContext(ctx context.Context, chat types.JID, quotedID, selection string) (*waE2E.ContextInfo, error) {
	if selection != "" && (quotedID == "" || len(selection) > maxTextBytes) {
		return nil, model.ErrInvalid
	}
	if quotedID == "" {
		return nil, nil
	}
	m, media, err := b.st().MessageWithMedia(chat.String(), quotedID)
	if err != nil {
		return nil, fmt.Errorf("backend: quoted message: %w", err)
	}
	ci := &waE2E.ContextInfo{StanzaID: proto.String(quotedID)}
	if selection != "" {
		// Validate against the stored original in case it changed while
		// the reply was being composed.
		if m.Deleted || !quoteOf(m).WithSelection(selection).Partial {
			return nil, fmt.Errorf("%w: selected text no longer matches the quoted message", model.ErrInvalid)
		}
		// Clients that ignore the selection field may render the embedded
		// message instead. Shorten only this copy's text or media caption.
		m.Text = selection
		ci.PartiallySelectedContent = &waE2E.ContextInfo_PartiallySelectedContent{Text: proto.String(selection)}
	}
	ci.QuotedMessage = quotedMessage(m, media)
	if m.SenderID != "" {
		ci.Participant = proto.String(b.targetParticipant(ctx, chat, m.SenderID))
	}
	return ci, nil
}

// quotedMessage rebuilds the minimal protobuf of a stored message for a
// reply's QuotedMessage (text plus media reference).
func quotedMessage(m model.Message, media *store.Media) *waE2E.Message {
	q := &waE2E.Message{}
	if media == nil {
		q.Conversation = proto.String(m.Text)
		return q
	}
	ref := func() (*string, *string, []byte, []byte, *string) {
		return proto.String(media.URL), proto.String(media.Mimetype), media.FileSHA256, media.FileEncSHA256, proto.String(media.DirectPath)
	}
	switch mtypes.MediaType(media.Type) {
	case mtypes.MediaTypeImage:
		x := &waE2E.ImageMessage{Caption: proto.String(m.Text), Width: proto.Uint32(uint32(max(media.Width, 0))), Height: proto.Uint32(uint32(max(media.Height, 0)))}
		x.URL, x.Mimetype, x.FileSHA256, x.FileEncSHA256, x.DirectPath = ref()
		q.ImageMessage = x
	case mtypes.MediaTypeVideo:
		x := &waE2E.VideoMessage{Caption: proto.String(m.Text)}
		x.URL, x.Mimetype, x.FileSHA256, x.FileEncSHA256, x.DirectPath = ref()
		q.VideoMessage = x
	case mtypes.MediaTypeAudio:
		x := &waE2E.AudioMessage{}
		x.URL, x.Mimetype, x.FileSHA256, x.FileEncSHA256, x.DirectPath = ref()
		q.AudioMessage = x
	case mtypes.MediaTypeDocument:
		x := &waE2E.DocumentMessage{Caption: proto.String(m.Text), FileName: proto.String(media.FileName)}
		x.URL, x.Mimetype, x.FileSHA256, x.FileEncSHA256, x.DirectPath = ref()
		q.DocumentMessage = x
	case mtypes.MediaTypeSticker:
		x := &waE2E.StickerMessage{}
		x.URL, x.Mimetype, x.FileSHA256, x.FileEncSHA256, x.DirectPath = ref()
		q.StickerMessage = x
	default:
		q.Conversation = proto.String(m.Text)
	}
	return q
}

// SendReaction reacts to a message (emoji "" removes our reaction).
// senderJID is the reacted message's sender ("" = ourselves).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendReaction(ctx context.Context, chatID, senderJID, messageID, emoji string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return err
	}
	sender := client.DeviceStore().GetJID()
	if senderJID != "" {
		if s, perr := types.ParseJID(senderJID); perr == nil && !s.IsEmpty() {
			sender = s
		}
	}
	if _, err := b.sendMessage(ctx, chat, client.BuildReaction(chat, sender, messageID, emoji), whatsmeow.SendRequestExtra{}); err != nil {
		return err
	}
	if err := b.st().AddReaction(chatID, messageID, b.ownJID(), emoji); err != nil {
		return fmt.Errorf("backend: store own reaction: %w", err)
	}
	return nil
}

// Reactions returns the reactions of the given messages of a chat.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) Reactions(chatID string, messageIDs []string) (map[string][]store.Reaction, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	return b.st().ReactionsFor(chatID, messageIDs)
}

// PinnedMessages returns a chat's unexpired pinned messages, oldest first.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) PinnedMessages(chatID string) ([]store.PinnedMessage, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	return b.st().PinnedMessages(chatID)
}

// SendContact shares a contact card (pending first, like Send).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendContact(ctx context.Context, chatID, displayName, phone string) (model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Message{}, err
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return model.Message{}, err
	}
	msg, err := contactCardMessage(displayName, phone)
	if err != nil {
		return model.Message{}, err
	}
	return b.sendAndStore(ctx, client, chat, msg, sentFile{})
}

// contactCardMessage builds a vCard contact message (buildVCard: the name
// on one line and escaped); the phone keeps digits only.
func contactCardMessage(displayName, phone string) (*waE2E.Message, error) {
	displayName = contactOneLine(displayName)
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	if displayName == "" || digits == "" {
		return nil, errors.New("backend: a contact needs a name and a phone number")
	}
	return &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String(displayName),
		Vcard: proto.String(buildVCard(displayName, digits))}}, nil
}
