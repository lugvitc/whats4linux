package api

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

func (a *Api) canonicalSearchSender(raw string) string {
	jid, err := types.ParseJID(raw)
	if err != nil {
		return raw
	}
	jid = jid.ToNonAD()
	if jid.ActualAgent() == types.LIDDomain && a.waClient != nil && a.waClient.Store.LIDs != nil {
		if pn, err := a.waClient.Store.LIDs.GetPNForLID(a.ctx, jid); err == nil && !pn.IsEmpty() {
			jid = pn.ToNonAD()
		}
	}
	return jid.String()
}

// SearchMessages searches locally stored text in the selected chat.
func (a *Api) SearchMessages(chatJID, term, sender string, fromTimestamp, beforeTimestamp int64) ([]store.MessageSearchResult, error) {
	a.searchMu.Lock()
	if a.searchCancel != nil {
		a.searchCancel()
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	a.searchGeneration++
	generation := a.searchGeneration
	a.searchCancel = cancel
	a.searchMu.Unlock()
	defer func() {
		cancel()
		a.searchMu.Lock()
		if a.searchGeneration == generation {
			a.searchCancel = nil
		}
		a.searchMu.Unlock()
	}()
	if sender == "" || sender == "me" {
		return a.messageStore.SearchMessagesContext(ctx, chatJID, term, sender, fromTimestamp, beforeTimestamp, 100)
	}
	raw, err := a.messageStore.ListMessageSenders(chatJID)
	if err != nil {
		return nil, err
	}
	aliases := make([]string, 0)
	for _, candidate := range raw {
		if a.canonicalSearchSender(candidate) == sender && candidate != sender {
			aliases = append(aliases, candidate)
		}
	}
	return a.messageStore.SearchMessagesContext(ctx, chatJID, term, sender, fromTimestamp, beforeTimestamp, 100, aliases...)
}

func (a *Api) ListMessageSenders(chatJID string) ([]string, error) {
	raw, err := a.messageStore.ListMessageSenders(chatJID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(raw))
	senders := make([]string, 0, len(raw))
	for _, sender := range raw {
		if sender != "me" {
			sender = a.canonicalSearchSender(sender)
		}
		if !seen[sender] {
			seen[sender] = true
			senders = append(senders, sender)
		}
	}
	return senders, nil
}

func (a *Api) FetchMessageWindow(chatJID, messageID string) (*store.MessageWindow, error) {
	return a.messageStore.GetMessageWindow(chatJID, messageID, 25)
}

func (a *Api) FetchMessagesAfter(chatJID string, afterTimestamp int64, afterID string) (*store.MessageWindow, error) {
	messages, hasNewer, err := a.messageStore.GetDecodedMessagesAfter(chatJID, afterTimestamp, afterID, 50)
	if err != nil {
		return nil, err
	}
	return &store.MessageWindow{Messages: messages, HasNewer: hasNewer}, nil
}
