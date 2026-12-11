package api

import "github.com/lugvitc/whats4linux/internal/store"

// SearchMessages searches locally stored text in the selected chat.
func (a *Api) SearchMessages(chatJID, term, sender string, fromTimestamp, beforeTimestamp int64) ([]store.MessageSearchResult, error) {
	return a.messageStore.SearchMessages(chatJID, term, sender, fromTimestamp, beforeTimestamp, 100)
}

func (a *Api) ListMessageSenders(chatJID string) ([]string, error) {
	return a.messageStore.ListMessageSenders(chatJID)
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
