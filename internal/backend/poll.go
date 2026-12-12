package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/util/random"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	"google.golang.org/protobuf/proto"
)

// handlePollVote decrypts an incoming poll vote, maps the selected option
// hashes back to names and stores the vote at the message's WhatsApp
// timestamp (the single clock used for every vote, ours included, so a
// later vote always wins regardless of local clock skew).
func (b *Backend) handlePollVote(v *events.Message, c converted) {
	wc := b.client()
	if wc == nil {
		return
	}
	chat, pollID := c.msg.ChatID, c.target
	voter := c.msg.SenderID
	if own := b.pollVoteSelfJID(v.Info.Sender); own != "" {
		voter = own
	}
	poll, err := b.st().Poll(chat, pollID)
	if err != nil {
		b.log.Debugf("vote for unknown poll %s/%s: %v", chat, pollID, err)
		return
	}
	vote, err := wc.DecryptPollVote(b.ctx, v)
	if err != nil {
		b.log.Warnf("decrypt poll vote %s: %v", pollID, err)
		return
	}
	selected := selectedOptions(poll.Options, vote.GetSelectedOptions())
	if err := b.st().UpsertPollVote(chat, pollID, voter, selected, v.Info.Timestamp); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			b.log.Debugf("vote for unstored poll %s/%s", chat, pollID)
			return
		}
		b.log.Warnf("store poll vote %s: %v", pollID, err)
		return
	}
	b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chat, MessageIDs: []string{pollID}})
}

// selectedOptions maps SHA-256 option hashes to option names (unknown
// hashes are dropped; the result keeps the vote's order).
func selectedOptions(options []string, hashes [][]byte) []string {
	index := pollOptionHexIndex(options)
	var out []string
	for _, h := range hashes {
		if name, ok := index[hex.EncodeToString(h)]; ok {
			out = append(out, name)
		}
	}
	return out
}

// pollVoteSelfJID returns our canonical PN JID when sender is one of our
// own identities (PN, our LID, or a LID mapped to our PN), so our votes from
// any device always overwrite the same row; "" for anyone else.
func (b *Backend) pollVoteSelfJID(sender types.JID) string {
	own := b.ownJID()
	if own == "" {
		return ""
	}
	if b.canon(sender).String() == own {
		return own
	}
	if ownLID := b.client().DeviceStore().GetLID(); isLID(sender) && ownLID.User != "" && ownLID.User == sender.User {
		return own
	}
	return ""
}

// Poll returns a stored poll with its votes.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) Poll(chatID, pollID string) (store.Poll, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return store.Poll{}, opErr
	}
	defer done()
	return b.st().Poll(chatID, pollID)
}

// SendPollVote votes on a poll (selected option names; none = retract).
// The vote is stored after the server accepted it, at the server timestamp.
// Not logged in, a lost connection or a timeout match
// errors.Is(err, model.ErrOffline). Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendPollVote(ctx context.Context, chatID, pollID string, selected []string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	pm, err := b.st().Message(chatID, pollID)
	if err != nil {
		return fmt.Errorf("backend: poll message: %w", err)
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return err
	}
	sender, err := parseJID(pm.SenderID)
	if err != nil {
		return err
	}
	info := &types.MessageInfo{
		MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: pm.FromMe, IsGroup: chat.Server == types.GroupServer},
		ID:            pollID,
	}
	vote, err := b.buildPollVoteLID(ctx, client, info, selected)
	if err != nil {
		return fmt.Errorf("backend: build poll vote: %w", err)
	}
	resp, err := b.sendMessage(ctx, chat, &waE2E.Message{PollUpdateMessage: vote}, whatsmeow.SendRequestExtra{})
	if err != nil {
		return fmt.Errorf("backend: send poll vote: %w", markOffline(err))
	}
	if err := b.st().UpsertPollVote(chatID, pollID, b.ownJID(), selected, resp.Timestamp); err != nil {
		return fmt.Errorf("backend: store poll vote: %w", err)
	}
	b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{pollID}})
	return nil
}

// buildPollVoteLID builds a poll vote with our LID (falling back to the
// PN) as the modification sender. whatsmeow's BuildPollVote uses the PN for
// non-LID poll creators, which LID-migrated devices fail to decrypt;
// reactions (which work across devices) always use the LID.
func (b *Backend) buildPollVoteLID(ctx context.Context, client waClient, info *types.MessageInfo, optionNames []string) (*waE2E.PollUpdateMessage, error) {
	plaintext, err := proto.Marshal(&waE2E.PollVoteMessage{SelectedOptions: hashPollOptions(optionNames)})
	if err != nil {
		return nil, fmt.Errorf("marshal poll vote: %w", err)
	}
	ownID := client.DeviceStore().GetLID()
	if ownID.IsEmpty() {
		ownID = client.DeviceStore().GetJID()
	}
	baseEncKey, origSender, err := client.DeviceStore().MsgSecrets.GetMessageSecret(ctx, info.Chat, info.Sender, info.ID)
	if err != nil {
		return nil, fmt.Errorf("poll message secret: %w", err)
	}
	if baseEncKey == nil {
		return nil, whatsmeow.ErrOriginalMessageSecretNotFound
	}
	secretKey, additionalData := generatePollVoteSecretKey(ownID, info.ID, origSender, baseEncKey)
	iv := random.Bytes(12)
	ciphertext, err := gcmutil.Encrypt(secretKey, iv, plaintext, additionalData)
	if err != nil {
		return nil, fmt.Errorf("encrypt poll vote: %w", err)
	}
	return &waE2E.PollUpdateMessage{
		PollCreationMessageKey: pollCreationMessageKey(info),
		Vote:                   &waE2E.PollEncValue{EncPayload: ciphertext, EncIV: iv},
		SenderTimestampMS:      proto.Int64(time.Now().UnixMilli()),
	}, nil
}

// pollOptionHexIndex maps each option's hex SHA-256 digest to its name.
func pollOptionHexIndex(options []string) map[string]string {
	index := make(map[string]string, len(options))
	for _, name := range options {
		h := sha256.Sum256([]byte(name))
		index[hex.EncodeToString(h[:])] = name
	}
	return index
}

func hashPollOptions(optionNames []string) [][]byte {
	out := make([][]byte, len(optionNames))
	for i, o := range optionNames {
		h := sha256.Sum256([]byte(o))
		out[i] = h[:]
	}
	return out
}

func pollCreationMessageKey(info *types.MessageInfo) *waCommon.MessageKey {
	key := &waCommon.MessageKey{
		RemoteJID: proto.String(info.Chat.String()),
		FromMe:    proto.Bool(info.IsFromMe),
		ID:        proto.String(info.ID),
	}
	if info.IsGroup {
		key.Participant = proto.String(info.Sender.String())
	}
	return key
}

// generatePollVoteSecretKey mirrors whatsmeow's generateMsgSecretKey for the
// "Poll Vote" modification: HKDF-SHA256 over the original message ID, the
// original sender, the modification sender and the use case.
func generatePollVoteSecretKey(modSender types.JID, origID types.MessageID, origSender types.JID, origSecret []byte) ([]byte, []byte) {
	const modificationType = "Poll Vote"
	origSenderStr := origSender.ToNonAD().String()
	modSenderStr := modSender.ToNonAD().String()
	useCase := make([]byte, 0, len(origID)+len(origSenderStr)+len(modSenderStr)+len(modificationType))
	useCase = append(useCase, origID...)
	useCase = append(useCase, origSenderStr...)
	useCase = append(useCase, modSenderStr...)
	useCase = append(useCase, modificationType...)
	return hkdfutil.SHA256(origSecret, nil, useCase, 32), fmt.Appendf(nil, "%s\x00%s", origID, modSenderStr)
}
